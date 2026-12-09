package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/kernelv5/envpin/internal/auth"
	"github.com/kernelv5/envpin/internal/config"
	"github.com/kernelv5/envpin/internal/service"
	"github.com/spf13/cobra"
)

func init() { register(newUninstallCmd) }

// uninstallEnv is what `ep uninstall` reads from and does to the machine. The command
// uses the real machine; tests replace every field, so they never see an installed server.
type uninstallEnv struct {
	// serverConfig is the configuration of the server on this machine (defaults if none).
	serverConfig func() (*config.Server, error)
	// serverState reports the auto-start registration.
	serverState func() service.State
	// serverUp reports whether a server answers at the configured address.
	serverUp func(*config.Server) bool
	// removeServer stops the installed server and removes its auto-start.
	removeServer func(*config.Server) error
	// exe is the running binary; empty when it cannot be found.
	exe string
	// removeBinary deletes the binary (and its folder and PATH entry where that applies)
	// and returns lines describing what it did.
	removeBinary func(exe string, dedicatedDir bool) ([]string, error)
}

func realUninstallEnv(cmd *cobra.Command) uninstallEnv {
	exe, err := os.Executable()
	if err == nil {
		if p, e := filepath.EvalSymlinks(exe); e == nil {
			exe = p
		}
	} else {
		exe = ""
	}
	return uninstallEnv{
		serverConfig: func() (*config.Server, error) { return managedConfig(cmd) },
		serverState:  service.Query,
		serverUp:     func(c *config.Server) bool { _, up := probeServer(c); return up },
		removeServer: func(c *config.Server) error {
			if err := service.Uninstall(c); err != nil {
				return err
			}
			service.ForgetInstalledArgs()
			return nil
		},
		exe:          exe,
		removeBinary: removeBinary,
	}
}

func newUninstallCmd() *cobra.Command {
	var purge, yes, dryRun bool
	cmd := &cobra.Command{
		Use:   "uninstall [--purge] [--dry-run] [--yes]",
		Short: "Remove envpin from this machine (--purge also deletes the data)",
		Long: `Removes envpin from this machine:

  1. stops the server and removes its auto-start, if a server is installed here,
  2. removes the ep program (and, on Windows, its folder and PATH entry when the
     folder holds nothing else).

Your data is kept: the secrets, the master key, the server configuration and your saved
login stay where they are, so installing envpin again brings everything back.

--purge also deletes all of that: every secret, the master key, the configuration and the
saved login. This cannot be undone. Without a backup made with 'ep backup' the secrets are
gone. You are asked to type the word purge.

--dry-run lists what would be removed and changes nothing.

The command leaves two things alone: the shell hook line in your shell profile (remove it
yourself; the command tells you where it found one) and backup files you made.

For a machine-wide service ('ep server install --system'), run this with sudo (Linux) or
from an elevated PowerShell (Windows).`,
		Example: `  ep uninstall --dry-run
  ep uninstall
  ep uninstall --purge`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runUninstall(cmd, realUninstallEnv(cmd), purge, yes, dryRun)
		},
	}
	cmd.Flags().BoolVar(&purge, "purge", false, "also delete all data: secrets, master key, configuration and saved login")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "show what would be removed and change nothing")
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "do not ask for confirmation")
	return cmd
}

// uninstallPlan is the list of things one run removes.
type uninstallPlan struct {
	state        service.State
	cfg          *config.Server
	exe          string
	dedicatedDir bool     // the binary's folder holds nothing else: remove it and its PATH entry
	dirs         []string // removed with everything in them (purge)
	files        []string // removed one by one (purge)
	emptyDirs    []string // removed only if empty afterwards (purge)
	hooks        []string // shell profiles that hold the hook line (never changed)
}

// envpinDir reports whether p is a folder that belongs to envpin by its name, the only
// kind of folder that is ever deleted with its contents.
func envpinDir(p string) bool {
	switch filepath.Base(p) {
	case "envpin", ".envpin":
		return true
	}
	return false
}

func within(p, dir string) bool {
	rel, err := filepath.Rel(dir, p)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

func exists(p string) bool {
	_, err := os.Lstat(p)
	return err == nil
}

func buildUninstallPlan(env uninstallEnv, purge bool) (*uninstallPlan, error) {
	cfg, err := env.serverConfig()
	if err != nil {
		return nil, err
	}
	p := &uninstallPlan{state: env.serverState(), cfg: cfg}
	if base := filepath.Base(env.exe); env.exe != "" && (base == "ep" || base == "ep.exe") {
		p.exe = env.exe
		if entries, err := os.ReadDir(filepath.Dir(env.exe)); err == nil && runtime.GOOS == "windows" {
			p.dedicatedDir = len(entries) == 1
		}
	}
	p.hooks = hookProfiles()
	if !purge {
		return p, nil
	}

	addDir := func(d string) {
		if d == "" || !envpinDir(d) || !exists(d) {
			return
		}
		for _, have := range p.dirs {
			if have == d {
				return
			}
		}
		p.dirs = append(p.dirs, d)
	}
	covered := func(f string) bool {
		for _, d := range p.dirs {
			if within(f, d) {
				return true
			}
		}
		return false
	}
	addFile := func(f string) {
		if f != "" && exists(f) && !covered(f) {
			p.files = append(p.files, f)
		}
	}

	addDir(config.BaseDir())
	if runtime.GOOS == "darwin" {
		if home, err := os.UserHomeDir(); err == nil {
			addDir(filepath.Join(home, "Library", "Logs", "envpin"))
		}
	}
	// The client config: its folder goes only when it is the default <home>/.envpin. A path
	// set with ENVPIN_CLIENT_CONFIG may sit in a folder that holds other things (even one
	// that happens to be named envpin), so there only the file is removed.
	client := config.ClientPath()
	if home, err := os.UserHomeDir(); err == nil && client == filepath.Join(home, ".envpin", "config.yaml") {
		addDir(filepath.Dir(client))
	}
	addFile(client)

	// Files in places the user chose: only names envpin itself writes are removed, never
	// a whole folder, because that folder may hold other things.
	addFile(cfg.Path)
	addFile(cfg.Unlock.KeyFile)
	data := cfg.Storage.DataDir
	if data != "" && !covered(data) && exists(data) {
		if entries, err := os.ReadDir(data); err == nil {
			for _, e := range entries {
				n := e.Name()
				if strings.HasPrefix(n, "envpin.db") || n == auth.AdminCredentialsFile || n == "server.pid" || n == "server.log" {
					p.files = append(p.files, filepath.Join(data, n))
				}
			}
		}
		if tls := filepath.Join(data, "tls"); exists(tls) {
			if entries, err := os.ReadDir(tls); err == nil {
				for _, e := range entries {
					if !e.IsDir() {
						p.files = append(p.files, filepath.Join(tls, e.Name()))
					}
				}
			}
			p.emptyDirs = append(p.emptyDirs, tls)
		}
		p.emptyDirs = append(p.emptyDirs, data)
	}
	return p, nil
}

func (p *uninstallPlan) print(out io.Writer, purge bool) {
	fmt.Fprintln(out, "This removes:")
	if p.state.Installed {
		fmt.Fprintf(out, "  - the server's auto-start (%s); a running server is stopped\n", p.state.Kind)
	}
	if p.exe != "" {
		fmt.Fprintf(out, "  - the program %s\n", p.exe)
		if p.dedicatedDir {
			fmt.Fprintf(out, "  - its folder %s and that folder's entry in your user PATH\n", filepath.Dir(p.exe))
		}
	}
	if !p.state.Installed && p.exe == "" && !purge {
		fmt.Fprintln(out, "  (nothing: no server is installed and the program was not found)")
	}
	if purge {
		for _, d := range p.dirs {
			fmt.Fprintf(out, "  - the folder %s and everything in it\n", d)
		}
		for _, f := range p.files {
			fmt.Fprintf(out, "  - the file %s\n", f)
		}
		if len(p.dirs)+len(p.files) == 0 {
			fmt.Fprintln(out, "  (no data or configuration was found)")
		}
		fmt.Fprintln(out)
		fmt.Fprintln(out, "That is every secret, the master key, the configuration and your saved login.")
		fmt.Fprintln(out, "It cannot be undone. Only a backup made with `ep backup` can bring the secrets back.")
		return
	}
	fmt.Fprintln(out)
	fmt.Fprintln(out, "This is kept (use --purge to delete it too):")
	fmt.Fprintf(out, "  - secrets and data:   %s\n", p.cfg.Storage.DataDir)
	if p.cfg.Unlock.KeyFile != "" {
		fmt.Fprintf(out, "  - master key:         %s\n", p.cfg.Unlock.KeyFile)
	}
	fmt.Fprintf(out, "  - server config:      %s\n", p.cfg.Path)
	fmt.Fprintf(out, "  - your saved login:   %s\n", config.ClientPath())
}

func runUninstall(cmd *cobra.Command, env uninstallEnv, purge, yes, dryRun bool) error {
	out, errOut := cmd.OutOrStdout(), cmd.ErrOrStderr()
	p, err := buildUninstallPlan(env, purge)
	if err != nil {
		return err
	}
	p.print(out, purge)
	fmt.Fprintln(out)
	if dryRun {
		fmt.Fprintln(out, "Dry run: nothing was changed.")
		return nil
	}
	// A server this command cannot stop would keep running: on deleted files with
	// --purge, and holding the program file open on Windows.
	if !p.state.Installed && env.serverUp(p.cfg) {
		return fmt.Errorf("a server is running at %s that was not set up with `ep server install`: stop it first (Ctrl+C in its window), then run this again. Nothing was changed", serverURL(p.cfg))
	}
	if !yes {
		if purge {
			fmt.Fprint(errOut, "Type the word purge to delete everything listed above: ")
			line, err := readLine(cmd.InOrStdin())
			if err != nil && err != io.EOF {
				return err
			}
			if strings.TrimSpace(line) != "purge" {
				fmt.Fprintln(errOut)
				return errors.New("not confirmed: nothing was changed")
			}
		} else {
			ok, err := confirmPrompt(cmd, "Remove envpin from this machine?")
			if err != nil {
				return err
			}
			if !ok {
				return errors.New("not confirmed: nothing was changed")
			}
		}
	}

	// 1. The server first: if it cannot be removed (for example a machine-wide service
	// without the rights), stop before anything else is touched.
	if p.state.Installed {
		if err := env.removeServer(p.cfg); err != nil && !errors.Is(err, service.ErrNotInstalled) {
			return fmt.Errorf("could not remove the server's auto-start: %w. Nothing else was changed", err)
		}
		fmt.Fprintln(out, "Removed the server's auto-start.")
	}

	// 2. Data, only with --purge.
	var failed []string
	if purge {
		for _, d := range p.dirs {
			if !envpinDir(d) { // checked when the plan was built; checked again before deleting
				continue
			}
			if err := os.RemoveAll(d); err != nil {
				failed = append(failed, fmt.Sprintf("%s (%v)", d, err))
				continue
			}
			fmt.Fprintf(out, "Deleted %s\n", d)
		}
		for _, f := range p.files {
			if err := os.Remove(f); err != nil && !os.IsNotExist(err) {
				failed = append(failed, fmt.Sprintf("%s (%v)", f, err))
				continue
			}
			fmt.Fprintf(out, "Deleted %s\n", f)
		}
		for _, d := range p.emptyDirs {
			removeEmptyDir(d)
		}
	}

	// 3. The program itself, last.
	if p.exe != "" {
		notes, err := env.removeBinary(p.exe, p.dedicatedDir)
		for _, n := range notes {
			fmt.Fprintln(out, n)
		}
		if err != nil {
			failed = append(failed, fmt.Sprintf("%s (%v)", p.exe, err))
		}
	}

	if len(p.hooks) > 0 {
		fmt.Fprintln(out)
		fmt.Fprintln(out, "One thing is left for you: remove the line with `ep shell init` from")
		for _, h := range p.hooks {
			fmt.Fprintf(out, "  %s\n", h)
		}
		fmt.Fprintln(out, "Otherwise every new shell reports that ep is not found.")
	}
	if len(failed) > 0 {
		fmt.Fprintln(errOut)
		fmt.Fprintln(errOut, "Could not remove (delete these yourself):")
		for _, f := range failed {
			fmt.Fprintf(errOut, "  %s\n", f)
		}
		return errors.New("envpin was only partly removed")
	}
	fmt.Fprintln(out)
	if purge {
		fmt.Fprintln(out, "envpin and all its data were removed.")
	} else {
		fmt.Fprintln(out, "envpin was removed. Your data was kept.")
	}
	return nil
}

// hookProfiles lists the shell profiles of this user that contain the hook line.
func hookProfiles() []string {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil
	}
	candidates := []string{
		filepath.Join(home, ".bashrc"),
		filepath.Join(home, ".bash_profile"),
		filepath.Join(home, ".profile"),
		filepath.Join(home, ".zshrc"),
		filepath.Join(home, ".config", "powershell", "Microsoft.PowerShell_profile.ps1"),
	}
	if runtime.GOOS == "windows" {
		for _, docs := range []string{filepath.Join(home, "Documents"), filepath.Join(home, "OneDrive", "Documents")} {
			candidates = append(candidates,
				filepath.Join(docs, "PowerShell", "Microsoft.PowerShell_profile.ps1"),
				filepath.Join(docs, "WindowsPowerShell", "Microsoft.PowerShell_profile.ps1"))
		}
	}
	var found []string
	for _, c := range candidates {
		b, err := os.ReadFile(c)
		if err == nil && strings.Contains(string(b), "ep shell init") {
			found = append(found, c)
		}
	}
	return found
}

// removeEmptyDir removes d only when it is empty. On Windows a server that was just stopped
// can still hold its files open for a moment; deleted files then stay in the folder until it
// exits, and the folder looks non-empty. So it tries again for a few seconds, but only while
// the folder holds nothing it can list: a folder with other files in it is left alone at once.
func removeEmptyDir(d string) {
	for i := 0; i < 20; i++ {
		err := os.Remove(d)
		if err == nil || os.IsNotExist(err) {
			return
		}
		entries, rerr := os.ReadDir(d)
		if rerr != nil || len(entries) > 0 {
			return
		}
		time.Sleep(250 * time.Millisecond)
	}
}
