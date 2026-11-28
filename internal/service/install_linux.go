//go:build linux

package service

import (
	"errors"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"syscall"

	"github.com/kernelv5/envpin/internal/config"
	"github.com/kernelv5/envpin/internal/secfile"
)

const systemUnitPath = "/etc/systemd/system/envpin.service"

// userUnitPath is $XDG_CONFIG_HOME/systemd/user/envpin.service, i.e.
// ~/.config/systemd/user/envpin.service by default.
func userUnitPath() (string, error) {
	if x := os.Getenv("XDG_CONFIG_HOME"); filepath.IsAbs(x) {
		return filepath.Join(x, "systemd", "user", Name+".service"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("cannot determine the home directory: %w", err)
	}
	return filepath.Join(home, ".config", "systemd", "user", Name+".service"), nil
}

// AdoptInvokingUser is called before the configuration is loaded. For `--system`
// run through sudo, the unit runs as the invoking user, so the default config and
// data locations must be that user's, not root's: HOME is pointed at their home.
// It returns a note for the user ("" if nothing changed).
func AdoptInvokingUser(system bool) string {
	if !system || os.Geteuid() != 0 {
		return ""
	}
	name := os.Getenv("SUDO_USER")
	if name == "" || name == "root" {
		return ""
	}
	u, err := user.Lookup(name)
	if err != nil || u.HomeDir == "" {
		return ""
	}
	if cur := os.Getenv("HOME"); cur == u.HomeDir {
		return ""
	}
	_ = os.Setenv("HOME", u.HomeDir)
	return fmt.Sprintf("Using the home directory of %s (%s) for the default config and data locations.", name, u.HomeDir)
}

// serviceUser is the account a system unit runs as: SUDO_USER, else the current user.
func serviceUser() (*user.User, error) {
	if n := os.Getenv("SUDO_USER"); n != "" {
		return user.Lookup(n)
	}
	return user.Current()
}

func passwordHint(p *Plan) string {
	return "Create a file only you can read (chmod 600) containing the line ENVPIN_MASTER_PASSWORD=<password>, then add EnvironmentFile=<that file> to the unit (see the commented line in it, or `systemctl edit envpin`)."
}

// Preflight checks, before the config is loaded or anything is created, that the
// install can proceed: a real --system install needs root. A dry run needs nothing.
func Preflight(system, dryRun bool) error {
	if system && !dryRun && os.Geteuid() != 0 {
		return errSystemNeedsRoot
	}
	return nil
}

var errSystemNeedsRoot = errors.New("--system writes to /etc/systemd/system and needs root: re-run with sudo (e.g. sudo ep server install --system), or omit --system for a user unit")

func install(o Options, p *Plan) error {
	if o.System {
		return installSystem(o, p)
	}
	return installUser(o, p)
}

func installUser(o Options, p *Plan) error {
	path, err := userUnitPath()
	if err != nil {
		return err
	}
	unit := RenderSystemdUnit(p, false, "")
	fmt.Fprintf(o.Out, "systemd user unit: %s\n", path)
	if o.DryRun {
		fmt.Fprintf(o.Out, "\nWould write:\n\n%s\n", unit)
		printLinuxNext(o, false)
		return nil
	}
	if err := writeUnit(path, unit); err != nil {
		return err
	}
	fmt.Fprintf(o.Out, "Wrote %s\n\n", path)
	printLinuxNext(o, false)
	return nil
}

func installSystem(o Options, p *Plan) error {
	u, err := serviceUser()
	if err != nil {
		return fmt.Errorf("cannot determine the user the service should run as: %w", err)
	}
	fmt.Fprintf(o.Out, "systemd system unit: %s (runs as user %s)\n", systemUnitPath, u.Username)
	unit := RenderSystemdUnit(p, true, u.Username)
	if o.DryRun {
		if os.Geteuid() != 0 {
			fmt.Fprintln(o.Out, "(a real --system install needs root: run it with sudo)")
		}
		fmt.Fprintf(o.Out, "\nWould create the data directory %s and give %s ownership of it and of the config file if root owns them.\nWould write:\n\n%s\n", p.DataDir, u.Username, unit)
		printLinuxNext(o, true)
		return nil
	}
	if os.Geteuid() != 0 {
		return errSystemNeedsRoot
	}
	uid, _ := strconv.Atoi(u.Uid)
	gid, _ := strconv.Atoi(u.Gid)
	// ReadWritePaths= needs the directories to exist; the service runs as u, so
	// anything this (root) process created must belong to u.
	if err := secfile.MkdirAll(p.DataDir); err != nil {
		return fmt.Errorf("create data directory %s: %w", p.DataDir, err)
	}
	if uid != 0 {
		for _, path := range []string{p.DataDir, p.ConfigPath, filepath.Dir(p.ConfigPath)} {
			if err := chownRootOwned(path, uid, gid, path == p.DataDir); err != nil {
				return err
			}
		}
		if p.UnlockMode == config.UnlockKeyfile {
			if err := chownRootOwned(p.KeyFile, uid, gid, false); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
		}
	}
	if err := writeUnit(systemUnitPath, unit); err != nil {
		return err
	}
	fmt.Fprintf(o.Out, "Wrote %s\n\n", systemUnitPath)
	printLinuxNext(o, true)
	return nil
}

// chownRootOwned gives path (recursively if asked) to uid:gid, but only entries
// currently owned by root: it never takes something away from another user.
func chownRootOwned(path string, uid, gid int, recursive bool) error {
	fix := func(p string) error {
		fi, err := os.Lstat(p)
		if err != nil {
			return err
		}
		if st, ok := statUID(fi); ok && st == 0 {
			return os.Lchown(p, uid, gid)
		}
		return nil
	}
	if !recursive {
		return fix(path)
	}
	return filepath.WalkDir(path, func(p string, _ os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		return fix(p)
	})
}

func writeUnit(path, content string) error {
	//nolint:gosec // G301: systemd unit directories (/etc/systemd/system, ~/.config/systemd/user) are conventionally 0755 and hold no secrets
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("create %s: %w", filepath.Dir(path), err)
	}
	//nolint:gosec // G306: unit files must be world-readable for systemd (0644) and contain no secrets (the master password is only a commented EnvironmentFile hint)
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	return nil
}

func printLinuxNext(o Options, system bool) {
	sc := "systemctl --user"
	jc := "journalctl --user -u envpin"
	if system {
		sc, jc = "sudo systemctl", "sudo journalctl -u envpin"
	}
	verb := "'ep server install' runs the start command for you. The manual equivalents"
	if o.DryRun {
		verb = "A real install then starts the server. The manual equivalents"
	}
	fmt.Fprintf(o.Out, "%s:\n", verb)
	fmt.Fprintf(o.Out, "  Start and enable at boot:  %s daemon-reload && %s enable --now envpin\n", sc, sc)
	fmt.Fprintf(o.Out, "  Check status:              %s status envpin\n", sc)
	fmt.Fprintf(o.Out, "  View logs:                 %s -f\n", jc)
	rm := shq(path0(system))
	if system {
		fmt.Fprintf(o.Out, "  Remove:                    sudo systemctl disable --now envpin && sudo rm %s && sudo systemctl daemon-reload\n", rm)
	} else {
		fmt.Fprintf(o.Out, "  Remove:                    systemctl --user disable --now envpin && rm %s && systemctl --user daemon-reload\n", rm)
		fmt.Fprintln(o.Out, "  Keep it running after you log out (and start it at boot):  loginctl enable-linger $USER")
	}
	fmt.Fprintf(o.Out, "  First run: the admin token and web password are not logged; they are in <data dir>/admin-token.txt (owner-only; `ep server install` prints them when run in a terminal).\n")
}

func path0(system bool) string {
	if system {
		return systemUnitPath
	}
	p, _ := userUnitPath()
	return p
}

func statUID(fi os.FileInfo) (int, bool) {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, false
	}
	return int(st.Uid), true
}
