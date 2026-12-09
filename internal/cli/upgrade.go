package cli

import (
	"archive/tar"
	"archive/zip"
	"bufio"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/kernelv5/envpin/internal/config"
	"github.com/kernelv5/envpin/internal/service"
	"github.com/kernelv5/envpin/internal/version"
	"github.com/spf13/cobra"
)

func init() { register(newUpgradeCmd) }

const (
	upgradeRepo         = "kernelv5/envpin"
	upgradeAPIURL       = "https://api.github.com/repos/" + upgradeRepo + "/releases/latest"
	upgradeDownloadBase = "https://github.com/" + upgradeRepo + "/releases/download"
	upgradeOIDCIssuer   = "https://token.actions.githubusercontent.com"
	upgradeMaxBinary    = 256 << 20 // largest ep binary accepted from an archive
)

// upgradeEnv is what `ep upgrade` reads from and does to the machine and the network.
// The command uses the real ones; tests replace every field.
type upgradeEnv struct {
	apiURL       string // returns the latest release as JSON ({"tag_name": "v1.2.3"})
	downloadBase string // files are fetched from <downloadBase>/<tag>/<file>
	allowHTTP    bool   // only for test servers; real downloads are HTTPS only
	client       *http.Client

	current      string // version of this program
	exe          string // path of this program; empty when unknown
	goos, goarch string

	serverConfig  func() (*config.Server, error)
	serverState   func() service.State
	serverVersion func(*config.Server) (string, bool) // version of the server answering here
	stopServer    func(*config.Server) error          // stop and wait until it no longer answers
	startServer   func(*config.Server) error          // start and wait until it answers
	leaveServer   bool                                // ENVPIN_NO_SERVER_RESTART=1

	verifyBinary func(path, want string) error // the new program runs and has the wanted version
	// cosign verifies the checksums file. ok=false means cosign is not available.
	cosign func(checksums, sig, pem string) (ok bool, err error)

	interactive bool // a person can answer a question

	backupRoot   string // where the upgrade backup is kept
	clientConfig string // the client settings file
}

func realUpgradeEnv(cmd *cobra.Command) upgradeEnv {
	exe, err := os.Executable()
	if err == nil {
		if p, e := filepath.EvalSymlinks(exe); e == nil {
			exe = p
		}
	} else {
		exe = ""
	}
	env := upgradeEnv{
		apiURL:       upgradeAPIURL,
		downloadBase: upgradeDownloadBase,
		current:      version.Version,
		exe:          exe,
		goos:         runtime.GOOS,
		goarch:       runtime.GOARCH,
		serverConfig: func() (*config.Server, error) { return managedConfig(cmd) },
		serverState:  service.Query,
		serverVersion: func(c *config.Server) (string, bool) {
			v, up := probeServer(c)
			if !up {
				return "", false
			}
			return v.Server, true
		},
		stopServer: func(c *config.Server) error {
			if err := service.Stop(c); err != nil {
				return err
			}
			if !waitServer(c, false, 15*time.Second) {
				return fmt.Errorf("a server still answers at %s", serverURL(c))
			}
			return nil
		},
		startServer: func(c *config.Server) error {
			if err := service.Start(c); err != nil {
				return err
			}
			if !waitServer(c, true, serverStartWait) {
				return fmt.Errorf("the server did not answer at %s within %s", serverURL(c), serverStartWait)
			}
			return nil
		},
		leaveServer:  os.Getenv("ENVPIN_NO_SERVER_RESTART") == "1",
		verifyBinary: verifyNewBinary,
		cosign:       runCosign,
		interactive:  isTerminalReader(cmd.InOrStdin()),
		backupRoot:   filepath.Join(config.BaseDir(), "upgrade-backup"),
		clientConfig: config.ClientPath(),
	}
	// Test-only overrides, the same ones the installers read.
	if v := os.Getenv("ENVPIN_API_URL"); v != "" {
		env.apiURL, env.allowHTTP = v, true
	}
	if v := os.Getenv("ENVPIN_DOWNLOAD_BASE"); v != "" {
		env.downloadBase, env.allowHTTP = strings.TrimRight(v, "/"), true
	}
	env.client = upgradeHTTPClient(env.allowHTTP)
	return env
}

// upgradeHTTPClient refuses to follow a redirect from HTTPS to anything else.
func upgradeHTTPClient(allowHTTP bool) *http.Client {
	return &http.Client{
		Timeout: 10 * time.Minute,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 10 {
				return errors.New("too many redirects")
			}
			if req.URL.Scheme != "https" && !allowHTTP {
				return fmt.Errorf("refusing a redirect to a non-HTTPS address: %s", req.URL.Redacted())
			}
			return nil
		},
	}
}

func newUpgradeCmd() *cobra.Command {
	var check, yes, rollback, clean bool
	var want string
	cmd := &cobra.Command{
		Use:   "upgrade",
		Short: "Upgrade envpin to the newest version (with backup and rollback)",
		Long: `Upgrade this ep program to the newest release, or to the version given with --version.
Everything is automatic:

  1. It downloads the release for this computer, checks its SHA-256 checksum (and the
     cosign signature when cosign is installed) and checks that the new program runs.
  2. If the server runs on this computer, it stops the server.
  3. It makes a backup: the current program and, when the server is on this computer, its
     secrets database, master key and config file; your client settings too.
  4. It replaces the program and starts the server again with the new version. If the
     server does not start, it goes back to the backup by itself.

A server on another computer is not changed: run 'ep upgrade' on that computer too.

Afterwards:
  ep upgrade --rollback   go back to the version before the upgrade, with its data
  ep upgrade --clean      delete the backup once everything works`,
		Example: `  ep upgrade                  # upgrade to the newest version
  ep upgrade --check          # only say whether a newer version exists
  ep upgrade --rollback       # go back to the version before the last upgrade
  ep upgrade --clean          # delete the backup of the last upgrade
  ep upgrade --version 1.2.0  # install a specific version
  ep upgrade --yes            # do not ask (for scripts)`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			n := 0
			for _, b := range []bool{check, rollback, clean} {
				if b {
					n++
				}
			}
			if n > 1 || (want != "" && (rollback || clean)) {
				return errors.New("use only one of --check, --rollback and --clean (and --version only to upgrade)")
			}
			env := realUpgradeEnv(cmd)
			switch {
			case rollback:
				return runRollback(cmd, env, yes)
			case clean:
				return runCleanBackup(cmd, env, yes)
			}
			return runUpgrade(cmd, env, check, yes, want)
		},
	}
	cmd.Flags().BoolVar(&check, "check", false, "only check whether a newer version exists; change nothing")
	cmd.Flags().BoolVar(&rollback, "rollback", false, "go back to the version (and data) from before the last upgrade")
	cmd.Flags().BoolVar(&clean, "clean", false, "delete the backup that the last upgrade made")
	cmd.Flags().StringVar(&want, "version", "", "install this version (for example 1.2.0) instead of the newest")
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "do not ask for confirmation")
	return cmd
}

// localServer describes the server on this computer, if there is one.
type localServer struct {
	cfg       *config.Server
	installed bool // set up with `ep server install`
	hasData   bool // a secrets database is on this computer
	running   bool // a server answers at the configured address
}

func (l localServer) local() bool { return l.installed || l.hasData }

func detectLocalServer(env upgradeEnv) localServer {
	var l localServer
	cfg, err := env.serverConfig()
	if err != nil || cfg == nil {
		return l
	}
	l.cfg = cfg
	if env.serverState != nil {
		l.installed = env.serverState().Installed
	}
	l.hasData = exists(filepath.Join(cfg.Storage.DataDir, "envpin.db"))
	if l.local() {
		_, l.running = env.serverVersion(cfg)
	}
	return l
}

func ask(cmd *cobra.Command, env upgradeEnv, yes bool, question string) error {
	if yes {
		return nil
	}
	if !env.interactive {
		return errors.New("no terminal to ask in; add --yes to go ahead without a question")
	}
	ok, err := confirmPrompt(cmd, question)
	if err != nil {
		return err
	}
	if !ok {
		return errors.New("cancelled; nothing was changed")
	}
	return nil
}

func runUpgrade(cmd *cobra.Command, env upgradeEnv, check, yes bool, want string) error {
	out := cmd.OutOrStdout()

	// 1. Which version.
	tag := ""
	if want != "" {
		tag = "v" + strings.TrimPrefix(strings.TrimSpace(want), "v")
	} else {
		fmt.Fprintln(out, "Checking for the newest envpin release...")
		t, err := latestTag(env)
		if err != nil {
			return fmt.Errorf("could not find the newest release: %w. Check your internet connection and try again", err)
		}
		tag = t
	}
	targetText := strings.TrimPrefix(tag, "v")
	target, err := version.Parse(tag)
	if err != nil || !validVersionText(targetText) {
		return fmt.Errorf("invalid version %q: use a version such as 1.2.0", sanitize(targetText))
	}
	current, curErr := version.Parse(env.current)
	switch {
	case curErr == nil && target == current:
		if want != "" {
			fmt.Fprintf(out, "envpin %s is already installed. Nothing to do.\n", env.current)
		} else {
			fmt.Fprintf(out, "You have the newest version of envpin (%s). Nothing to do.\n", env.current)
		}
		return nil
	case curErr == nil && want == "" && target.Less(current):
		fmt.Fprintf(out, "You have envpin %s, which is newer than the newest release (%s). Nothing to do.\n", env.current, targetText)
		return nil
	}
	older := curErr == nil && target.Less(current)
	if check {
		if older {
			fmt.Fprintf(out, "envpin %s is older than the version you have (%s).\n", targetText, env.current)
		} else {
			fmt.Fprintf(out, "A newer version of envpin is available: %s (you have %s).\n", targetText, env.current)
			fmt.Fprintln(out, "To upgrade, run: ep upgrade")
		}
		return nil
	}

	// 2. Can this program be replaced, and what happens to the server.
	if env.exe == "" {
		return errors.New("could not find where this ep program is; run the installer again instead (see the README)")
	}
	dir := filepath.Dir(env.exe)
	if err := checkWritable(dir); err != nil {
		hint := "Run the one-line installer again instead (see the README)"
		if env.goos != "windows" {
			hint += ", or run: sudo ep upgrade"
		}
		return fmt.Errorf("cannot replace %s: %v. %s", env.exe, err, hint)
	}
	srv := detectLocalServer(env)
	if srv.running && !srv.installed && !env.leaveServer {
		return fmt.Errorf("a server is running at %s that was not set up with 'ep server install' (for example in a terminal). Stop it first (Ctrl+C there), then run 'ep upgrade' again", serverURL(srv.cfg))
	}
	restart := srv.running && !env.leaveServer
	prev, _ := readBackup(env.backupRoot)

	if older {
		fmt.Fprintf(out, "\nInstall envpin %s in place of %s (an older version).\n", targetText, env.current)
	} else {
		fmt.Fprintf(out, "\nUpgrade envpin %s to %s.\n", env.current, targetText)
	}
	fmt.Fprintf(out, "  Program:  %s\n", env.exe)
	switch {
	case restart:
		fmt.Fprintln(out, "  Server:   on this computer and running: it is stopped, backed up, and started again")
	case srv.running:
		fmt.Fprintln(out, "  Server:   on this computer and running: left alone (ENVPIN_NO_SERVER_RESTART=1)")
	case srv.local():
		fmt.Fprintln(out, "  Server:   on this computer, not running: its data is backed up")
	default:
		fmt.Fprintln(out, "  Server:   not on this computer. A server on another computer is not changed;")
		fmt.Fprintln(out, "            upgrade it there with 'ep upgrade'.")
	}
	fmt.Fprintf(out, "  Backup:   %s\n", env.backupRoot)
	if prev != nil {
		fmt.Fprintf(out, "            (replaces the backup from before the upgrade to %s)\n", prev.To)
	}
	fmt.Fprintln(out)
	if err := ask(cmd, env, yes, "Upgrade now?"); err != nil {
		return err
	}

	// 3. Download, verify, unpack next to the program, and check that it runs.
	newPath, err := downloadRelease(cmd, env, tag, targetText, dir)
	if err != nil {
		return fmt.Errorf("%w. Nothing was changed", err)
	}
	defer os.Remove(newPath) // gone after the rename; cleans up on every failure

	// 4. Stop the server, then back up while nothing writes to the data.
	if restart {
		fmt.Fprintln(out, "Stopping the server...")
		if err := env.stopServer(srv.cfg); err != nil {
			return fmt.Errorf("could not stop the server: %v. Nothing was changed", err)
		}
	}
	m := &backupManifest{From: env.current, To: targetText, Created: time.Now().UTC(), Exe: env.exe,
		ServerLocal: srv.local() && !(srv.running && env.leaveServer), ServerWasUp: restart}
	if m.ServerLocal {
		cfg := srv.cfg
		if exists(cfg.Path) {
			m.ServerConfig = cfg.Path
		}
		if cfg.Unlock.Mode == config.UnlockKeyfile && exists(cfg.Unlock.KeyFile) {
			m.KeyFile = cfg.Unlock.KeyFile
		}
		if exists(cfg.Storage.DataDir) {
			m.DataDir = cfg.Storage.DataDir
		}
	}
	if env.clientConfig != "" && exists(env.clientConfig) {
		m.ClientConfig = env.clientConfig
	}
	fmt.Fprintln(out, "Making a backup...")
	if err := writeBackup(env.backupRoot, m); err != nil {
		if restart {
			_ = env.startServer(srv.cfg)
		}
		return fmt.Errorf("could not make the backup: %v. Nothing was changed", err)
	}

	// 5. Swap the program and start the server.
	if err := swapBinary(env.exe, newPath, env.goos); err != nil {
		if restart {
			_ = env.startServer(srv.cfg)
		}
		return fmt.Errorf("could not replace %s: %v. Nothing was changed", env.exe, err)
	}
	fmt.Fprintf(out, "Installed envpin %s at %s.\n", targetText, env.exe)

	if restart {
		fmt.Fprintln(out, "Starting the server again...")
		startErr := env.startServer(srv.cfg)
		v, up := env.serverVersion(srv.cfg)
		if startErr != nil || !up {
			why := startErr
			if why == nil {
				why = errors.New("it does not answer")
			}
			fmt.Fprintf(out, "\nThe server did not start with the new version (%v).\nGoing back to envpin %s automatically...\n", why, env.current)
			if rerr := restoreBackup(cmd, env, m); rerr != nil {
				return fmt.Errorf("the automatic rollback failed: %v. Run 'ep upgrade --rollback' to try again", rerr)
			}
			return fmt.Errorf("the upgrade to %s did not work, so envpin %s was put back and is running again", targetText, env.current)
		}
		if v != targetText {
			fmt.Fprintf(out, "\nThe server answers with version %s, not %s: it runs a different copy of ep.\n", sanitize(v), targetText)
			fmt.Fprintln(out, "To make it use this one, run: ep server install")
		} else {
			fmt.Fprintf(out, "The server is running envpin %s.\n", targetText)
		}
	} else if srv.installed && !srv.running {
		fmt.Fprintln(out, "The server is not running. Start it with: ep server start")
	}

	fmt.Fprintln(out)
	fmt.Fprintf(out, "Done. envpin is now %s.\n", targetText)
	fmt.Fprintln(out)
	fmt.Fprintf(out, "A backup of envpin %s is kept in %s.\n", env.current, env.backupRoot)
	fmt.Fprintln(out, "  Something wrong?       Go back with:       ep upgrade --rollback")
	fmt.Fprintln(out, "  Everything works?      Delete the backup:  ep upgrade --clean")
	fmt.Fprintln(out, "Open a new terminal and check the version with: ep --version")
	return nil
}

// restoreBackup puts the program and data from the backup back, stopping and starting the
// server on this computer as needed.
func restoreBackup(cmd *cobra.Command, env upgradeEnv, m *backupManifest) error {
	out := cmd.OutOrStdout()
	srv := detectLocalServer(env)
	if srv.running {
		if !srv.installed {
			return fmt.Errorf("a server is running at %s that was not set up with 'ep server install'; stop it first", serverURL(srv.cfg))
		}
		fmt.Fprintln(out, "Stopping the server...")
		if err := env.stopServer(srv.cfg); err != nil {
			return fmt.Errorf("could not stop the server: %v", err)
		}
	}
	saved := filepath.Join(env.backupRoot, "program", filepath.Base(m.Exe))
	tmp := filepath.Join(filepath.Dir(m.Exe), ".ep-rollback-"+fmt.Sprint(os.Getpid())+filepath.Ext(m.Exe))
	if err := copyFile(saved, tmp, 0o755); err != nil {
		return fmt.Errorf("could not copy the saved program: %v", err)
	}
	defer os.Remove(tmp)
	if err := swapBinary(m.Exe, tmp, env.goos); err != nil {
		return fmt.Errorf("could not put the saved program back: %v", err)
	}
	if err := restoreData(env.backupRoot, m); err != nil {
		return err
	}
	fmt.Fprintf(out, "Put back envpin %s and the data from before the upgrade.\n", m.From)
	if m.ServerWasUp && srv.cfg != nil {
		fmt.Fprintln(out, "Starting the server...")
		if err := env.startServer(srv.cfg); err != nil {
			return fmt.Errorf("envpin %s is back, but the server did not start: %v. Run 'ep server start'", m.From, err)
		}
		fmt.Fprintf(out, "The server is running envpin %s.\n", m.From)
	}
	return nil
}

func runRollback(cmd *cobra.Command, env upgradeEnv, yes bool) error {
	out := cmd.OutOrStdout()
	m, err := readBackup(env.backupRoot)
	if err != nil {
		return err
	}
	if m == nil {
		return fmt.Errorf("%w (it was deleted with 'ep upgrade --clean', or no upgrade was made with 'ep upgrade')", errNoBackup)
	}
	fmt.Fprintf(out, "Go back to envpin %s (from before the upgrade to %s on %s).\n", m.From, m.To, m.Created.Local().Format("2006-01-02 15:04"))
	fmt.Fprintf(out, "  Program:  %s\n", m.Exe)
	if m.DataDir != "" {
		fmt.Fprintf(out, "  Data:     %s is put back as it was before the upgrade.\n", m.DataDir)
		fmt.Fprintln(out, "            Secrets added or changed since the upgrade are lost.")
	}
	if m.ClientConfig != "" {
		fmt.Fprintf(out, "  Settings: %s\n", m.ClientConfig)
	}
	fmt.Fprintln(out)
	if err := ask(cmd, env, yes, "Go back now?"); err != nil {
		return err
	}
	if err := restoreBackup(cmd, env, m); err != nil {
		return err
	}
	fmt.Fprintln(out)
	fmt.Fprintf(out, "Done. envpin is back at %s.\n", m.From)
	fmt.Fprintln(out, "The backup is kept. Delete it when you no longer need it: ep upgrade --clean")
	return nil
}

func runCleanBackup(cmd *cobra.Command, env upgradeEnv, yes bool) error {
	out := cmd.OutOrStdout()
	m, err := readBackup(env.backupRoot)
	if err != nil && !exists(env.backupRoot) {
		return err
	}
	if m == nil && err == nil {
		fmt.Fprintln(out, "There is no upgrade backup on this computer. Nothing to do.")
		return nil
	}
	if m != nil {
		fmt.Fprintf(out, "Delete the backup of envpin %s in %s.\n", m.From, env.backupRoot)
	} else {
		fmt.Fprintf(out, "Delete the damaged backup in %s.\n", env.backupRoot)
	}
	fmt.Fprintln(out, "After this, 'ep upgrade --rollback' is no longer possible.")
	fmt.Fprintln(out)
	if err := ask(cmd, env, yes, "Delete the backup?"); err != nil {
		return err
	}
	if err := os.RemoveAll(env.backupRoot); err != nil {
		return fmt.Errorf("could not delete %s: %v", env.backupRoot, err)
	}
	fmt.Fprintln(out, "Deleted. Your upgrade is complete.")
	return nil
}

// validVersionText accepts the characters a release version may have (as the installers do).
func validVersionText(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if !(r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r == '.' || r == '-' || r == '+') {
			return false
		}
	}
	return true
}

func checkAllowed(env upgradeEnv, url string) error {
	if strings.HasPrefix(url, "https://") || (env.allowHTTP && strings.HasPrefix(url, "http://")) {
		return nil
	}
	return fmt.Errorf("refusing a non-HTTPS download: %s", url)
}

func fetchURL(env upgradeEnv, url string, limit int64) ([]byte, error) {
	if err := checkAllowed(env, url); err != nil {
		return nil, err
	}
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "envpin/"+env.current)
	resp, err := env.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("download failed: %s (%v)", url, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("download failed: %s (HTTP %d)", url, resp.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, fmt.Errorf("download failed: %s (%v)", url, err)
	}
	if int64(len(b)) > limit {
		return nil, fmt.Errorf("download failed: %s is larger than expected", url)
	}
	return b, nil
}

func latestTag(env upgradeEnv) (string, error) {
	b, err := fetchURL(env, env.apiURL, 1<<20)
	if err != nil {
		return "", err
	}
	var rel struct {
		TagName string `json:"tag_name"`
	}
	if err := json.Unmarshal(b, &rel); err != nil || rel.TagName == "" {
		return "", errors.New("the release information has no version")
	}
	return rel.TagName, nil
}

// downloadRelease fetches and verifies the release archive and writes the ep program from
// it into dir under a temporary name. It returns that path.
func downloadRelease(cmd *cobra.Command, env upgradeEnv, tag, ver, dir string) (string, error) {
	out := cmd.OutOrStdout()
	ext, exeName := ".tar.gz", "ep"
	if env.goos == "windows" {
		ext, exeName = ".zip", "ep.exe"
	}
	archive := fmt.Sprintf("envpin_%s_%s_%s%s", ver, env.goos, env.goarch, ext)
	sums := fmt.Sprintf("envpin_%s_checksums.txt", ver)
	base := strings.TrimRight(env.downloadBase, "/") + "/" + tag + "/"

	fmt.Fprintf(out, "Downloading envpin %s for %s/%s...\n", ver, env.goos, env.goarch)
	data, err := fetchURL(env, base+archive, 512<<20)
	if err != nil {
		return "", err
	}
	sumData, err := fetchURL(env, base+sums, 1<<20)
	if err != nil {
		return "", err
	}

	tmp, err := os.MkdirTemp("", "envpin-upgrade-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmp)
	sumFile := filepath.Join(tmp, sums)
	if err := os.WriteFile(sumFile, sumData, 0o600); err != nil {
		return "", err
	}
	if env.cosign != nil {
		sig, sigErr := fetchURL(env, base+sums+".sig", 1<<20)
		pem, pemErr := fetchURL(env, base+sums+".pem", 1<<20)
		if sigErr == nil && pemErr == nil {
			sigFile, pemFile := sumFile+".sig", sumFile+".pem"
			_ = os.WriteFile(sigFile, sig, 0o600)
			_ = os.WriteFile(pemFile, pem, 0o600)
			ok, err := env.cosign(sumFile, sigFile, pemFile)
			switch {
			case err != nil:
				return "", fmt.Errorf("the cosign signature check failed for %s: %v", sums, err)
			case ok:
				fmt.Fprintln(out, "Signature OK (cosign).")
			default:
				fmt.Fprintln(out, "Note: cosign not found, skipping the signature check. The SHA-256 check still runs.")
			}
		} else if ok, _ := env.cosign("", "", ""); ok {
			// cosign is installed but the release has no signature files: fail closed.
			return "", fmt.Errorf("the signature files for %s are missing", sums)
		} else {
			fmt.Fprintln(out, "Note: cosign not found, skipping the signature check. The SHA-256 check still runs.")
		}
	}

	expected, err := checksumFor(sumData, archive)
	if err != nil {
		return "", err
	}
	got := sha256.Sum256(data)
	if hex.EncodeToString(got[:]) != expected {
		return "", fmt.Errorf("SHA-256 mismatch for %s: the download may be corrupt or tampered with", archive)
	}
	fmt.Fprintln(out, "SHA-256 checksum OK.")

	bin, err := extractBinary(data, ext, exeName)
	if err != nil {
		return "", fmt.Errorf("could not unpack %s: %v", archive, err)
	}
	newPath := filepath.Join(dir, ".ep-upgrade-"+fmt.Sprint(os.Getpid())+filepath.Ext(exeName))
	if err := os.WriteFile(newPath, bin, 0o755); err != nil { //nolint:gosec // G306: an executable must be executable
		return "", fmt.Errorf("could not write the new program: %v", err)
	}
	if err := env.verifyBinary(newPath, ver); err != nil {
		_ = os.Remove(newPath)
		return "", fmt.Errorf("the new program does not run on this computer: %v", err)
	}
	return newPath, nil
}

// checksumFor finds the SHA-256 of name in a checksums file ("<hex>  <name>" lines).
func checksumFor(sums []byte, name string) (string, error) {
	sc := bufio.NewScanner(strings.NewReader(string(sums)))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) != 2 || strings.TrimPrefix(f[1], "*") != name {
			continue
		}
		h := strings.ToLower(f[0])
		if len(h) != 64 || strings.Trim(h, "0123456789abcdef") != "" {
			return "", fmt.Errorf("the checksum for %s is malformed", name)
		}
		return h, nil
	}
	return "", fmt.Errorf("the checksums file has no entry for %s", name)
}

// extractBinary returns the ep program at the top level of a release archive.
func extractBinary(data []byte, ext, exeName string) ([]byte, error) {
	if ext == ".zip" {
		zr, err := zip.NewReader(strings.NewReader(string(data)), int64(len(data)))
		if err != nil {
			return nil, err
		}
		for _, f := range zr.File {
			if f.Name != exeName || f.FileInfo().IsDir() {
				continue
			}
			if f.UncompressedSize64 > upgradeMaxBinary {
				return nil, errors.New("the program in the archive is too large")
			}
			rc, err := f.Open()
			if err != nil {
				return nil, err
			}
			defer rc.Close()
			return readLimited(rc)
		}
		return nil, fmt.Errorf("the archive does not contain %s", exeName)
	}
	gz, err := gzip.NewReader(strings.NewReader(string(data)))
	if err != nil {
		return nil, err
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return nil, fmt.Errorf("the archive does not contain %s", exeName)
		}
		if err != nil {
			return nil, err
		}
		if strings.TrimPrefix(h.Name, "./") != exeName || h.Typeflag != tar.TypeReg {
			continue
		}
		if h.Size > upgradeMaxBinary {
			return nil, errors.New("the program in the archive is too large")
		}
		return readLimited(tr)
	}
}

func readLimited(r io.Reader) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(r, upgradeMaxBinary+1))
	if err != nil {
		return nil, err
	}
	if len(b) > upgradeMaxBinary {
		return nil, errors.New("the program in the archive is too large")
	}
	return b, nil
}

func checkWritable(dir string) error {
	f, err := os.CreateTemp(dir, ".ep-write-test-")
	if err != nil {
		return errors.New("no permission to write to " + dir)
	}
	name := f.Name()
	_ = f.Close()
	return os.Remove(name)
}

// swapBinary puts newPath in place of exe. Windows does not allow replacing a running
// program, but it allows renaming it: the old file is moved aside to exe+".old" and removed
// the next time ep runs.
func swapBinary(exe, newPath, goos string) error {
	if goos != "windows" {
		return os.Rename(newPath, exe)
	}
	old := exe + ".old"
	_ = os.Remove(old)
	if err := os.Rename(exe, old); err != nil {
		return err
	}
	if err := os.Rename(newPath, exe); err != nil {
		_ = os.Rename(old, exe)
		return err
	}
	_ = os.Remove(old) // fails while this process runs; removed by the next ep
	return nil
}

// cleanupOldBinary removes the file a Windows upgrade moved aside (see swapBinary).
func cleanupOldBinary() {
	if runtime.GOOS != "windows" {
		return
	}
	exe, err := os.Executable()
	if err != nil {
		return
	}
	_ = os.Remove(exe + ".old")
}

// verifyNewBinary runs the new program. Releases from 1.2.0 on print "envpin <version>"
// for --version; older ones only need to start.
func verifyNewBinary(path, want string) error {
	out, err := exec.Command(path, "--version").CombinedOutput() //nolint:gosec // G204: our own just-verified download
	text := strings.TrimSpace(string(out))
	if err == nil && strings.HasPrefix(text, "envpin ") {
		if !strings.HasPrefix(text, "envpin "+want+" ") && text != "envpin "+want {
			return fmt.Errorf("it reports %q, expected version %s", sanitize(text), want)
		}
		return nil
	}
	if err := exec.Command(path, "--help").Run(); err != nil { //nolint:gosec // G204: see above
		return err
	}
	return nil
}

// runCosign verifies the checksums file the way the installers do. With empty arguments
// it only reports whether cosign is installed.
func runCosign(sums, sig, pem string) (bool, error) {
	bin, err := exec.LookPath("cosign")
	if err != nil {
		return false, nil
	}
	if sums == "" {
		return true, nil
	}
	c := exec.Command(bin, "verify-blob", //nolint:gosec // G204: fixed arguments, paths we created
		"--certificate", pem, "--signature", sig,
		"--certificate-identity-regexp", `^https://github.com/`+upgradeRepo+`/\.github/workflows/.+@refs/tags/v.+$`,
		"--certificate-oidc-issuer", upgradeOIDCIssuer, sums)
	if out, err := c.CombinedOutput(); err != nil {
		return true, fmt.Errorf("%v: %s", err, strings.TrimSpace(string(out)))
	}
	return true, nil
}
