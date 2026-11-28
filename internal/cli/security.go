package cli

import (
	"fmt"

	"github.com/kernelv5/envpin/internal/shellquote"
	"github.com/spf13/cobra"
)

func init() { register(newSecurityCmd) }

func newSecurityCmd() *cobra.Command {
	sec := &cobra.Command{
		Use:   "security [status|on|off]",
		Short: "Show, or turn off and on, masking of values in this terminal session",
		Long: `By default "show" and "secrets get" mask sensitive values (first 4 characters, then ********).

  ep security off   shows values in clear text in THIS terminal session only. It prints a
                         warning and asks for confirmation (--yes skips it).
  ep security on    masks values again.
  ep security       shows the current state.

The state is the shell variable ENVPIN_SECURITY, set through the shell hook (see "envpin
shell init --help"), so it ends with the terminal: a new terminal always starts masked.
Run-only tokens never receive values, so "security off" has no effect for them.
Through the hook, standard output is shell code, so messages go to standard error and --json
is ignored.`,
		Example: `  ep security
  ep security off
  ep security on`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error { return runSecurityStatus(cmd) },
	}
	var yes bool
	off := &cobra.Command{
		Use:   "off",
		Short: "Show values in clear text in this terminal session (asks for confirmation)",
		Args:  cobra.NoArgs,
		RunE:  func(cmd *cobra.Command, _ []string) error { return runSecurityOff(cmd, yes) },
	}
	off.Flags().BoolVarP(&yes, "yes", "y", false, "do not ask for confirmation")
	sec.AddCommand(
		off,
		&cobra.Command{
			Use:   "on",
			Short: "Mask values again in this terminal session",
			Args:  cobra.NoArgs,
			RunE:  func(cmd *cobra.Command, _ []string) error { return runSecurityOn(cmd) },
		},
		&cobra.Command{
			Use:   "status",
			Short: "Show whether values are masked in this terminal session",
			Args:  cobra.NoArgs,
			RunE:  func(cmd *cobra.Command, _ []string) error { return runSecurityStatus(cmd) },
		},
	)
	return sec
}

func securityState(off bool) string {
	if off {
		return "off"
	}
	return "on"
}

// runSecurityStatus prints the state. Through the hook stdout is evaluated as code, so the
// text goes to stderr there; otherwise it is normal output on stdout.
func runSecurityStatus(cmd *cobra.Command) error {
	_, inHook, err := hookMode()
	if err != nil {
		return err
	}
	off := securityOff()
	if inHook {
		if off {
			fmt.Fprintln(cmd.ErrOrStderr(), "Security is off: values are shown in clear text in this terminal session. Run `ep security on` to mask them.")
		} else {
			fmt.Fprintln(cmd.ErrOrStderr(), "Security is on: sensitive values are masked.")
		}
		return nil
	}
	if global.JSON {
		return printJSON(cmd, map[string]string{"security": securityState(off)})
	}
	if off {
		fmt.Fprintln(cmd.OutOrStdout(), "Security is off: values are shown in clear text in this terminal session.")
	} else {
		fmt.Fprintln(cmd.OutOrStdout(), "Security is on: sensitive values are masked.")
	}
	return nil
}

func runSecurityOff(cmd *cobra.Command, yes bool) error {
	sh, err := requireHook(cmd, "security off")
	if err != nil {
		return err
	}
	w := cmd.ErrOrStderr()
	if securityOff() {
		fmt.Fprintln(w, "Security is already off in this terminal session.")
		return nil
	}
	fmt.Fprintln(w, "WARNING: values will be shown in clear text in this terminal session (`ep show`, `ep secrets get`)")
	fmt.Fprintln(w, "until you run `ep security on` or close the terminal. Anyone who can see your screen or scrollback can read them.")
	if !yes {
		ok, err := confirmPrompt(cmd, "Turn masking off for this session?")
		if err != nil {
			return err
		}
		if !ok {
			fmt.Fprintln(w, "Cancelled: values stay masked.")
			return &exitError{code: 1}
		}
	}
	line, err := shellquote.Export(sh, envSecurity, "off")
	if err != nil {
		return err
	}
	fmt.Fprintln(w, "Security is off for this terminal session. Run `ep security on` to mask values again.")
	_, err = fmt.Fprintln(cmd.OutOrStdout(), line)
	return err
}

func runSecurityOn(cmd *cobra.Command) error {
	sh, err := requireHook(cmd, "security on")
	if err != nil {
		return err
	}
	line, err := shellquote.Unset(sh, envSecurity)
	if err != nil {
		return err
	}
	fmt.Fprintln(cmd.ErrOrStderr(), "Security is on: sensitive values are masked.")
	_, err = fmt.Fprintln(cmd.OutOrStdout(), line)
	return err
}
