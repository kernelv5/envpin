package cli

import (
	"fmt"
	"os"

	"github.com/kernelv5/envpin/internal/config"
	"github.com/spf13/cobra"
)

func init() { registerServerSub(newServerInstallCmd) }

func newServerInstallCmd() *cobra.Command {
	var system, dryRun bool
	cmd := &cobra.Command{
		Use:   "install [--system] [--dry-run] [--config path]",
		Short: "Set the server up to start automatically, start it and show the credentials",
		Long: `Set the ep server up to start automatically, start it now, and show the admin
credentials and how to connect. Run it once; you do not need to keep a terminal open.

  Linux    a systemd user service (~/.config/systemd/user/envpin.service), no root
           needed. --system installs a system-wide unit instead (run with sudo; the
           service runs as the invoking user).
  macOS    a launchd agent (~/Library/LaunchAgents/dev.envpin.server.plist), logging to
           ~/Library/Logs/envpin/.
  Windows  an entry that starts the server in the background when you sign in. No
           Administrator rights are needed; the log is <data dir>\server.log.
           --system installs a Windows service instead (starts at boot, runs as
           LocalSystem; run it from an elevated PowerShell).

With unlock.mode "password" an automatically started server cannot ask for the master
password: provide ENVPIN_MASTER_PASSWORD to it, or switch to a key file first with
'ep server rekey --to keyfile'.

--dry-run prints what would be set up and changes nothing. To undo: ep server uninstall.`,
		Example: `  ep server install
  ep server install --dry-run
  sudo ep server install --system`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return installServer(cmd, system, dryRun)
		},
	}
	cmd.Flags().String("config", "", "path to envpin-server.yaml (env: ENVPIN_CONFIG)")
	cmd.Flags().BoolVar(&system, "system", false, "install machine-wide: a systemd system unit on Linux (needs root), a Windows service on Windows (needs Administrator)")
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
