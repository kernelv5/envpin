//go:build windows

package service

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/kernelv5/envpin/internal/config"
	"github.com/kernelv5/envpin/internal/secfile"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
)

// escapeWinArg must produce exactly what svc/mgr registers (it uses syscall.EscapeArg).
func TestEscapeWinArgMatchesSyscall(t *testing.T) {
	for _, s := range []string{
		"", "plain", `C:\Program Files\envpin\ep.exe`, `C:\dir with space\`, `a"b`, `a b"c`,
		`C:\x\"y`, `a\\"b c`, "tab\tin", `C:\Users\jörg & co\x.yaml`, `trail\`, `\\server\share name\x`,
	} {
		if got, want := escapeWinArg(s), syscall.EscapeArg(s); got != want {
			t.Errorf("escapeWinArg(%q) = %q, syscall.EscapeArg = %q", s, got, want)
		}
	}
}

func TestInstallDryRunWindows(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "my cfg", "envpin-server.yaml")
	cfg := config.DefaultServer()
	cfg.Path = cfgPath
	cfg.Storage.DataDir = filepath.Join(dir, "data dir")
	cfg.Unlock.KeyFile = filepath.Join(dir, "master.key")
	exe := filepath.Join(dir, "Program Files", "ep.exe")
	// A hand-written config without absolute paths: the service gets them as flags.
	if err := os.MkdirAll(filepath.Dir(cfgPath), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, cfgPath, "listen:\n  port: 7700\n")

	var out, errb bytes.Buffer
	if err := Install(Options{Cfg: &cfg, Exe: exe, DryRun: true, Out: &out, Err: &errb}); err != nil {
		t.Fatalf("dry run: %v", err)
	}
	s := out.String()
	for _, want := range []string{
		"Dry run", `"` + exe + `" server --config "` + cfgPath + `" --data-dir "` + cfg.Storage.DataDir + `" --key-file ` + cfg.Unlock.KeyFile,
		"LocalSystem", "SYSTEM (Full Control)", "Start-Service envpin", "Get-Service envpin", "sc.exe delete envpin", "Get-WinEvent",
	} {
		if !strings.Contains(s, want) {
			t.Errorf("dry-run output lacks %q:\n%s", want, s)
		}
	}
	for _, p := range []string{cfg.Storage.DataDir, cfg.Unlock.KeyFile} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Errorf("dry run must not create %s", p)
		}
	}
	if errb.Len() != 0 {
		t.Errorf("unexpected warnings: %s", errb.String())
	}

	// Password mode warns and shows how to supply the password.
	cfg.Unlock.Mode = config.UnlockPassword
	out.Reset()
	errb.Reset()
	if err := Install(Options{Cfg: &cfg, Exe: exe, DryRun: true, Out: &out, Err: &errb}); err != nil {
		t.Fatal(err)
	}
	if w := errb.String(); !strings.Contains(w, "cannot prompt") || !strings.Contains(w, "ENVPIN_MASTER_PASSWORD") || !strings.Contains(w, "keyfile") {
		t.Errorf("password warning missing/incomplete: %q", w)
	}
	if strings.Contains(out.String(), cfg.Unlock.KeyFile) {
		t.Errorf("password mode should not mention the key file:\n%s", out.String())
	}
}

func TestInstallSystemFlagRejectedOnWindows(t *testing.T) {
	cfg := config.DefaultServer()
	cfg.Path = filepath.Join(t.TempDir(), "c.yaml")
	if err := Install(Options{Cfg: &cfg, Exe: `C:\ep.exe`, System: true, DryRun: true}); err == nil {
		t.Error("--system should be rejected on Windows")
	}
}

func TestAccessDeniedDetection(t *testing.T) {
	if !errAccessDenied(windows.ERROR_ACCESS_DENIED) || !errAccessDenied(os.NewSyscallError("OpenSCManager", windows.ERROR_ACCESS_DENIED)) {
		t.Error("ERROR_ACCESS_DENIED not detected")
	}
	if errAccessDenied(errors.New("nope")) || errAccessDenied(windows.ERROR_FILE_NOT_FOUND) {
		t.Error("false positive")
	}
	if !strings.Contains(elevatedHint, "elevated (Administrator) PowerShell") {
		t.Errorf("hint text changed: %s", elevatedHint)
	}
}

// grantSystem must add SYSTEM without removing the owner's access or opening the file to others.
func TestGrantSystem(t *testing.T) {
	dir := t.TempDir()
	data := filepath.Join(dir, "data")
	if err := secfile.MkdirAll(data); err != nil {
		t.Fatal(err)
	}
	f := filepath.Join(data, "a.db")
	if err := secfile.WriteFile(f, []byte("x")); err != nil {
		t.Fatal(err)
	}
	for _, p := range []struct {
		path string
		dir  bool
	}{{data, true}, {f, false}} {
		if err := grantSystem(p.path, p.dir); err != nil {
			t.Fatalf("grantSystem(%s): %v", p.path, err)
		}
		if err := grantSystem(p.path, p.dir); err != nil { // idempotent
			t.Fatalf("second grantSystem(%s): %v", p.path, err)
		}
	}
	out, err := exec.Command("icacls", f).CombinedOutput()
	if err != nil {
		t.Fatalf("icacls: %v\n%s", err, out)
	}
	acl := string(out)
	if !strings.Contains(acl, "NT AUTHORITY\\SYSTEM:(F)") {
		t.Errorf("SYSTEM ACE missing:\n%s", acl)
	}
	if n := strings.Count(acl, "NT AUTHORITY\\SYSTEM"); n != 1 {
		t.Errorf("SYSTEM ACE duplicated (%d):\n%s", n, acl)
	}
	if strings.Contains(acl, "BUILTIN\\Users") || strings.Contains(acl, "Everyone") || strings.Contains(acl, "Authenticated Users") {
		t.Errorf("file became accessible to others:\n%s", acl)
	}
	me, _ := windows.GetCurrentProcessToken().GetTokenUser()
	if !strings.Contains(acl, "(F)") || !strings.Contains(strings.ToLower(acl), strings.ToLower(userName(me))) {
		t.Errorf("owner access lost:\n%s", acl)
	}
	// An explicit SYSTEM ACE does not make the file "readable by other users".
	ok, err := secfile.IsPrivate(f)
	if err != nil {
		t.Fatal(err)
	}
	if !ok {
		t.Error("IsPrivate should stay true with a SYSTEM-only extra ACE (otherwise the server warns at every start)")
	}
	// ... but any other SID (here BUILTIN\Users, S-1-5-32-545) does.
	if out, err := exec.Command("icacls", f, "/grant", "*S-1-5-32-545:R").CombinedOutput(); err != nil {
		t.Fatalf("icacls grant: %v\n%s", err, out)
	}
	if ok, err := secfile.IsPrivate(f); err != nil || ok {
		t.Errorf("IsPrivate after granting Users = %v, %v; want false", ok, err)
	}
	// A directory ACE must be inheritable: files created later get SYSTEM too.
	nf := filepath.Join(data, "later.db")
	if err := os.WriteFile(nf, []byte("y"), 0o600); err != nil {
		t.Fatal(err)
	}
	out, _ = exec.Command("icacls", nf).CombinedOutput()
	if !strings.Contains(string(out), "NT AUTHORITY\\SYSTEM:(I)(F)") {
		t.Errorf("new file in the data dir did not inherit SYSTEM:\n%s", out)
	}
}

func userName(tu *windows.Tokenuser) string {
	account, _, _, err := tu.User.Sid.LookupAccount("")
	if err != nil {
		return ""
	}
	return account
}

// --- service handler -------------------------------------------------------

type recLog struct {
	mu    sync.Mutex
	lines []string
}

func (r *recLog) add(k, m string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.lines = append(r.lines, k+": "+m)
	return nil
}
func (r *recLog) Info(_ uint32, m string) error    { return r.add("info", m) }
func (r *recLog) Warning(_ uint32, m string) error { return r.add("warn", m) }
func (r *recLog) Error(_ uint32, m string) error   { return r.add("error", m) }
func (r *recLog) text() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return strings.Join(r.lines, "\n")
}

func collect(status chan svc.Status) func() []svc.State {
	var mu sync.Mutex
	var states []svc.State
	go func() {
		for s := range status {
			mu.Lock()
			states = append(states, s.State)
			mu.Unlock()
		}
	}()
	return func() []svc.State {
		mu.Lock()
		defer mu.Unlock()
		return append([]svc.State(nil), states...)
	}
}

func TestHandlerStopCancelsContext(t *testing.T) {
	lg := &recLog{}
	started := make(chan struct{})
	h := &handler{log: lg, stopTimeout: 5 * time.Second, run: func(ctx context.Context, stdout, stderr io.Writer) error {
		close(started)
		<-ctx.Done()
		return nil
	}}
	req := make(chan svc.ChangeRequest)
	status := make(chan svc.Status, 16)
	states := collect(status)
	type result struct {
		specific bool
		code     uint32
	}
	res := make(chan result, 1)
	go func() {
		s, c := h.Execute(nil, req, status)
		res <- result{s, c}
	}()
	<-started
	req <- svc.ChangeRequest{Cmd: svc.Interrogate, CurrentStatus: svc.Status{State: svc.Running}}
	req <- svc.ChangeRequest{Cmd: svc.Stop}
	select {
	case r := <-res:
		if r.specific || r.code != 0 {
			t.Errorf("clean stop returned (%v, %d)", r.specific, r.code)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Execute did not return after Stop")
	}
	close(status)
	time.Sleep(50 * time.Millisecond)
	got := states()
	want := []svc.State{svc.StartPending, svc.Running, svc.Running, svc.StopPending}
	if len(got) != len(want) {
		t.Fatalf("states = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("states = %v, want %v", got, want)
		}
	}
	if !strings.Contains(lg.text(), "started") || !strings.Contains(lg.text(), "stopped") {
		t.Errorf("event log: %s", lg.text())
	}
}

func TestHandlerShutdownAndFailure(t *testing.T) {
	// Shutdown behaves like Stop.
	lg := &recLog{}
	started := make(chan struct{})
	h := &handler{log: lg, stopTimeout: 5 * time.Second, run: func(ctx context.Context, _, _ io.Writer) error {
		close(started)
		<-ctx.Done()
		return nil
	}}
	req := make(chan svc.ChangeRequest)
	status := make(chan svc.Status, 16)
	done := make(chan bool, 1)
	go func() { s, _ := h.Execute(nil, req, status); done <- s }()
	<-started
	req <- svc.ChangeRequest{Cmd: svc.Shutdown}
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("no return after Shutdown")
	}

	// The server failing by itself (e.g. wrong password) is a service-specific error exit.
	lg = &recLog{}
	boom := errors.New("wrong master password")
	h = &handler{log: lg, stopTimeout: time.Second, run: func(context.Context, io.Writer, io.Writer) error { return boom }}
	status = make(chan svc.Status, 16)
	specific, code := h.Execute(nil, make(chan svc.ChangeRequest), status)
	if !specific || code == 0 {
		t.Errorf("failure returned (%v, %d)", specific, code)
	}
	if !errors.Is(h.err, boom) || !strings.Contains(lg.text(), "wrong master password") {
		t.Errorf("failure not recorded: err=%v log=%s", h.err, lg.text())
	}

	// A server that ignores cancellation does not block Stop forever.
	lg = &recLog{}
	release := make(chan struct{})
	defer close(release)
	started = make(chan struct{})
	h = &handler{log: lg, stopTimeout: 100 * time.Millisecond, run: func(context.Context, io.Writer, io.Writer) error {
		close(started)
		<-release
		return nil
	}}
	req = make(chan svc.ChangeRequest)
	status = make(chan svc.Status, 16)
	done = make(chan bool, 1)
	go func() { s, _ := h.Execute(nil, req, status); done <- s }()
	<-started
	req <- svc.ChangeRequest{Cmd: svc.Stop}
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("Stop blocked past the stop timeout")
	}
	if !strings.Contains(lg.text(), "did not stop in time") {
		t.Errorf("timeout not logged: %s", lg.text())
	}
}

func TestEventWriterFilter(t *testing.T) {
	lg := &recLog{}
	w := &eventWriter{log: lg}
	input := "2026-01-02T03:04:05Z 10.0.0.1 GET /api/v1/ping 200 1ms\n" +
		"warning: key file permissions are too open\r\n" +
		"server: http: TLS handshake error\n" +
		"2026-01-02T03:04:05Z panic in handler (string) for GET /x\ngoroutine 1\n" +
		"warn"
	for _, chunk := range []string{input[:20], input[20:75], input[75:]} { // split mid-line on purpose
		if n, err := w.Write([]byte(chunk)); err != nil || n != len(chunk) {
			t.Fatalf("Write = %d, %v", n, err)
		}
	}
	got := lg.text()
	if strings.Contains(got, "GET /api/v1/ping") || strings.Contains(got, "goroutine") {
		t.Errorf("access/other lines must be dropped:\n%s", got)
	}
	for _, want := range []string{"warning: key file permissions are too open", "server: http: TLS handshake error", "panic in handler"} {
		if !strings.Contains(got, want) {
			t.Errorf("event log lacks %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "\r") {
		t.Error("carriage return not trimmed")
	}
	if !strings.HasPrefix(got, "warn: ") {
		t.Errorf("entries should be warnings: %s", got)
	}
}

func elevated() bool { return windows.GetCurrentProcessToken().IsElevated() }

func TestPreflightWindows(t *testing.T) {
	if err := Preflight(true, true); err == nil {
		t.Error("--system must be rejected on Windows, even with --dry-run")
	}
	if err := Preflight(false, true); err != nil {
		t.Errorf("a dry run needs no elevation: %v", err)
	}
	err := Preflight(false, false)
	if elevated() {
		// Elevated: either fine, or the service already exists on this machine.
		if err != nil && !errors.Is(err, errServiceExists) {
			t.Errorf("elevated preflight failed: %v", err)
		}
		return
	}
	if err == nil || !strings.Contains(err.Error(), "elevated (Administrator) PowerShell") {
		t.Errorf("non-elevated preflight = %v, want the elevation hint", err)
	}
}
