package cli

import (
	"bufio"
	"bytes"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/kernelv5/envpin/internal/auth"
	"github.com/kernelv5/envpin/internal/config"
	"github.com/kernelv5/envpin/internal/service"
	"github.com/kernelv5/envpin/internal/store"
	"github.com/kernelv5/envpin/internal/unlock"
	"github.com/kernelv5/envpin/internal/version"
	"github.com/kernelv5/envpin/internal/wire"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"golang.org/x/term"
)

func init() {
	registerServerSub(newServerStatusCmd)
	registerServerSub(newServerStartCmd)
	registerServerSub(newServerStopCmd)
	registerServerSub(newServerUninstallCmd)
	registerServerSub(newServerResetAdminCmd)
	registerServerSub(newServerBackgroundCmd)
}

// serverStartWait is how long install/start wait for the server to answer.
var serverStartWait = 20 * time.Second

// managedConfig loads the configuration of the installed server without creating any
// file: the config path comes from --config, else from the auto-start registration,
// else the default location. A missing file means the built-in defaults.
func managedConfig(cmd *cobra.Command) (*config.Server, error) {
	fs := pflag.NewFlagSet("server", pflag.ContinueOnError)
	fs.SetOutput(io.Discard)
	config.BindServerFlags(fs)
	args := service.RegisteredArgs()
	if f := cmd.Flags().Lookup("config"); f != nil && f.Value.String() != "" {
		args = []string{"--config", f.Value.String()}
	}
	if err := fs.Parse(args); err != nil {
		return nil, fmt.Errorf("read the registered server flags: %w", err)
	}
	path := config.DefaultServerPath()
	if p, _ := fs.GetString("config"); p != "" {
		path = config.ExpandHome(p)
	}
	if _, err := os.Stat(path); os.IsNotExist(err) {
		cfg := config.DefaultServer()
		cfg.Path = path
		return &cfg, nil
	}
	cfg, _, err := config.LoadServer("", fs)
	return cfg, err
}

// serverURL is the address a client on this machine uses to reach the server.
func serverURL(cfg *config.Server) string {
	host, port, err := net.SplitHostPort(cfg.Addr())
	if err != nil {
		return ""
	}
	if ip := net.ParseIP(host); ip == nil || ip.IsUnspecified() {
		host = "127.0.0.1"
	}
	scheme := "http"
	if cfg.TLS.Enabled {
		scheme = "https"
	}
	return scheme + "://" + net.JoinHostPort(host, port)
}

// probeServer asks the local server for its version. No credentials are sent.
func probeServer(cfg *config.Server) (*wire.Version, bool) {
	base := serverURL(cfg)
	if base == "" {
		return nil, false
	}
	client := &http.Client{
		Timeout: 2 * time.Second,
		Transport: &http.Transport{
			// The server's own certificate is usually self-signed. This request only
			// reads the public version of a server on this machine.
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, //nolint:gosec // G402: see above
		},
	}
	resp, err := client.Get(base + "/api/v1/version")
	if err != nil {
		return nil, false
	}
	defer resp.Body.Close()
	var v wire.Version
	if resp.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(resp.Body, 1<<16)).Decode(&v) != nil || v.Server == "" {
		return nil, false
	}
	return &v, true
}

func waitServer(cfg *config.Server, want bool, limit time.Duration) bool {
	deadline := time.Now().Add(limit)
	for {
		if _, up := probeServer(cfg); up == want {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(250 * time.Millisecond)
	}
}

func isTerminalWriter(w io.Writer) bool {
	f, ok := w.(*os.File)
	return ok && term.IsTerminal(int(f.Fd()))
}

func isTerminalReader(r io.Reader) bool {
	f, ok := r.(*os.File)
	return ok && term.IsTerminal(int(f.Fd()))
}

// printServerStatus prints the state of the server on this machine. With offer it asks,
// on a terminal, whether to install a server that is neither installed nor running.
func printServerStatus(cmd *cobra.Command, offer bool) error {
	out := cmd.OutOrStdout()
	cfg, err := managedConfig(cmd)
	if err != nil {
		return err
	}
	st := service.Query()
	v, up := probeServer(cfg)

	if up {
		fmt.Fprintf(out, "Server:      running, envpin %s (api %s)\n", sanitize(v.Server), sanitize(v.API))
	} else {
		fmt.Fprintln(out, "Server:      not running")
	}
	if st.Installed {
		fmt.Fprintf(out, "Auto-start:  yes, %s\n", st.Kind)
	} else {
		fmt.Fprintln(out, "Auto-start:  not installed")
	}
	fmt.Fprintf(out, "Address:     %s  (the web UI is at the same address)\n", serverURL(cfg))
	cfgNote := ""
	if _, err := os.Stat(cfg.Path); os.IsNotExist(err) {
		cfgNote = "  (not created yet)"
	}
	fmt.Fprintf(out, "Config:      %s%s\n", cfg.Path, cfgNote)
	fmt.Fprintf(out, "Data:        %s\n", cfg.Storage.DataDir)
	if cfg.Unlock.Mode == config.UnlockKeyfile {
		fmt.Fprintf(out, "Master key:  key file %s\n", cfg.Unlock.KeyFile)
	} else {
		fmt.Fprintf(out, "Master key:  %s\n", cfg.Unlock.Mode)
	}
	fmt.Fprintf(out, "This ep:     envpin %s\n", version.Version)
	fmt.Fprintln(out)

	switch {
	case up && st.Installed:
		fmt.Fprintln(out, "Everything is set up. Lost the admin credentials? Run: ep server reset-admin")
	case up:
		fmt.Fprintln(out, "It is running in a terminal and stops when that terminal closes.")
		fmt.Fprintln(out, "To make it start automatically: stop it there (Ctrl+C), then run: ep server install")
	case st.Installed:
		fmt.Fprintln(out, "It is installed but not running. Start it with: ep server start")
	default:
		if offer && isTerminalReader(cmd.InOrStdin()) && isTerminalWriter(out) {
			ok, err := confirmPrompt(cmd, "The server is not installed. Install and start it now?")
			if err != nil {
				return err
			}
			if ok {
				fmt.Fprintln(out)
				return installServer(cmd, false, false)
			}
			return nil
		}
		fmt.Fprintln(out, "The server is not installed. To install and start it, run: ep server install")
	}
	return nil
}

func newServerStatusCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "status",
		Short: "Show whether the server is installed and running",
		Long: `Show whether the server is running and set up to start automatically, its version and
address, and where its configuration, data and master key are. Nothing secret is shown.

If the server is not installed and you are at a terminal, it offers to install it.`,
		Example: `  ep server status`,
		Args:    cobra.NoArgs,
		RunE:    func(cmd *cobra.Command, args []string) error { return printServerStatus(cmd, true) },
	}
	cmd.Flags().String("config", "", "path to envpin-server.yaml (default: the installed server's)")
	return cmd
}

// installServer registers the auto-start, starts the server and shows how to connect.
func installServer(cmd *cobra.Command, system, dryRun bool) error {
	out, errw := cmd.OutOrStdout(), cmd.ErrOrStderr()
	// Fail before anything is loaded, created or printed.
	if err := service.PreflightAuto(system, dryRun); err != nil {
		return err
	}
	if note := service.AdoptInvokingUser(system); note != "" {
		fmt.Fprintln(errw, note)
	}
	cfg, err := loadInstallConfig(cmd, dryRun)
	if err != nil {
		return err
	}
	if dryRun {
		return service.InstallAuto(service.Options{Cfg: cfg, System: system, DryRun: true, Out: out, Err: errw})
	}
	if _, up := probeServer(cfg); up && !service.Query().Installed {
		return fmt.Errorf("a server is already running at %s, probably in another terminal (ep server run). Stop it there with Ctrl+C, then run this command again", serverURL(cfg))
	}
	var report bytes.Buffer // the detailed plan; shown only if something goes wrong
	if err := service.InstallAuto(service.Options{Cfg: cfg, System: system, Out: &report, Err: errw}); err != nil {
		return err
	}
	if err := service.RecordInstalledArgs(service.Options{Cfg: cfg, System: system}); err != nil {
		fmt.Fprintf(errw, "warning: could not record the installed server's settings: %v\n", err)
	}
	if err := service.Start(cfg); err != nil {
		_, _ = io.Copy(errw, &report)
		return fmt.Errorf("the auto-start is set up, but the server could not be started: %w", err)
	}
	if !waitServer(cfg, true, serverStartWait) {
		_, _ = io.Copy(errw, &report)
		return fmt.Errorf("the auto-start is set up, but the server did not answer at %s within %s. Run 'ep server run' in a terminal to see why", serverURL(cfg), serverStartWait)
	}
	st := service.Query()
	fmt.Fprintln(out, "envpin is installed and running.")
	fmt.Fprintln(out)
	fmt.Fprintf(out, "  Address:     %s  (the web UI is at the same address)\n", serverURL(cfg))
	fmt.Fprintf(out, "  Auto-start:  %s\n", st.Kind)
	fmt.Fprintf(out, "  Data:        %s\n", cfg.Storage.DataDir)
	fmt.Fprintln(out)
	printAdminCredentials(out, cfg.Storage.DataDir)
	fmt.Fprintln(out, "Connect this machine:")
	fmt.Fprintln(out, "  ep configure        # press Enter for host and port, then paste the admin token")
	fmt.Fprintln(out, "  ep ping             # prints \"status: ok\" when everything works")
	fmt.Fprintln(out)
	fmt.Fprintln(out, "Later:")
	fmt.Fprintln(out, "  ep server status        check it")
	fmt.Fprintln(out, "  ep server reset-admin   lost the token or password? issue new ones")
	fmt.Fprintln(out, "  ep server stop | start | uninstall")
	return nil
}

// readAdminCredentials parses the owner-only first-run / reset credentials file.
func readAdminCredentials(dataDir string) (token, password, file string, ok bool) {
	file = filepath.Join(dataDir, auth.AdminCredentialsFile)
	f, err := os.Open(file) //nolint:gosec // G304: fixed file name inside the configured data directory
	if err != nil {
		return "", "", file, false
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		k, v, found := strings.Cut(strings.TrimSpace(sc.Text()), "=")
		if !found {
			continue
		}
		switch k {
		case "admin_token":
			token = v
		case "web_password":
			password = v
		}
	}
	return token, password, file, token != ""
}

// printAdminCredentials shows the admin token and web password on a terminal. When the
// output is redirected (a log, a pipe) it names the file instead, so the values never
// land in a place that keeps them.
func printAdminCredentials(out io.Writer, dataDir string) {
	token, password, file, ok := readAdminCredentials(dataDir)
	switch {
	case !ok:
		fmt.Fprintln(out, "Admin credentials: created earlier; the file that held them is gone.")
		fmt.Fprintln(out, "  Lost them? Run: ep server reset-admin")
	case !isTerminalWriter(out):
		fmt.Fprintf(out, "Admin credentials: saved in %s (only you can read it).\n", file)
	default:
		fmt.Fprintln(out, "Your admin credentials. Save them in a password manager:")
		fmt.Fprintf(out, "  Admin token:   %s\n", token)
		fmt.Fprintf(out, "  Web UI login:  admin / %s\n", password)
		fmt.Fprintf(out, "  They are also in %s\n", file)
		fmt.Fprintln(out, "  Delete that file once you have saved them.")
	}
	fmt.Fprintln(out)
}

func newServerStartCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "start",
		Short:   "Start the installed server",
		Long:    `Start the server that 'ep server install' set up, and wait until it answers.`,
		Example: `  ep server start`,
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := managedConfig(cmd)
			if err != nil {
				return err
			}
			if _, up := probeServer(cfg); up {
				fmt.Fprintf(cmd.OutOrStdout(), "The server is already running at %s.\n", serverURL(cfg))
				return nil
			}
			if err := service.Start(cfg); err != nil {
				return err
			}
			if !waitServer(cfg, true, serverStartWait) {
				return fmt.Errorf("the server did not answer at %s within %s. Run 'ep server run' in a terminal to see why", serverURL(cfg), serverStartWait)
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Started. The server is running at %s.\n", serverURL(cfg))
			return nil
		},
	}
	return cmd
}

func newServerStopCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "stop",
		Short: "Stop the installed server",
		Long: `Stop the server that 'ep server install' set up. It starts again at the next sign-in
or boot; use 'ep server uninstall' to remove the auto-start.`,
		Example: `  ep server stop`,
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := managedConfig(cmd)
			if err != nil {
				return err
			}
			if err := service.Stop(cfg); err != nil {
				return err
			}
			if !waitServer(cfg, false, 10*time.Second) {
				return fmt.Errorf("a server still answers at %s; if it runs in a terminal, stop it there with Ctrl+C", serverURL(cfg))
			}
			fmt.Fprintln(cmd.OutOrStdout(), "Stopped.")
			return nil
		},
	}
	return cmd
}

func newServerUninstallCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "uninstall",
		Short: "Stop the server and remove the auto-start (data is kept)",
		Long: `Stop the installed server and remove its auto-start registration. The configuration,
the data and the master key are not touched; 'ep server install' brings the server back
with everything in place.`,
		Example: `  ep server uninstall`,
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := managedConfig(cmd)
			if err != nil {
				return err
			}
			if err := service.Uninstall(cfg); err != nil {
				return err
			}
			service.ForgetInstalledArgs()
			out := cmd.OutOrStdout()
			fmt.Fprintln(out, "Removed. The server no longer starts automatically.")
			fmt.Fprintf(out, "Your data is still in %s.\n", cfg.Storage.DataDir)
			fmt.Fprintln(out, "To remove envpin from this machine completely, see: ep uninstall --help")
			return nil
		},
	}
	return cmd
}

func newServerResetAdminCmd() *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use:   "reset-admin [--yes]",
		Short: "Issue a new admin token and web password",
		Long: `For when the admin token or the web UI password is lost. It gives the "admin" user a
new token and a new web password and revokes that user's old tokens. Other users, their
tokens and all stored data stay as they are.

Run it on the machine that holds the data: it needs the data files and the master key.
An installed server is stopped for a moment and started again. A lost master key cannot
be reset: without it the data cannot be decrypted, and only a backup helps.`,
		Example: `  ep server reset-admin`,
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			out := cmd.OutOrStdout()
			cfg, err := managedConfig(cmd)
			if err != nil {
				return err
			}
			db := unlock.DBPath(cfg)
			if _, err := os.Stat(db); err != nil {
				return fmt.Errorf("there is no data at %s yet; run: ep server install", db)
			}
			if !yes {
				ok, err := confirmPrompt(cmd, "Issue new admin credentials and revoke the admin user's current tokens?")
				if err != nil {
					return err
				}
				if !ok {
					return errors.New("nothing changed")
				}
			}
			restart := false
			if _, up := probeServer(cfg); up {
				if !service.Query().Installed {
					return fmt.Errorf("the server is running in a terminal at %s. Stop it there with Ctrl+C, then run this command again", serverURL(cfg))
				}
				if err := service.Stop(cfg); err != nil {
					return fmt.Errorf("stop the server: %w", err)
				}
				if !waitServer(cfg, false, 10*time.Second) {
					return errors.New("the server did not stop")
				}
				restart = true
			}
			resetErr := resetAdmin(cfg, cmd.ErrOrStderr())
			if restart {
				if err := service.Start(cfg); err != nil {
					fmt.Fprintf(cmd.ErrOrStderr(), "warning: could not start the server again: %v (run: ep server start)\n", err)
				} else {
					waitServer(cfg, true, serverStartWait)
				}
			}
			if resetErr != nil {
				return resetErr
			}
			fmt.Fprintln(out, "New admin credentials issued. The old admin tokens no longer work.")
			fmt.Fprintln(out)
			printAdminCredentials(out, cfg.Storage.DataDir)
			fmt.Fprintln(out, "Log in again with the new token: ep login")
			return nil
		},
	}
	cmd.Flags().BoolVar(&yes, "yes", false, "do not ask for confirmation")
	cmd.Flags().String("config", "", "path to envpin-server.yaml (default: the installed server's)")
	return cmd
}

func resetAdmin(cfg *config.Server, warn io.Writer) error {
	st, err := store.Open(unlock.DBPath(cfg))
	if err != nil {
		return err
	}
	defer st.Close()
	// Unlocking proves the caller holds the master key, as starting the server would.
	if err := unlock.Unlock(st, cfg, unlock.Options{Prompt: terminalPrompt, Warn: warn}); err != nil {
		return err
	}
	_, err = auth.ResetAdmin(st, cfg.Storage.DataDir)
	return err
}

// newServerBackgroundCmd is what the Windows per-user auto-start entry runs at sign-in:
// it starts the server detached from any console and returns.
func newServerBackgroundCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:    service.BackgroundCommand,
		Short:  "Start the server in the background (used by the Windows auto-start)",
		Hidden: true,
		Args:   cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := loadServerConfig(cmd.Flags(), cmd.ErrOrStderr())
			if err != nil {
				return err
			}
			exe, err := os.Executable()
			if err != nil {
				return err
			}
			var flags []string
			for i, a := range os.Args {
				if a == service.BackgroundCommand {
					flags = os.Args[i+1:]
					break
				}
			}
			return service.StartBackground(exe, flags, cfg.Storage.DataDir)
		},
	}
	config.BindServerFlags(cmd.Flags())
	return cmd
}
