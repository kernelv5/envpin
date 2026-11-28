//go:build !windows

package cli

import (
	"bytes"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/kernelv5/envpin/internal/wire"
)

func runtimeGOOSIsNotLinux() bool { return runtime.GOOS != "linux" }

// waitTerm is the helper child for the signal tests: exit 42 on SIGTERM, 43 on SIGINT.
func waitTerm(ready string) {
	ch := make(chan os.Signal, 1)
	signal.Notify(ch, syscall.SIGTERM, syscall.SIGINT)
	_ = os.WriteFile(ready, []byte("ready"), 0o600)
	select {
	case s := <-ch:
		if s == syscall.SIGINT {
			os.Exit(43)
		}
		os.Exit(42)
	case <-time.After(20 * time.Second):
		os.Exit(1)
	}
}

// countInt is the helper child counting INT, HUP, QUIT and TERM: after the first signal it
// waits a little for more, then writes "INT=a HUP=b QUIT=c TERM=d" to out and exits.
func countInt(ready, out string) {
	ch := make(chan os.Signal, 16)
	signal.Notify(ch, syscall.SIGINT, syscall.SIGHUP, syscall.SIGQUIT, syscall.SIGTERM)
	_ = os.WriteFile(ready, []byte("ready"), 0o600)
	n := map[os.Signal]int{}
	select {
	case s := <-ch:
		n[s]++
	case <-time.After(15 * time.Second):
		os.Exit(1)
	}
	deadline := time.After(700 * time.Millisecond)
	for done := false; !done; {
		select {
		case s := <-ch:
			n[s]++
		case <-deadline:
			done = true
		}
	}
	_ = os.WriteFile(out, []byte(sigCounts(n)), 0o600)
	os.Exit(0)
}

func sigCounts(n map[os.Signal]int) string {
	return "INT=" + strconv.Itoa(n[syscall.SIGINT]) + " HUP=" + strconv.Itoa(n[syscall.SIGHUP]) +
		" QUIT=" + strconv.Itoa(n[syscall.SIGQUIT]) + " TERM=" + strconv.Itoa(n[syscall.SIGTERM])
}

// SIGTERM sent to the envpin process itself is forwarded to the child; ep returns
// the child's exit code.
func TestRunForwardsSIGTERM(t *testing.T) {
	t12Setup(t, t12Token, t12Vars)
	ready := filepath.Join(t.TempDir(), "ready")
	go func() {
		waitForFile(ready)
		_ = syscall.Kill(os.Getpid(), syscall.SIGTERM)
	}()
	_, errs, err := t12Run(t, "", nil, "wait-term", ready)
	if c := t12Code(t, err); c != 42 {
		t.Errorf("exit = %d, want 42 (stderr %q)", c, errs)
	}
}

func waitForFile(path string) bool {
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(path); err == nil {
			return true
		}
		time.Sleep(10 * time.Millisecond)
	}
	return false
}

// startDetachedEnvpin starts a real envpin process (this test binary in "cli" mode) in a
// new session, i.e. without a controlling terminal, running `ep run -- <helper args>`.
func startDetachedEnvpin(t *testing.T, helperArgs ...string) (*exec.Cmd, *bytes.Buffer) {
	t.Helper()
	args := []string{"-test.run=^TestRunHelperProcess$", "--", "cli", "run", "--", os.Args[0], "-test.run=^TestRunHelperProcess$", "--"}
	cmd := exec.Command(os.Args[0], append(args, helperArgs...)...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true} // session + group leader: pgid == pid
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) })
	return cmd, &stderr
}

// Without a controlling terminal the child must get exactly one SIGINT, SIGHUP or SIGQUIT
// whether the sender signals the envpin pid or the whole envpin process group.
func TestRunForwardsSignalsWithoutTTY(t *testing.T) {
	sigs := []struct {
		name string
		sig  syscall.Signal
		want string
	}{
		{"INT", syscall.SIGINT, "INT=1 HUP=0 QUIT=0 TERM=0"},
		{"HUP", syscall.SIGHUP, "INT=0 HUP=1 QUIT=0 TERM=0"},
		{"QUIT", syscall.SIGQUIT, "INT=0 HUP=0 QUIT=1 TERM=0"},
		{"TERM", syscall.SIGTERM, "INT=0 HUP=0 QUIT=0 TERM=1"},
	}
	targets := []struct {
		name   string
		target func(pid int) int
	}{
		{"pid", func(pid int) int { return pid }},
		{"pgid", func(pid int) int { return -pid }},
	}
	for _, s := range sigs {
		for _, tg := range targets {
			t.Run("kill -"+s.name+" "+tg.name, func(t *testing.T) {
				t12Setup(t, t12Token, t12Vars)
				dir := t.TempDir()
				ready, out := filepath.Join(dir, "ready"), filepath.Join(dir, "out")
				cmd, stderr := startDetachedEnvpin(t, "count-int", ready, out)
				if !waitForFile(ready) {
					t.Fatalf("child never became ready: %s", stderr.String())
				}
				_ = syscall.Kill(tg.target(cmd.Process.Pid), s.sig)
				if err := cmd.Wait(); err != nil {
					t.Fatalf("ep run: %v (stderr %q)", err, stderr.String())
				}
				got, err := os.ReadFile(out)
				if err != nil {
					t.Fatal(err)
				}
				if string(got) != s.want {
					t.Errorf("child received %q, want %q", got, s.want)
				}
			})
		}
	}
}

// In terminal mode SIGHUP and SIGQUIT are forwarded to the child unconditionally (the
// child is in envpin's group, so there is no group to signal), and SIGTERM too.
func TestForwardSignalTerminalMode(t *testing.T) {
	dir := t.TempDir()
	ready, out := filepath.Join(dir, "ready"), filepath.Join(dir, "out")
	t.Setenv(t12HelperEnv, "1")
	child := exec.Command(os.Args[0], "-test.run=^TestRunHelperProcess$", "--", "count-int", ready, out)
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = child.Process.Kill() })
	if !waitForFile(ready) {
		t.Fatal("child never became ready")
	}
	forwardSignal(child.Process, syscall.SIGHUP, false)
	forwardSignal(child.Process, syscall.SIGQUIT, false)
	forwardSignal(child.Process, syscall.SIGTERM, false)
	if err := child.Wait(); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(out)
	if want := "INT=0 HUP=1 QUIT=1 TERM=1"; string(got) != want {
		t.Errorf("child received %q, want %q", got, want)
	}
}

func TestSignalsToCatch(t *testing.T) {
	want := map[os.Signal]bool{syscall.SIGINT: true, syscall.SIGTERM: true, syscall.SIGHUP: true, syscall.SIGQUIT: true}
	for _, own := range []bool{false, true} {
		got := map[os.Signal]bool{}
		for _, s := range signalsToCatch(own) {
			got[s] = true
		}
		for s := range want {
			if !got[s] {
				t.Errorf("ownGroup=%v: %v is not caught", own, s)
			}
		}
	}
}

// stubborn is a helper child that ignores SIGTERM and writes its pid to the ready file.
func stubborn(ready string) {
	signal.Ignore(syscall.SIGTERM)
	_ = os.WriteFile(ready, []byte(strconv.Itoa(os.Getpid())), 0o600)
	time.Sleep(40 * time.Second)
	os.Exit(1)
}

// spawnTree is a helper child that starts a grandchild (term-marker) and waits for it.
func spawnTree(ready, marker string) {
	gc := exec.Command(os.Args[0], "-test.run=^TestRunHelperProcess$", "--", "term-marker", ready, marker)
	gc.Env = os.Environ()
	if err := gc.Start(); err != nil {
		os.Exit(1)
	}
	_ = gc.Wait()
	os.Exit(0)
}

// termMarker is the grandchild: it writes the marker file when it gets SIGTERM.
func termMarker(ready, marker string) {
	ch := make(chan os.Signal, 1)
	signal.Notify(ch, syscall.SIGTERM)
	_ = os.WriteFile(ready, []byte("ready"), 0o600)
	select {
	case <-ch:
		_ = os.WriteFile(marker, []byte("term"), 0o600)
		os.Exit(0)
	case <-time.After(20 * time.Second):
		os.Exit(1)
	}
}

// Without a terminal SIGTERM goes to the child's whole process group: a grandchild gets it.
func TestRunSIGTERMReachesProcessTree(t *testing.T) {
	t12Setup(t, t12Token, t12Vars)
	dir := t.TempDir()
	ready, marker := filepath.Join(dir, "ready"), filepath.Join(dir, "marker")
	cmd, stderr := startDetachedEnvpin(t, "spawn-tree", ready, marker)
	if !waitForFile(ready) {
		t.Fatalf("grandchild never became ready: %s", stderr.String())
	}
	_ = syscall.Kill(cmd.Process.Pid, syscall.SIGTERM)
	_ = cmd.Wait()
	if !waitForFile(marker) {
		t.Error("the grandchild did not receive SIGTERM: the signal was not sent to the process group")
	}
}

// The child of a terminal-less envpin is the leader of its own process group; with a
// terminal it shares envpin's.
func TestChildGroupModeWithoutTTY(t *testing.T) {
	if _, hasTTY := terminalForegroundPgrp(); hasTTY {
		t.Skip("this test run has a terminal")
	}
	attr, own := childGroupMode()
	if !own || attr == nil || !attr.Setpgid {
		t.Errorf("childGroupMode() = %+v, %v; want Setpgid and ownGroup", attr, own)
	}
}
func TestShouldForwardSIGINT(t *testing.T) {
	cases := []struct {
		name    string
		fg      int
		haveTTY bool
		own     int
		want    bool
	}{
		{"terminal, envpin in foreground group: child already got it", 4242, true, 4242, false},
		{"terminal, envpin in a background group", 4242, true, 5000, true},
		{"no controlling terminal", 0, false, 4242, true},
		{"no terminal, pgrp values irrelevant", 4242, false, 4242, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := shouldForwardSIGINT(tc.fg, tc.haveTTY, tc.own); got != tc.want {
				t.Errorf("shouldForwardSIGINT(%d, %v, %d) = %v, want %v", tc.fg, tc.haveTTY, tc.own, got, tc.want)
			}
		})
	}
}

// A secret over the per-variable limit makes exec fail with E2BIG: envpin names the key
// (never the value), suggests --tag and exits 126.
func TestRunOversizedSecret(t *testing.T) {
	if runtimeGOOSIsNotLinux() {
		t.Skip("per-variable limit is Linux-specific")
	}
	big := strings.Repeat("A", 200*1024)
	t12Setup(t, t12Token, []wire.EnvVar{
		{Key: "HUGE_CERT", Value: big, Sensitive: true},
		{Key: "SMALL", Value: "small-value-1", Sensitive: true},
	})
	out, errs, err := t12Run(t, "", nil, "exit", "0")
	if c := t12Code(t, err); c != 126 {
		t.Fatalf("exit = %d, want 126 (stderr %q)", c, errs)
	}
	if !strings.Contains(errs, "HUGE_CERT (200 KiB)") || !strings.Contains(errs, "--tag") || !strings.Contains(errs, "128 KiB") {
		t.Errorf("stderr = %q", errs)
	}
	if strings.Contains(errs, "SMALL") || strings.Contains(out+errs, "AAAAAAAA") || strings.Contains(out+errs, "small-value-1") {
		t.Errorf("message names the wrong keys or leaks values: %q", errs)
	}
}
