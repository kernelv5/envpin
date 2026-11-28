//go:build linux

package cli

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func processAlive(pid int) bool {
	if err := syscall.Kill(pid, 0); err != nil {
		return false
	}
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return false
	}
	// "pid (comm) S ...": a zombie (Z) is dead.
	s := string(b)
	return !strings.HasPrefix(strings.TrimSpace(s[strings.LastIndexByte(s, ')')+1:]), "Z")
}

// SIGKILLing envpin must not leave the command running (Pdeathsig). The child ignores
// SIGTERM, so only the kernel's SIGKILL can stop it.
func TestRunChildDiesWhenEnvpinIsKilled(t *testing.T) {
	t12Setup(t, t12Token, t12Vars)
	ready := filepath.Join(t.TempDir(), "ready")
	cmd, stderr := startDetachedEnvpin(t, "stubborn", ready)
	if !waitForFile(ready) {
		t.Fatalf("child never became ready: %s", stderr.String())
	}
	var pid int
	for i := 0; i < 200 && pid == 0; i++ { // the file may be created before it is filled
		b, _ := os.ReadFile(ready)
		pid, _ = strconv.Atoi(string(b))
		time.Sleep(5 * time.Millisecond)
	}
	if pid == 0 || !processAlive(pid) {
		t.Fatalf("child pid %d is not running", pid)
	}
	t.Cleanup(func() { _ = syscall.Kill(pid, syscall.SIGKILL) })
	if err := cmd.Process.Kill(); err != nil { // SIGKILL: envpin cannot forward anything
		t.Fatal(err)
	}
	_ = cmd.Wait()
	deadline := time.Now().Add(time.Second)
	for processAlive(pid) && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if processAlive(pid) {
		t.Error("the child is still running 1 s after envpin was SIGKILLed")
	}
}
