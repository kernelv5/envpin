package cli

import (
	"embed"
	"fmt"
	"os"
	"strings"

	"github.com/kernelv5/envpin/internal/shellquote"
	"github.com/spf13/cobra"
)

func init() { register(newShellCmd) }

// Environment variables of the shell hook protocol (docs/architecture.md, "Shell hook protocol").
const (
	envHook     = "ENVPIN_HOOK"     // set by the shell function, for one child only: bash | zsh | powershell
	envLoaded   = "ENVPIN_LOADED"   // comma-separated names of the variables `load` set
	envSecurity = "ENVPIN_SECURITY" // "off" = show/get print clear text (this shell session only)
)

//go:embed hooks/envpin.bash hooks/envpin.zsh hooks/envpin.ps1
var hookFS embed.FS

// hookScript returns the shell function that wraps the envpin binary for sh.
// Line endings are normalised to LF (a Windows checkout may have converted the files).
func hookScript(sh shellquote.Shell) (string, error) {
	name := map[shellquote.Shell]string{
		shellquote.Bash:       "hooks/envpin.bash",
		shellquote.Zsh:        "hooks/envpin.zsh",
		shellquote.PowerShell: "hooks/envpin.ps1",
	}[sh]
	if name == "" {
		return "", fmt.Errorf("unsupported shell %q", sh)
	}
	b, err := hookFS.ReadFile(name)
	if err != nil {
		return "", err
	}
	return strings.ReplaceAll(string(b), "\r\n", "\n"), nil
}

func newShellCmd() *cobra.Command {
	sh := &cobra.Command{
		Use:   "shell",
		Short: "Shell integration (the hook that lets load, unload and security change your shell)",
		Args:  cobra.NoArgs,
		RunE:  func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
	}
	sh.AddCommand(newShellInitCmd())
	return sh
}

func newShellInitCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "init <bash|zsh|powershell>",
		Short: "Print the one-time shell hook",
		Long: `Prints a shell function named "ep" that you add to your shell profile once.

A program cannot change the environment of the terminal that started it. The function
calls the real envpin for "load", "unload", "security" and "secrets load|unload", and
runs the shell code it prints in your current session (the same way conda and direnv
work). Every other command passes straight through to the program. Values are never
written to disk by the hook.

Add ONE line to your profile:
  bash        ~/.bashrc       eval "$(ep shell init bash)"
  zsh         ~/.zshrc        eval "$(ep shell init zsh)"
  PowerShell  $PROFILE        Invoke-Expression (& ep shell init powershell | Out-String)

--json does not apply to load, unload and security when they run through the hook:
standard output is shell code, so messages go to standard error and --json is ignored.

load never sets variables that change how envpin or your shell runs code (PATH, LD_*,
ENVPIN_*, PROMPT_COMMAND, ...), values too large for the environment, or variables you already
have in this shell; each is skipped with a warning. Use "ep run -- <command>" for those.

PowerShell: $? stays True after a failed load/unload/security (a function cannot pass envpin's
arguments through unchanged and also set $?). Check $LASTEXITCODE instead, which holds the exit
code: ep load; if ($LASTEXITCODE -eq 0) { ... }`,
		Example: `  eval "$(ep shell init bash)"
  Invoke-Expression (& ep shell init powershell | Out-String)`,
		Args:      cobra.ExactArgs(1),
		ValidArgs: []string{"bash", "zsh", "powershell"},
		RunE: func(cmd *cobra.Command, args []string) error {
			sh, err := shellquote.ParseShell(args[0])
			if err != nil {
				return err
			}
			script, err := hookScript(sh)
			if err != nil {
				return err
			}
			_, err = fmt.Fprint(cmd.OutOrStdout(), script)
			return err
		},
	}
}

// hookMode reports the shell the hook asked for (from ENVPIN_HOOK). ok is false when the
// command was not started by the hook function.
func hookMode() (sh shellquote.Shell, ok bool, err error) {
	v := strings.TrimSpace(os.Getenv(envHook))
	if v == "" {
		return "", false, nil
	}
	sh, err = shellquote.ParseShell(v)
	if err != nil {
		return "", false, fmt.Errorf("%s=%q is not a supported shell (bash, zsh or powershell): re-run `ep shell init <shell>`", envHook, v)
	}
	return sh, true, nil
}

// requireHook returns the hook shell. When the command was not started by the hook function it
// prints how to install it (to stderr) and returns exit code 1 without a further error message.
func requireHook(cmd *cobra.Command, what string) (shellquote.Shell, error) {
	sh, ok, err := hookMode()
	if err != nil {
		return "", err
	}
	if !ok {
		printHookHelp(cmd, what)
		return "", &exitError{code: 1}
	}
	return sh, nil
}

// printHookHelp explains how to add the shell hook and suggests `ep run`.
func printHookHelp(cmd *cobra.Command, what string) {
	w := cmd.ErrOrStderr()
	fmt.Fprintf(w, "Error: `ep %s` needs the ep shell hook, and it is not active in this shell.\n", what)
	fmt.Fprint(w, `
A program cannot change the environment of the terminal that started it, so envpin uses
a small shell function. Add ONE line to your shell profile, then open a new terminal:

  bash        ~/.bashrc    eval "$(ep shell init bash)"
  zsh         ~/.zshrc     eval "$(ep shell init zsh)"
  PowerShell  $PROFILE     Invoke-Expression (& ep shell init powershell | Out-String)

To use the current terminal right away, run that line once now.

If you only need secrets for one command, no hook is needed:
  ep run -- <command>
`)
}

// loadedKeys parses the ENVPIN_LOADED value, dropping empty entries, duplicates and names
// that are not valid environment variable names.
func loadedKeys(v string) []string {
	var out []string
	seen := map[string]bool{}
	for _, k := range strings.Split(v, ",") {
		k = strings.TrimSpace(k)
		if k == "" || seen[k] || !shellquote.ValidKey(k) {
			continue
		}
		seen[k] = true
		out = append(out, k)
	}
	return out
}

// plural renders "1 secret" / "5 secrets".
func plural(n int, one string) string {
	if n == 1 {
		return fmt.Sprintf("1 %s", one)
	}
	return fmt.Sprintf("%d %ss", n, one)
}
