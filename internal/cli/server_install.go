package cli

import (
	"fmt"
	"os"

	"github.com/kernelv5/envpin/internal/config"
	"github.com/kernelv5/envpin/internal/service"
	"github.com/spf13/cobra"
)

func init() { registerServerSub(newServerInstallCmd) }

func newServerInstallCmd() *cobra.Command {
	var system, dryRun bool
	cmd := &cobra.Command{
		Use:   "install [--system] [--dry-run] [--config path]",
		Short: "Install envpin as a service (systemd, launchd or Windows service)",
		Long: `Install the ep server as a service that starts at boot or login and runs
` + "`ep server --config <path>`" + ` with the absolute path of this binary and of the
server config file (created with defaults if missing).

  Linux    a systemd user unit at ~/.config/systemd/user/envpin.service (no root needed).
           --system writes /etc/systemd/system/envpin.service instead (needs root; the
           service runs as the invoking user, i.e. SUDO_USER).
  macOS    a launchd agent at ~/Library/LaunchAgents/dev.envpin.server.plist, logging to
           ~/Library/Logs/envpin/.
  Windows  a service named "envpin" (automatic start, LocalSystem). Run it from an
           elevated (Administrator) PowerShell. SYSTEM is added to the owner-only access
           lists of the data directory, the key file and the config file so the service
           can read them.

With unlock.mode "password" a service cannot prompt for the master password: provide
ENVPIN_MASTER_PASSWORD through the service manager (the command shows how), or switch
to keyfile mode with 'ep server rekey --to keyfile'.

The service is not started automatically. After installing, the exact commands to start
it, check its status, read its logs and remove it are printed. --dry-run prints
everything that would be written or created and changes nothing.`,
		Example: `  ep server install --dry-run
  ep server install
  sudo ep server install --system`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			out, errw := cmd.OutOrStdout(), cmd.ErrOrStderr()
			// Fail before anything is loaded, created or printed.
			if err := service.Preflight(system, dryRun); err != nil {
				return err
			}
			if note := service.AdoptInvokingUser(system); note != "" {
				fmt.Fprintln(errw, note)
			}
			cfg, err := loadInstallConfig(cmd, dryRun)
			if err != nil {
				return err
			}
			return service.Install(service.Options{Cfg: cfg, System: system, DryRun: dryRun, Out: out, Err: errw})
		},
	}
	cmd.Flags().String("config", "", "path to envpin-server.yaml (env: ENVPIN_CONFIG)")
	cmd.Flags().BoolVar(&system, "system", false, "Linux: install a system-wide unit in /etc/systemd/system (needs root) instead of a user unit")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "print what would be written or created, change nothing")
	return cmd
}

// loadInstallConfig loads the server configuration like `ep server` does. With
// --dry-run a missing config file is not created: the defaults are used instead.
func loadInstallConfig(cmd *cobra.Command, dryRun bool) (*config.Server, error) {
	if dryRun {
		path := config.DefaultServerPath()
		if p, _ := cmd.Flags().GetString("config"); p != "" {
			path = config.ExpandHome(p)
		}
		if _, err := os.Stat(path); os.IsNotExist(err) {
			cfg := config.DefaultServer()
			cfg.Path = path
			fmt.Fprintf(cmd.ErrOrStderr(), "Note: %s does not exist; a real install creates it with the default settings.\n", path)
			return &cfg, nil
		}
	}
	return loadServerConfig(cmd.Flags(), cmd.ErrOrStderr())
}
