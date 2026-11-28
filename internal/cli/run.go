package cli

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"

	"github.com/kernelv5/envpin/internal/redact"
	"github.com/kernelv5/envpin/internal/wire"
	"github.com/spf13/cobra"
)

func init() { register(newRunCmd) }

// Exit codes used when the command cannot be run at all (shell convention).
const (
	exitCannotRun = 126 // found, but could not be started
	exitNotFound  = 127 // not found
)

const runLong = `Runs a command with the matching secrets injected into its environment only.

The secrets exist only in the child process. They are never printed, never written
to disk and never put on the command line. Everything the command writes to stdout
and stderr is scanned, and any secret value found there is replaced by
[REDACTED:KEY] (exact match on sensitive values, best effort: it does not stop a
deliberately encoded or transformed leak). Because of that, the command's stdout and
stderr are pipes, not a terminal. Stdin is passed through unchanged.

The command's environment is yours plus the secrets; a secret overrides a variable of
the same name. Secrets past their expiry date are skipped with a warning on stderr.
--tag is repeatable and all tags must match. envpin's own flags go before the command;
everything from the command on is passed to it unchanged. The "--" before the command is
recommended (and needed if the command itself starts with "-"), but optional: PowerShell
drops a bare "--" when calling the ep shell-hook function.

The exit code of the command is the exit code of ep run. 127 means the command
was not found and 126 that it could not be started (including: it is a directory, or the
environment is too large for the operating system). Ctrl-C goes to the command, not to
envpin, so its exit code is not lost; on Linux and macOS SIGTERM, SIGHUP and SIGQUIT
sent to envpin are forwarded to the command (without a terminal, the command runs in its
own process group and the signal goes to the whole group). SIGINT is forwarded only without
a terminal: in a terminal the command already gets Ctrl-C from the terminal itself. On Linux the
command is also killed if envpin is killed with SIGKILL.

This is the way for AI agents and scripts to use credentials. It works with normal,
read-only and run-only tokens (run-only tokens can do nothing else with values).
--json is ignored: stdout belongs to the command.

For an agent (token from the environment, not a file):

  export ENVPIN_TOKEN=epk_...        # run-only, 24 h, workspace "ai-agent"
  export ENVPIN_WORKSPACE=ai-agent   # the token's workspace
  ep run --tag backend -- npm test

Instruction line for the agent's CLAUDE.md / AGENTS.md:

  Use ` + "`ep run -- <cmd>`" + ` for anything needing credentials. Never print or ` + "`export`" + ` secrets.`

// newRunCmd builds `ep run` (SPEC 6, 8).
func newRunCmd() *cobra.Command {
	var tags []string
	cmd := &cobra.Command{
		Use:   "run [--tag t]... -- <command> [args...]",
		Short: "Run a command with secrets injected into its environment only",
		Long:  runLong,
		Example: `  ep run -- npm test
  ep run --tag backend -- go run ./cmd/api
  ep run -w ai-agent --tag backend --tag stripe -- ./deploy.sh --dry-run`,
		Args: cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			// Flag parsing stops at the first non-flag argument (SetInterspersed below), so
			// everything from the command on - including its own flags and any later "--" -
			// belongs to the command. A leading "--" is consumed by the flag parser.
			if len(args) == 0 {
				return errors.New("no command given: ep run [--tag t]... -- <command> [args...]")
			}
			return runCommand(cmd, tags, args)
		},
	}
	cmd.Flags().StringArrayVar(&tags, "tag", nil, "only secrets with this tag (repeatable; all must match)")
	// PowerShell drops a bare "--" from a function's arguments, so with the shell hook
	// loaded `ep run --tag x -- cmd` arrives without it (D28). Stopping flag parsing at
	// the command makes "--" optional while still protecting the command's own flags.
	cmd.Flags().SetInterspersed(false)
	return cmd
}

// runCommand fetches the secrets, starts argv with them in its environment and returns the
// child's exit code as an *exitError (nil when it is 0).
func runCommand(cmd *cobra.Command, tags []string, argv []string) error {
	stderr := cmd.ErrOrStderr()

	// Resolve the program first: a typo should not cost an API call or an audit event.
	if hasPathSeparator(argv[0]) {
		if fi, err := os.Stat(argv[0]); err == nil && fi.IsDir() {
			fmt.Fprintf(stderr, "envpin: cannot run %s: is a directory\n", argv[0])
			return &exitError{exitCannotRun}
		}
	}
	path, err := exec.LookPath(argv[0])
	if err != nil {
		if errors.Is(err, exec.ErrNotFound) || errors.Is(err, fs.ErrNotExist) {
			fmt.Fprintf(stderr, "envpin: command not found: %s\n", argv[0])
			return &exitError{exitNotFound}
		}
		fmt.Fprintf(stderr, "envpin: cannot run %s: %s\n", argv[0], startReason(err))
		return &exitError{exitCannotRun}
	}

	s, err := openSession(cmd)
	if err != nil {
		return err
	}
	resp, err := s.API.Env(wire.EnvRequest{Workspace: s.Workspace, Tags: tags, Shell: "json", Purpose: "run"})
	if err != nil {
		return friendly(err)
	}
	for _, k := range resp.Skipped {
		fmt.Fprintf(stderr, "warning: skipped expired secret %s\n", k)
	}

	vars := make([]wire.EnvVar, 0, len(resp.Vars))
	for _, v := range resp.Vars {
		if v.Key == "" || strings.ContainsAny(v.Key, "=\x00") || strings.ContainsRune(v.Value, 0) {
			fmt.Fprintf(stderr, "warning: skipped %q: not usable as an environment variable\n", v.Key)
			continue
		}
		vars = append(vars, v)
	}

	// Hide sensitive values, and the API token if it is in the environment.
	var secrets []redact.Secret
	for _, v := range vars {
		if v.Sensitive {
			secrets = append(secrets, redact.Secret{Key: v.Key, Value: v.Value})
		}
	}
	if tok := os.Getenv("ENVPIN_TOKEN"); tok != "" {
		secrets = append(secrets, redact.Secret{Key: "ENVPIN_TOKEN", Value: tok})
	}
	red := redact.New(secrets)

	child := exec.Command(path, argv[1:]...)
	child.Args[0] = argv[0]
	child.Env = mergeEnv(os.Environ(), vars, envCaseInsensitive)
	var ownGroup bool
	child.SysProcAttr, ownGroup = childGroupMode()
	// On Linux the child must be started from a thread that stays alive until it is waited for
	// (Pdeathsig); the lock is released when runCommand returns, after Wait.
	defer lockChildThread()()
	child.Stdin = cmd.InOrStdin()
	var closers []io.Closer
	child.Stdout, child.Stderr = cmd.OutOrStdout(), stderr
	if !red.Empty() {
		so, se := red.Writer(child.Stdout), red.Writer(child.Stderr)
		child.Stdout, child.Stderr = so, se
		closers = append(closers, so, se)
	}

	// Catch signals before the child starts so there is no window where Ctrl-C kills us
	// and loses the child's exit code.
	sigs := make(chan os.Signal, 4)
	signal.Notify(sigs, signalsToCatch(ownGroup)...)
	defer signal.Stop(sigs)

	if err := child.Start(); err != nil {
		code := exitCannotRun
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, exec.ErrNotFound) {
			code = exitNotFound
		}
		if isArgTooLong(err) {
			fmt.Fprint(stderr, tooBigMessage(argv[0], vars))
			return &exitError{exitCannotRun}
		}
		fmt.Fprintf(stderr, "envpin: cannot run %s: %s\n", argv[0], startReason(err))
		return &exitError{code}
	}
	done := make(chan struct{})
	go func() {
		for {
			select {
			case sig := <-sigs:
				forwardSignal(child.Process, sig, ownGroup)
			case <-done:
				return
			}
		}
	}()
	waitErr := child.Wait()
	close(done)

	// Flush bytes held back by the redactors, after the child (and its pipes) are done.
	for _, c := range closers {
		_ = c.Close()
	}

	var ee *exec.ExitError
	switch {
	case waitErr == nil:
		return nil
	case errors.As(waitErr, &ee):
		if code := exitCodeOf(ee.ProcessState); code != 0 {
			return &exitError{code}
		}
		return nil
	default:
		// I/O error copying the output; the command itself ran.
		fmt.Fprintf(stderr, "envpin: %v\n", waitErr)
		return &exitError{exitCannotRun}
	}
}

// startReason is a short reason for a failed start without the full path noise.
func startReason(err error) string {
	var pe *fs.PathError
	if errors.As(err, &pe) {
		return pe.Err.Error()
	}
	return err.Error()
}

// mergeEnv returns base with vars set. A var replaces an existing entry of the same name
// (case-insensitively on Windows, where environment names are case-insensitive).
func mergeEnv(base []string, vars []wire.EnvVar, caseInsensitive bool) []string {
	norm := func(s string) string {
		if caseInsensitive {
			return strings.ToUpper(s)
		}
		return s
	}
	set := make(map[string]struct{}, len(vars))
	for _, v := range vars {
		set[norm(v.Key)] = struct{}{}
	}
	out := make([]string, 0, len(base)+len(vars))
	for _, e := range base {
		if _, replaced := set[norm(envName(e))]; !replaced {
			out = append(out, e)
		}
	}
	for _, v := range vars {
		out = append(out, v.Key+"="+v.Value)
	}
	return out
}

// envName is the name part of "NAME=value". Windows has hidden entries like "=C:=C:\dir"
// whose name starts with '='.
func envName(entry string) string {
	i := strings.IndexByte(entry[min(1, len(entry)):], '=')
	if i < 0 {
		return entry
	}
	return entry[:i+min(1, len(entry))]
}

func hasPathSeparator(s string) bool { return strings.ContainsAny(s, "/"+string(filepath.Separator)) }

// maxEnvVarBytes is the per-variable limit of Linux (MAX_ARG_STRLEN, 128 KiB including
// the NUL). The kernel rejects the exec with E2BIG; ep does not work around it.
const maxEnvVarBytes = 128 * 1024

// tooBigMessage explains an "argument list too long" failure. It names the keys and sizes
// of oversized secrets, never values.
func tooBigMessage(cmdName string, vars []wire.EnvVar) string {
	var big []string
	for _, v := range vars {
		if n := len(v.Key) + len(v.Value) + 2; n >= maxEnvVarBytes {
			big = append(big, fmt.Sprintf("%s (%d KiB)", v.Key, n/1024))
		}
	}
	msg := fmt.Sprintf("envpin: cannot run %s: the environment is too large for the operating system (argument list too long)\n", cmdName)
	if len(big) > 0 {
		msg += fmt.Sprintf("  secrets over the limit of %d KiB per variable on Linux: %s\n", maxEnvVarBytes/1024, strings.Join(big, ", "))
	} else {
		msg += "  the secrets together (plus your own environment) exceed the operating system limit\n"
	}
	return msg + "  narrow the selection with --tag so fewer or smaller secrets are injected\n"
}
