package service

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"github.com/kernelv5/envpin/internal/config"
	"github.com/kernelv5/envpin/internal/secfile"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// The per-user registration: a value under the current user's Run key. Windows runs it
// at sign-in; no Administrator rights are needed to create it.
const (
	runKeyPath = `Software\Microsoft\Windows\CurrentVersion\Run`
	runKeyShow = `HKCU\` + runKeyPath + `\` + Name
	pidFile    = "server.pid"
	logFile    = "server.log"
)

// BackgroundCommand is the hidden `ep server background` subcommand the Run entry calls.
const BackgroundCommand = "background"

func preflightAuto(system, dryRun bool) error {
	if system {
		return Preflight(false, dryRun) // the Windows service: needs an elevated prompt
	}
	return nil
}

func installAuto(o Options) error {
	if o.System {
		o.System = false
		return Install(o)
	}
	if o.Out == nil {
		o.Out = io.Discard
	}
	if o.Err == nil {
		o.Err = io.Discard
	}
	p, err := Prepare(o)
	if err != nil {
		return err
	}
	printPlan(o, p)
	cmdline := WindowsCommandLine(p.Exe, append([]string{"server", BackgroundCommand}, p.Args()[1:]...))
	fmt.Fprintf(o.Out, "Auto-start:   at sign-in, for the current user (%s)\n", runKeyShow)
	fmt.Fprintf(o.Out, "Command line: %s\n", cmdline)
	fmt.Fprintf(o.Out, "Log file:     %s\n", filepath.Join(p.DataDir, logFile))
	if o.DryRun {
		return nil
	}
	k, _, err := registry.CreateKey(registry.CURRENT_USER, runKeyPath, registry.SET_VALUE)
	if err != nil {
		return fmt.Errorf("open %s: %w", runKeyShow, err)
	}
	defer k.Close()
	return k.SetStringValue(Name, cmdline)
}

func runValue() (string, bool) {
	k, err := registry.OpenKey(registry.CURRENT_USER, runKeyPath, registry.QUERY_VALUE)
	if err != nil {
		return "", false
	}
	defer k.Close()
	v, _, err := k.GetStringValue(Name)
	return v, err == nil && v != ""
}

func serviceExists() bool {
	h, err := windows.OpenSCManager(nil, nil, windows.SC_MANAGER_CONNECT)
	if err != nil {
		return false
	}
	defer windows.CloseServiceHandle(h) //nolint:errcheck // nothing to do if closing a query handle fails
	name, _ := windows.UTF16PtrFromString(Name)
	sh, err := windows.OpenService(h, name, windows.SERVICE_QUERY_STATUS)
	if err != nil {
		return false
	}
	windows.CloseServiceHandle(sh) //nolint:errcheck,gosec // as above
	return true
}

func query() State {
	if _, ok := runValue(); ok {
		return State{Installed: true, Kind: "starts at sign-in (current user)", Where: runKeyShow}
	}
	if serviceExists() {
		return State{Installed: true, Kind: "Windows service", Where: Name, System: true}
	}
	return State{}
}

// registeredArgv splits the Run entry into the binary and the server flags after
// "server background".
func registeredArgv() (exe string, flags []string, ok bool) {
	v, ok := runValue()
	if !ok {
		return "", nil, false
	}
	argv, err := windows.DecomposeCommandLine(v)
	if err != nil || len(argv) < 3 {
		return "", nil, false
	}
	return argv[0], argv[3:], true
}

func registeredArgs() []string {
	_, flags, _ := registeredArgv()
	return flags
}

func sc(args ...string) error {
	out, err := exec.Command("sc.exe", args...).CombinedOutput() //nolint:gosec // G204: fixed program, constant arguments
	if err != nil {
		if strings.Contains(string(out), "Access is denied") || strings.Contains(string(out), "5:") {
			return errors.New(elevatedHint)
		}
		return fmt.Errorf("sc.exe %s: %s", strings.Join(args, " "), strings.TrimSpace(string(out)))
	}
	return nil
}

func start(cfg *config.Server) error {
	exe, flags, ok := registeredArgv()
	if !ok {
		if serviceExists() {
			return sc("start", Name)
		}
		return ErrNotInstalled
	}
	return StartBackground(exe, flags, cfg.Storage.DataDir)
}

func stop(cfg *config.Server) error {
	if _, ok := runValue(); !ok {
		if serviceExists() {
			return sc("stop", Name)
		}
		return ErrNotInstalled
	}
	return stopBackground(cfg.Storage.DataDir)
}

func uninstall(cfg *config.Server) error {
	if _, ok := runValue(); !ok {
		if serviceExists() {
			_ = sc("stop", Name)
			return sc("delete", Name)
		}
		return ErrNotInstalled
	}
	_ = stopBackground(cfg.Storage.DataDir)
	k, err := registry.OpenKey(registry.CURRENT_USER, runKeyPath, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	return k.DeleteValue(Name)
}

// backgroundPID returns the process id recorded in the data directory if that process
// is still alive and is an ep binary (a recycled id of another program does not count).
func backgroundPID(dataDir string) (uint32, bool) {
	b, err := os.ReadFile(filepath.Join(dataDir, pidFile))
	if err != nil {
		return 0, false
	}
	n, err := strconv.ParseUint(strings.TrimSpace(string(b)), 10, 32)
	if err != nil || n == 0 {
		return 0, false
	}
	pid := uint32(n)
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.SYNCHRONIZE, false, pid)
	if err != nil {
		return 0, false
	}
	defer windows.CloseHandle(h) //nolint:errcheck // nothing to do if closing fails
	if ev, _ := windows.WaitForSingleObject(h, 0); ev == windows.WAIT_OBJECT_0 {
		return 0, false // exited
	}
	buf := make([]uint16, windows.MAX_LONG_PATH)
	size := uint32(len(buf))
	if err := windows.QueryFullProcessImageName(h, 0, &buf[0], &size); err != nil {
		return 0, false
	}
	self, err := resolveExe()
	if err != nil {
		return 0, false
	}
	img := windows.UTF16ToString(buf[:size])
	if !strings.EqualFold(filepath.Base(img), filepath.Base(self)) {
		return 0, false
	}
	return pid, true
}

// StartBackground starts `exe server <flags>` detached from any console, with its
// output appended to <data dir>\server.log, and records its process id. It does nothing
// if the recorded server is already running.
func StartBackground(exe string, flags []string, dataDir string) error {
	if _, ok := backgroundPID(dataDir); ok {
		return nil
	}
	if err := secfile.MkdirAll(dataDir); err != nil {
		return err
	}
	logPath := filepath.Join(dataDir, logFile)
	lf, err := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600) //nolint:gosec // G304: path inside the configured data directory
	if err != nil {
		return err
	}
	defer lf.Close()
	_ = secfile.Restrict(logPath)
	cmd := exec.Command(exe, append([]string{"server"}, flags...)...) //nolint:gosec // G204: the registered ep binary and its recorded flags
	cmd.Stdout, cmd.Stderr = lf, lf
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: windows.DETACHED_PROCESS | windows.CREATE_NEW_PROCESS_GROUP,
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start the server in the background: %w", err)
	}
	pid := cmd.Process.Pid
	_ = cmd.Process.Release()
	return secfile.WriteFile(filepath.Join(dataDir, pidFile), []byte(strconv.Itoa(pid)+"\n"))
}

func stopBackground(dataDir string) error {
	pid, ok := backgroundPID(dataDir)
	if !ok {
		_ = os.Remove(filepath.Join(dataDir, pidFile))
		return nil
	}
	h, err := windows.OpenProcess(windows.PROCESS_TERMINATE|windows.SYNCHRONIZE, false, pid)
	if err != nil {
		return fmt.Errorf("open the server process %d: %w", pid, err)
	}
	defer windows.CloseHandle(h) //nolint:errcheck // nothing to do if closing fails
	// The store commits every change atomically, so ending the process cannot corrupt it.
	if err := windows.TerminateProcess(h, 0); err != nil {
		return fmt.Errorf("stop the server process %d: %w", pid, err)
	}
	_, _ = windows.WaitForSingleObject(h, 10000)
	_ = os.Remove(filepath.Join(dataDir, pidFile))
	return nil
}
