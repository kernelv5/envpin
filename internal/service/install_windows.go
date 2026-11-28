//go:build windows

package service

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/kernelv5/envpin/internal/config"
	"github.com/kernelv5/envpin/internal/crypto"
	"github.com/kernelv5/envpin/internal/secfile"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc/eventlog"
	"golang.org/x/sys/windows/svc/mgr"
)

func passwordHint(p *Plan) string {
	return "Set it in the service's environment from an elevated PowerShell, e.g.\n         Set-ItemProperty HKLM:\\SYSTEM\\CurrentControlSet\\Services\\ep -Name Environment -Type MultiString -Value 'ENVPIN_MASTER_PASSWORD=<password>'\n         (it is stored in clear text in the registry; key file mode avoids that)."
}

// errAccessDenied reports whether err is Windows ERROR_ACCESS_DENIED.
func errAccessDenied(err error) bool { return errors.Is(err, windows.ERROR_ACCESS_DENIED) }

const elevatedHint = "access denied: installing a Windows service needs an elevated prompt. Run this command from an elevated (Administrator) PowerShell"

// grantTargets lists what the SYSTEM account needs access to: the data directory
// (recursively), the key file (keyfile mode) and the config file.
func grantTargets(p *Plan) []string {
	t := []string{p.DataDir + `\ (and everything in it)`}
	if p.UnlockMode == config.UnlockKeyfile {
		t = append(t, p.KeyFile)
	}
	return append(t, p.ConfigPath)
}

// Preflight checks, before the config is loaded or anything is created, that the
// install can proceed: --system is Linux-only, and a real install needs an elevated
// prompt (tested by opening the service manager with permission to create services).
// A dry run needs nothing.
func Preflight(system, dryRun bool) error {
	if system {
		return errors.New("--system is only available on Linux; on Windows envpin installs a Windows service")
	}
	if dryRun {
		return nil
	}
	h, err := windows.OpenSCManager(nil, nil, windows.SC_MANAGER_CONNECT|windows.SC_MANAGER_CREATE_SERVICE)
	if err != nil {
		if errAccessDenied(err) {
			return errors.New(elevatedHint)
		}
		return fmt.Errorf("connect to the service manager: %w", err)
	}
	defer windows.CloseServiceHandle(h)
	name, _ := windows.UTF16PtrFromString(Name)
	if sh, err := windows.OpenService(h, name, windows.SERVICE_QUERY_STATUS); err == nil {
		windows.CloseServiceHandle(sh)
		return errServiceExists
	}
	return nil
}

var errServiceExists = fmt.Errorf("the service %q already exists; remove it first with: sc.exe stop %s; sc.exe delete %s", Name, Name, Name)

func install(o Options, p *Plan) error {
	if err := Preflight(o.System, o.DryRun); err != nil {
		return err
	}
	cmdline := WindowsCommandLine(p.Exe, p.Args())
	fmt.Fprintf(o.Out, "Windows service: %s (display name %q)\n", Name, DisplayName)
	fmt.Fprintf(o.Out, "Command line:    %s\n", cmdline)
	fmt.Fprintf(o.Out, "Start type:      automatic; account: LocalSystem; restarts on failure\n")
	fmt.Fprintf(o.Out, "The service runs as LocalSystem, so SYSTEM (Full Control) is added to the owner-only access lists of:\n")
	for _, t := range grantTargets(p) {
		fmt.Fprintf(o.Out, "  %s\n", t)
	}
	fmt.Fprintln(o.Out, "Everyone else is still locked out; your own access is unchanged.")
	if p.UnlockMode == config.UnlockKeyfile {
		if _, err := os.Stat(p.KeyFile); os.IsNotExist(err) {
			fmt.Fprintf(o.Out, "The master key file %s does not exist yet and will be created now so that it stays yours (back it up: without it the data cannot be decrypted).\n", p.KeyFile)
		}
	}
	if _, err := os.Stat(filepath.Join(p.DataDir, "envpin.db")); os.IsNotExist(err) {
		fmt.Fprintf(o.Out, "Tip: run `ep server install` (without --system) once first, then `ep server uninstall`: it prints the first-run admin credentials to you and creates the data files as you. A service started first writes them (<data dir>\admin-token.txt) as SYSTEM, where only an elevated prompt can take ownership and read them.\n")
	}
	fmt.Fprintln(o.Out)

	if o.DryRun {
		fmt.Fprintln(o.Out, "Would also register the event log source \"envpin\" for the service's log messages.")
		printWindowsNext(o)
		return nil
	}

	m, err := mgr.Connect()
	if err != nil {
		if errAccessDenied(err) {
			return errors.New(elevatedHint)
		}
		return fmt.Errorf("connect to the service manager: %w", err)
	}
	defer m.Disconnect()
	if s, err := m.OpenService(Name); err == nil {
		s.Close()
		return errServiceExists
	}

	if err := prepareFiles(o, p); err != nil {
		return err
	}

	s, err := m.CreateService(Name, p.Exe, mgr.Config{
		DisplayName: DisplayName,
		Description: Description,
		StartType:   mgr.StartAutomatic,
	}, p.Args()...)
	if err != nil {
		if errAccessDenied(err) {
			return errors.New(elevatedHint)
		}
		return fmt.Errorf("create the service: %w", err)
	}
	defer s.Close()
	actions := []mgr.RecoveryAction{
		{Type: mgr.ServiceRestart, Delay: 5 * time.Second},
		{Type: mgr.ServiceRestart, Delay: 15 * time.Second},
		{Type: mgr.ServiceRestart, Delay: 60 * time.Second},
	}
	if err := s.SetRecoveryActions(actions, 24*3600); err != nil {
		fmt.Fprintf(o.Err, "warning: could not set the restart-on-failure actions: %v\n", err)
	}
	if err := eventlog.InstallAsEventCreate(Name, eventlog.Error|eventlog.Warning|eventlog.Info); err != nil {
		fmt.Fprintf(o.Err, "warning: could not register the event log source (log messages may show without text): %v\n", err)
	}
	fmt.Fprintf(o.Out, "Created the Windows service %q.\n\n", Name)
	printWindowsNext(o)
	return nil
}

// prepareFiles creates the data directory and key file (so that they belong to the
// installing user) and adds the SYSTEM ACE.
func prepareFiles(o Options, p *Plan) error {
	if err := secfile.MkdirAll(p.DataDir); err != nil {
		return fmt.Errorf("create data directory %s: %w", p.DataDir, err)
	}
	if p.UnlockMode == config.UnlockKeyfile {
		if err := secfile.MkdirAll(filepath.Dir(p.KeyFile)); err != nil {
			return fmt.Errorf("create %s: %w", filepath.Dir(p.KeyFile), err)
		}
		if _, created, err := crypto.LoadOrCreateKeyFile(p.KeyFile); err != nil {
			return fmt.Errorf("master key file %s: %w", p.KeyFile, err)
		} else if created {
			fmt.Fprintf(o.Out, "Created master key file %s. Back it up: without it the data cannot be decrypted.\n", p.KeyFile)
		}
	}
	err := filepath.WalkDir(p.DataDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		return grantSystem(path, d.IsDir())
	})
	if err != nil {
		return fmt.Errorf("grant SYSTEM access to %s: %w", p.DataDir, err)
	}
	if p.UnlockMode == config.UnlockKeyfile {
		if err := grantSystem(p.KeyFile, false); err != nil {
			return fmt.Errorf("grant SYSTEM access to %s: %w", p.KeyFile, err)
		}
	}
	if err := grantSystem(p.ConfigPath, false); err != nil {
		return fmt.Errorf("grant SYSTEM access to %s: %w", p.ConfigPath, err)
	}
	return nil
}

// grantSystem adds a Full Control ACE for NT AUTHORITY\SYSTEM to path's DACL
// (inheritable for directories), keeping the DACL protected and every existing ACE.
func grantSystem(path string, isDir bool) error {
	sid, err := windows.CreateWellKnownSid(windows.WinLocalSystemSid)
	if err != nil {
		return err
	}
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return err
	}
	old, _, err := sd.DACL()
	if err != nil {
		return err
	}
	inherit := uint32(windows.NO_INHERITANCE)
	if isDir {
		inherit = windows.SUB_CONTAINERS_AND_OBJECTS_INHERIT
	}
	dacl, err := windows.ACLFromEntries([]windows.EXPLICIT_ACCESS{{
		AccessPermissions: windows.GENERIC_ALL,
		AccessMode:        windows.GRANT_ACCESS,
		Inheritance:       inherit,
		Trustee: windows.TRUSTEE{
			TrusteeForm:  windows.TRUSTEE_IS_SID,
			TrusteeType:  windows.TRUSTEE_IS_WELL_KNOWN_GROUP,
			TrusteeValue: windows.TrusteeValueFromSID(sid),
		},
	}}, old)
	if err != nil {
		return err
	}
	return windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION,
		nil, nil, dacl, nil)
}

func printWindowsNext(o Options) {
	verb := "'ep server install --system' starts the service for you. The manual equivalents (elevated PowerShell)"
	if o.DryRun {
		verb = "A real install then starts the service. The manual equivalents (elevated PowerShell)"
	}
	fmt.Fprintf(o.Out, "%s:\n", verb)
	fmt.Fprintf(o.Out, "  Start:        Start-Service %s\n", Name)
	fmt.Fprintf(o.Out, "  Check status: Get-Service %s\n", Name)
	fmt.Fprintf(o.Out, "  View logs:    Get-WinEvent -FilterHashtable @{LogName='Application'; ProviderName='%s'} -MaxEvents 20 | Format-List TimeCreated, Message\n", Name)
	fmt.Fprintf(o.Out, "  Remove:       Stop-Service %s; sc.exe delete %s\n", Name, Name)
	fmt.Fprintf(o.Out, "  Logs only hold start/stop events and warnings, not requests. The first-run admin token and web password are never logged; they are in <data dir>\\admin-token.txt (owner-only; created by whoever starts the server first).\n")
}
