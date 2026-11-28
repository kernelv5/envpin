package cli

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"sort"
	"strings"
	"unicode/utf16"

	"github.com/kernelv5/envpin/internal/client"
	"github.com/kernelv5/envpin/internal/shellquote"
	"github.com/kernelv5/envpin/internal/wire"
	"github.com/spf13/cobra"
)

func init() {
	register(newLoadCmd)
	register(newUnloadCmd)
	registerSecretsSub(newLoadCmd)
	registerSecretsSub(newUnloadCmd)
}

const loadRunOnlyMsg = "this token is run-only: it cannot load secrets into a shell; use `ep run -- <command>`"

func newLoadCmd() *cobra.Command {
	var tags []string
	cmd := &cobra.Command{
		Use:   "load [--tag t]...",
		Short: "Load matching secrets into the current shell (same as `ep secret load`)",
		Long: `Loads the secrets of the selected workspace into this shell session as environment
variables. With --tag, only secrets carrying ALL the given tags are loaded. Notes are never
loaded, and expired secrets are skipped with a warning.

This needs the shell hook (add one line to your profile: see "ep shell init --help").
Through the hook, standard output is shell code that the hook runs, so every message goes to
standard error: one line, "Loaded 5 secrets from workspace "dev".". Values are never printed.
--verbose also lists the key names. --json is ignored when run through the hook.

Skipped with a warning (the key only, never a value): names that change how envpin or your
shell runs code (PATH, LD_*, ENVPIN_*, PROMPT_COMMAND, ... use "ep run" for those), values
too large for the environment (the whole KEY=value entry must fit: on Linux/macOS name, "=",
value and the terminator in 128 KiB; on Windows name, "=" and value in 32,766 UTF-16 code units),
and variables you already have in this shell that envpin did not load (never overwritten;
bash and zsh also protect shell variables you did not export). On Linux and macOS the whole
environment is kept under 1 MiB so that every later command can still start; secrets that would
exceed it are skipped.

Load only secrets from workspaces you trust: variables used by other programs, such as
GIT_SSH_COMMAND, are loaded as-is.

The names of the variables are remembered in ENVPIN_LOADED so "ep unload" can remove
everything loaded since the last unload. Without the hook, use "ep run -- <command>".`,
		Example: `  ep load
  ep load --tag backend --tag postgres
  ep -w dev load --verbose`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error { return runLoad(cmd, tags) },
	}
	cmd.Flags().StringArrayVar(&tags, "tag", nil, "only secrets with this tag (repeatable; all must match)")
	return cmd
}

func newUnloadCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "unload",
		Short: "Remove the variables that `load` set in this shell (same as `ep secret unload`)",
		Long: `Removes every variable loaded into this shell since the last unload (the names are
kept in ENVPIN_LOADED), then ENVPIN_LOADED itself. Needs the shell hook; messages go to
standard error and --json is ignored when run through the hook.`,
		Example: `  ep unload`,
		Args:    cobra.NoArgs,
		RunE:    func(cmd *cobra.Command, _ []string) error { return runUnload(cmd) },
	}
}

func runLoad(cmd *cobra.Command, tags []string) error {
	sh, err := requireHook(cmd, "load")
	if err != nil {
		return err
	}
	s, err := openSession(cmd)
	if err != nil {
		return err
	}
	// Ask for JSON and build the shell code locally with shellquote (decision D23): the
	// server's `script` field is never evaluated, so a spoofed or compromised server can set
	// variable values but can never inject shell code.
	resp, err := s.API.Env(wire.EnvRequest{Workspace: s.Workspace, Tags: tags, Shell: "json", Purpose: "load"})
	if err != nil {
		return loadError(err)
	}
	script, keys, warnings := buildLoadScript(sh, resp, os.Getenv(envLoaded), currentLoadEnv())

	// Messages first (stderr), code last (stdout): the hook only evaluates stdout.
	w := cmd.ErrOrStderr()
	ws := resp.Workspace
	if ws == "" {
		ws = s.Workspace
	}
	for _, k := range resp.Skipped {
		fmt.Fprintf(w, "Warning: skipped expired secret %s.\n", sanitize(k))
	}
	for _, msg := range warnings {
		fmt.Fprintf(w, "Warning: %s\n", msg)
	}
	fmt.Fprintf(w, "Loaded %s from workspace %q.\n", plural(len(keys), "secret"), sanitize(ws))
	if global.Verbose && len(keys) > 0 {
		fmt.Fprintf(w, "Keys: %s\n", strings.Join(keys, ", "))
	}
	if len(keys) == 0 {
		if len(tags) > 0 {
			fmt.Fprintln(w, "Hint: tags are AND (a secret must carry every --tag); check them with `ep show --type secret`.")
		} else {
			fmt.Fprintln(w, "Hint: this workspace has no secrets yet; add one with `ep secret set KEY`.")
		}
	}
	_, err = fmt.Fprint(cmd.OutOrStdout(), script)
	return err
}

// loadError maps API failures to messages that say what to do.
func loadError(err error) error {
	var ae *client.APIError
	if errors.As(err, &ae) && ae.Status == 403 && strings.Contains(strings.ToLower(ae.Message), "run-only") {
		return &friendlyError{loadRunOnlyMsg, err}
	}
	return friendly(err)
}

// loadEnv is what buildLoadScript needs to know about the current shell and OS.
type loadEnv struct {
	lookup    func(string) (string, bool) // the current environment (os.LookupEnv)
	goos      string                      // decides the size limits and name case rules
	environ   []string                    // current environment as KEY=value entries (os.Environ)
	shellVars []string                    // names of ALL shell variables, exported or not (bash/zsh hook)
}

// envShellVars is set by the bash/zsh hook for one call: the names (never values) of every
// shell variable, separated by commas or newlines.
const envShellVars = "ENVPIN_SHELLVARS"

func currentLoadEnv() loadEnv {
	return loadEnv{
		lookup: os.LookupEnv, goos: runtime.GOOS, environ: os.Environ(),
		shellVars: loadedKeys(strings.NewReplacer("\n", ",", "\r", ",").Replace(os.Getenv(envShellVars))),
	}
}

// envBudget is the most bytes of environment (all "KEY=value\0" entries) `load` lets a Linux or
// macOS shell hold. Every later exec() must fit the environment and the arguments in ARG_MAX
// (typically 2 MiB), so this leaves headroom. Windows has no aggregate cap here: its limit is per
// variable (see envEntryLimit) and the block itself may be large.
const envBudget = 1 << 20

// envBytes is the size of one environment entry as exec() sees it: "KEY=value" plus the NUL.
func envBytes(entry string) int { return len(entry) + 1 }

// envEntryLimit is the largest "KEY=value" entry (key + "=" + value) that can be put in the
// environment without breaking later commands, and the unit it is counted in.
//   - Linux/macOS: one environment string, NUL included, may not exceed 128 KiB (MAX_ARG_STRLEN);
//     beyond that exec() of any later command fails with E2BIG.
//   - Windows: .NET (Windows PowerShell 5.1) refuses a value of 32,767 UTF-16 code units or more.
func envEntryLimit(goos string) (limit int, unit string) {
	if goos == "windows" {
		return 32766, "UTF-16 code units"
	}
	return 128*1024 - 1, "bytes"
}

// entrySize is len("KEY=value") in the unit of envEntryLimit.
func entrySize(goos, key, value string) int {
	if goos == "windows" {
		return len(utf16.Encode([]rune(key))) + 1 + len(utf16.Encode([]rune(value)))
	}
	return len(key) + 1 + len(value)
}

// buildLoadScript renders the code the hook evaluates from the server's variables: one
// shellquote.Export line per variable (sorted by key), then a line recording the loaded names
// in ENVPIN_LOADED (the union of the names already loaded in this shell and the new ones,
// decision D18). resp.Script is ignored. A variable is skipped, with a warning that names the
// key and never a value, when:
//   - the key is not a valid variable name, or was sent twice;
//   - the name is protected (shellquote.ProtectedEnvName: PATH, LD_*, ENVPIN_*, ...) because it
//     would change how envpin or the shell runs code (decision D24); use `ep run` instead;
//   - the entry is too large for the environment (see envEntryLimit);
//   - the variable already exists in this shell, exported or not (bash/zsh: the hook sends the
//     names of all shell variables), and was not loaded by envpin before (not in ENVPIN_LOADED),
//     so `load` never overwrites, and `unload` never removes, the user's own;
//   - on Linux/macOS, adding it would take the whole environment over envBudget (keys are added
//     in sorted order; later ones that still fit are added);
//   - shellquote refuses the value (NUL byte).
//
// It returns the code, the exported keys (sorted) and the warnings.
func buildLoadScript(sh shellquote.Shell, resp *wire.EnvResponse, previous string, env loadEnv) (string, []string, []string) {
	vars := append([]wire.EnvVar(nil), resp.Vars...)
	sort.SliceStable(vars, func(i, j int) bool { return vars[i].Key < vars[j].Key })
	fold := func(k string) string { return k }
	if env.goos == "windows" {
		fold = strings.ToUpper // Windows variable names are case-insensitive
	}
	ours := map[string]bool{} // names a previous load set in this shell
	for _, k := range loadedKeys(previous) {
		ours[fold(k)] = true
	}
	limit, unit := envEntryLimit(env.goos)
	// Aggregate budget (Linux/macOS): bytes already in the environment, by name.
	sizeOf := map[string]int{}
	used := 0
	for _, e := range env.environ {
		name, _, _ := strings.Cut(e, "=")
		if name == envShellVars {
			continue // set for this call only
		}
		sizeOf[fold(name)] = envBytes(e)
		used += envBytes(e)
	}
	shellVar := map[string]bool{} // every shell variable, exported or not
	for _, k := range env.shellVars {
		shellVar[fold(k)] = true
	}
	var (
		b        strings.Builder
		keys     []string
		warnings []string
		seen     = map[string]bool{}
	)
	for _, v := range vars {
		switch {
		case !shellquote.ValidKey(v.Key):
			warnings = append(warnings, fmt.Sprintf("skipped %q: not a valid environment variable name.", sanitize(v.Key)))
			continue
		case seen[fold(v.Key)]:
			warnings = append(warnings, fmt.Sprintf("skipped %s: sent more than once by the server.", v.Key))
			continue
		case shellquote.ProtectedEnvName(v.Key):
			warnings = append(warnings, fmt.Sprintf("skipped %s: this name changes how envpin or your shell runs code; use `ep run -- <command>` to give it to a command.", v.Key))
			continue
		}
		if n := entrySize(env.goos, v.Key, v.Value); n > limit {
			warnings = append(warnings, fmt.Sprintf("skipped %s: value is too large for the environment (KEY=value is %d %s; the limit is %d).", v.Key, n, unit, limit))
			continue
		}
		if _, exists := env.lookup(v.Key); (exists || shellVar[fold(v.Key)]) && !ours[fold(v.Key)] {
			warnings = append(warnings, fmt.Sprintf("%s is already set in this shell; not overwritten (unset it first).", v.Key))
			continue
		}
		add := envBytes(v.Key + "=" + v.Value)
		if env.goos != "windows" && used-sizeOf[fold(v.Key)]+add > envBudget {
			warnings = append(warnings, fmt.Sprintf("skipped %s: it would take the environment over its budget of %d bytes (%d bytes are in use); too much environment makes every later command fail with \"Argument list too long\".", v.Key, envBudget, used))
			continue
		}
		line, err := shellquote.Export(sh, v.Key, v.Value)
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("skipped %s: %v.", v.Key, err))
			continue
		}
		used += add - sizeOf[fold(v.Key)]
		sizeOf[fold(v.Key)] = add
		seen[fold(v.Key)] = true
		keys = append(keys, v.Key)
		b.WriteString(line)
		b.WriteByte('\n')
	}
	if len(keys) == 0 {
		return b.String(), keys, warnings
	}
	all := loadedKeys(previous)
	have := map[string]bool{}
	for _, k := range all {
		have[fold(k)] = true
	}
	for _, k := range keys {
		if !have[fold(k)] {
			all = append(all, k)
		}
	}
	if line, err := shellquote.Export(sh, envLoaded, strings.Join(all, ",")); err == nil {
		b.WriteString(line)
		b.WriteByte('\n')
	}
	return b.String(), keys, warnings
}
func runUnload(cmd *cobra.Command) error {
	sh, err := requireHook(cmd, "unload")
	if err != nil {
		return err
	}
	keys := loadedKeys(os.Getenv(envLoaded))
	script, err := buildUnloadScript(sh, keys)
	if err != nil {
		return err
	}
	fmt.Fprintf(cmd.ErrOrStderr(), "Unloaded %s.\n", plural(len(keys), "secret"))
	_, err = fmt.Fprint(cmd.OutOrStdout(), script)
	return err
}

// buildUnloadScript unsets every key, then ENVPIN_LOADED itself.
func buildUnloadScript(sh shellquote.Shell, keys []string) (string, error) {
	var b strings.Builder
	for _, k := range append(append([]string{}, keys...), envLoaded) {
		line, err := shellquote.Unset(sh, k)
		if err != nil {
			continue // not a valid variable name: nothing to unset
		}
		b.WriteString(line)
		b.WriteByte('\n')
	}
	return b.String(), nil
}
