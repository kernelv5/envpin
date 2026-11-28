package cli

import (
	"fmt"

	"github.com/spf13/cobra"
)

func init() { register(newCompletionCmd) }

func newCompletionCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "completion <bash|zsh|powershell>",
		Short: "Print a tab-completion script",
		Long:  "Prints a tab-completion script for your shell to stdout. Load it from your shell profile.",
		Example: `  # bash (~/.bashrc)
  source <(ep completion bash)

  # zsh (~/.zshrc)
  source <(ep completion zsh)

  # PowerShell ($PROFILE)
  ep completion powershell | Out-String | Invoke-Expression`,
		Args:      cobra.ExactArgs(1),
		ValidArgs: []string{"bash", "zsh", "powershell"},
		RunE: func(cmd *cobra.Command, args []string) error {
			out := cmd.OutOrStdout()
			switch args[0] {
			case "bash":
				return cmd.Root().GenBashCompletionV2(out, true)
			case "zsh":
				return cmd.Root().GenZshCompletion(out)
			case "powershell":
				return cmd.Root().GenPowerShellCompletionWithDesc(out)
			}
			return fmt.Errorf("unsupported shell %q: use bash, zsh or powershell", args[0])
		},
	}
}
