package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"github.com/kernelv5/envpin/internal/app"
	"github.com/kernelv5/envpin/internal/config"
	"github.com/kernelv5/envpin/internal/service"
	"github.com/kernelv5/envpin/internal/store"
	"github.com/kernelv5/envpin/internal/unlock"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"golang.org/x/term"
)

func init() { register(newServerCmd) }

// terminalPrompt reads a secret from the terminal without echo. With confirm it
// asks twice and requires both entries to match.
func terminalPrompt(label string, confirm bool) ([]byte, error) {
	fd := int(os.Stdin.Fd())
	if !term.IsTerminal(fd) {
		return nil, errors.New("no terminal to read the password from; set ENVPIN_MASTER_PASSWORD (or ENVPIN_NEW_MASTER_PASSWORD for rekey)")
	}
	fmt.Fprint(os.Stderr, label)
	first, err := term.ReadPassword(fd)
	fmt.Fprintln(os.Stderr)
	if err != nil {
		return nil, err
	}
	if !confirm {
		return first, nil
	}
	fmt.Fprint(os.Stderr, "Confirm "+lowerFirst(label))
	second, err := term.ReadPassword(fd)
	fmt.Fprintln(os.Stderr)
	if err != nil {
		wipe(first)
		return nil, err
	}
	defer wipe(second)
	if string(first) != string(second) {
		wipe(first)
		return nil, errors.New("the two entries do not match")
	}
	return first, nil
}

// servicePrompt is used when running as a service, where nobody can type a password.
func servicePrompt(label string, confirm bool) ([]byte, error) {
	return nil, errors.New("a service cannot prompt for the master password; provide ENVPIN_MASTER_PASSWORD to the service, or switch to keyfile mode (ep server rekey --to keyfile)")
}

func lowerFirst(s string) string {
	if s != "" && s[0] >= 'A' && s[0] <= 'Z' {
		return string(s[0]+'a'-'A') + s[1:]
	}
	return s
}

func wipe(b []byte) {
	for i := range b {
		b[i] = 0
	}
}

func loadServerConfig(fs *pflag.FlagSet, stderr io.Writer) (*config.Server, error) {
	cfg, created, err := config.LoadServer("", fs)
	if err != nil {
		return nil, err
	}
	if created {
		fmt.Fprintf(stderr, "Created default server configuration at %s\n", cfg.Path)
	}
	return cfg, nil
}

// serverRunLong describes the foreground server (shared by `ep server run` and the
// compatibility form `ep server --flag ...`).
const serverRunLong = `Run the ep server in this terminal: the encrypted store, the REST API, the web UI
and the MCP endpoint. Most people do not need this: 'ep server install' sets the server
up to start automatically and starts it.

By default it listens on 127.0.0.1:7700 only. To accept remote clients set
--address 0.0.0.0 (or an interface address) together with --tls: the server refuses
to start beyond loopback without TLS. Without --tls-cert/--tls-key it generates a
self-signed certificate on first run (in <data dir>/tls) and prints its SHA-256
fingerprint, which 'ep configure' pins. --allowed-cidrs limits which client
addresses may connect (checked before authentication; the local machine is always
allowed).

Settings come from the config file (envpin-server.yaml, created with defaults on
first run), environment variables (ENVPIN_LISTEN_PORT, ...) and these flags;
precedence is flag > env > file > default.

On first run the server creates an "admin" user with an admin token and a web password,
saved owner-only to <data dir>/admin-token.txt. They are also printed once when the
server runs in an interactive terminal (never into service logs or redirected output).

Stop it with Ctrl+C (SIGINT) or SIGTERM; in-flight requests are finished first.`

// runServer runs the server in the foreground until it is stopped.
func runServer(cmd *cobra.Command) error {
	if service.IsService() {
		// Started by the Windows service manager: stop on Stop/Shutdown instead of
		// waiting for a signal.
		return service.RunService(service.Name, func(ctx context.Context, stdout, stderr io.Writer) error {
			cfg, err := loadServerConfig(cmd.Flags(), stderr)
			if err != nil {
				return err
			}
			return app.Serve(ctx, cfg, stdout, stderr, servicePrompt)
		})
	}
	cfg, err := loadServerConfig(cmd.Flags(), cmd.ErrOrStderr())
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return app.Serve(ctx, cfg, cmd.OutOrStdout(), cmd.ErrOrStderr(), terminalPrompt)
}

func newServerCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "server",
		Short: "Install, check and control the ep server",
		Long: `The ep server holds the encrypted store and serves the REST API, the web UI and the
MCP endpoint.

  ep server install       set it up to start automatically, start it, show the credentials
  ep server status        is it installed and running? version, address, file locations
  ep server stop | start  stop or start the installed server
  ep server reset-admin   lost the admin token or web password? issue new ones
  ep server uninstall     remove the auto-start (your data is kept)
  ep server run           run it in this terminal instead (stops with Ctrl+C)

'ep server' alone shows the status and this list.`,
		Example: `  ep server install
  ep server status
  ep server run --port 8800
  ep server rekey --to password`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			// Compatibility: service units written by earlier versions, and `ep server
			// --port ...`, run the server. A bare `ep server` shows where things stand.
			if service.IsService() || anyLocalFlagSet(cmd) {
				return runServer(cmd)
			}
			if err := printServerStatus(cmd, false); err != nil {
				return err
			}
			fmt.Fprintln(cmd.OutOrStdout())
			return cmd.Help()
		},
	}
	config.BindServerFlags(cmd.Flags())
	cmd.Flags().VisitAll(func(f *pflag.Flag) { f.Hidden = true }) // documented on `ep server run`
	addServerSubcommands(cmd)
	return cmd
}

// anyLocalFlagSet reports whether one of the command's own flags was given.
func anyLocalFlagSet(cmd *cobra.Command) bool {
	set := false
	cmd.LocalFlags().VisitAll(func(f *pflag.Flag) {
		if f.Changed {
			set = true
		}
	})
	return set
}

func init() { registerServerSub(newServerRunCmd) }

func newServerRunCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "run",
		Short: "Run the server in this terminal",
		Long:  serverRunLong,
		Example: `  ep server run
  ep server run --port 8800
  ep server run --address 0.0.0.0 --tls --allowed-cidrs 10.0.0.0/8`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error { return runServer(cmd) },
	}
	config.BindServerFlags(cmd.Flags())
	return cmd
}

func init() { registerServerSub(newServerRekeyCmd) }

func newServerRekeyCmd() *cobra.Command {
	var to, keyFile string
	// The server's config flags are shared with this command (same *pflag.Flag values, so
	// their Changed state is visible through cfgFlags), except --key-file, which here
	// means the NEW key file.
	cfgFlags := pflag.NewFlagSet("server-config", pflag.ContinueOnError)
	config.BindServerFlags(cfgFlags)
	cmd := &cobra.Command{
		Use:   "rekey --to keyfile|password [--key-file path]",
		Short: "Change the master key (keyfile <-> password) without touching the data",
		Long: `Change how the data file is unlocked. Only the data key is re-wrapped under the new
master key; secrets are not re-encrypted. The server must not be running.

  --to keyfile    switch to (or rotate) a master key file. With --key-file PATH an existing
                  key file is adopted, or a new one is created there; without it a new key
                  is written to the configured unlock.key_file.
  --to password   switch to a master password (asked twice, or ENVPIN_NEW_MASTER_PASSWORD).

The current master key is read the usual way (config file / env: key file, or
ENVPIN_MASTER_PASSWORD / prompt). All the other server flags (--data-dir, --config,
--unlock-mode, ...) apply here too; note that --key-file on this command names the NEW
key file, so point at the current one with ENVPIN_UNLOCK_KEY_FILE or the config file.
Back up the key file (or remember the password): without it the data cannot be decrypted.`,
		Example: `  ep server rekey --to password
  ep server rekey --to keyfile --key-file /secure/usb/master.key`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if to == "" {
				return errors.New("--to keyfile|password is required")
			}
			cfg, err := loadServerConfig(cfgFlags, cmd.ErrOrStderr())
			if err != nil {
				return err
			}
			st, err := store.Open(unlock.DBPath(cfg))
			if err != nil {
				return err
			}
			defer st.Close()
			msg, err := unlock.Rekey(st, cfg, unlock.RekeyRequest{To: to, KeyFile: keyFile},
				unlock.Options{Prompt: terminalPrompt, Warn: cmd.ErrOrStderr()})
			if err != nil {
				return err
			}
			fmt.Fprintln(cmd.OutOrStdout(), msg)
			return nil
		},
	}
	cfgFlags.VisitAll(func(f *pflag.Flag) {
		if f.Name != "key-file" {
			cmd.Flags().AddFlag(f)
		}
	})
	cmd.Flags().StringVar(&to, "to", "", "new unlock mode: keyfile or password")
	cmd.Flags().StringVar(&keyFile, "key-file", "", "keyfile mode: existing key file to adopt, or where to create the new one (default: unlock.key_file)")
	return cmd
}
