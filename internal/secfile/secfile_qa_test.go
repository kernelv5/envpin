package secfile

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

// aclLines returns the ACE lines icacls prints for path (Windows only).
func aclLines(t *testing.T, path string) []string {
	t.Helper()
	out, err := exec.Command("icacls", path).CombinedOutput()
	if err != nil {
		t.Fatalf("icacls %s: %v\n%s", path, err, out)
	}
	var lines []string
	for _, l := range strings.Split(string(out), "\n") {
		l = strings.TrimSpace(l)
		if l == "" || strings.HasPrefix(l, "Successfully processed") {
			continue
		}
		if i := strings.LastIndex(l, " "); i >= 0 {
			l = l[i+1:]
		}
		lines = append(lines, l)
	}
	return lines
}

func whoami(t *testing.T) string {
	out, err := exec.Command("whoami").Output()
	if err != nil {
		t.Fatal(err)
	}
	return strings.ToLower(strings.TrimSpace(string(out)))
}

func assertOwnerOnlyWindows(t *testing.T, path string, wantInherit bool) {
	t.Helper()
	lines := aclLines(t, path)
	t.Logf("%s ACL: %q", path, lines)
	if len(lines) != 1 {
		t.Fatalf("%s: want exactly one ACE, got %q", path, lines)
	}
	l := strings.ToLower(lines[0])
	if !strings.HasPrefix(l, whoami(t)) {
		t.Errorf("%s: ACE not for current user: %q", path, lines[0])
	}
	if strings.Contains(l, "(i)") {
		t.Errorf("%s: inherited ACE: %q", path, lines[0])
	}
	if !strings.Contains(l, "(f)") {
		t.Errorf("%s: user lacks full control: %q", path, lines[0])
	}
	if wantInherit && !(strings.Contains(l, "(oi)") && strings.Contains(l, "(ci)")) {
		t.Errorf("%s: directory ACE not inherited by children: %q", path, lines[0])
	}
	for _, bad := range []string{"everyone", "users", "authenticated", "administrators", "system"} {
		if strings.Contains(l, bad) {
			t.Errorf("%s: ACE mentions %s", path, bad)
		}
	}
}

func assertUnixMode(t *testing.T, path string, want os.FileMode) {
	t.Helper()
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != want {
		t.Errorf("%s mode %v want %v", path, fi.Mode().Perm(), want)
	}
}

func TestQAFileAndDirPermissions(t *testing.T) {
	base := filepath.Join(t.TempDir(), "dir with spaces ünï", "nested")
	p := filepath.Join(base, "secret file.key")
	if err := WriteFile(p, []byte("data")); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS == "windows" {
		assertOwnerOnlyWindows(t, p, false)
		assertOwnerOnlyWindows(t, base, true)
	} else {
		assertUnixMode(t, p, 0o600)
		assertUnixMode(t, base, 0o700)
	}
	// permissive umask
	if runtime.GOOS != "windows" {
		old := umaskSet(0)
		defer umaskSet(old)
		p2 := filepath.Join(base, "umask0.key")
		if err := WriteFile(p2, []byte("x")); err != nil {
			t.Fatal(err)
		}
		assertUnixMode(t, p2, 0o600)
		d2 := filepath.Join(base, "newdir")
		if err := MkdirAll(d2); err != nil {
			t.Fatal(err)
		}
		assertUnixMode(t, d2, 0o700)
	}
}

func TestQAWriteFileReplacesLooseFile(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "loose")
	os.WriteFile(p, []byte("old"), 0o666)
	openToOthers(t, p)
	if ok, _ := IsPrivate(p); ok {
		t.Fatal("setup: file should not be private")
	}
	if err := WriteFile(p, []byte("new")); err != nil {
		t.Fatal(err)
	}
	if ok, err := IsPrivate(p); err != nil || !ok {
		t.Errorf("overwritten loose file stayed non-private: %v %v", ok, err)
	}
	if runtime.GOOS == "windows" {
		assertOwnerOnlyWindows(t, p, false)
	} else {
		assertUnixMode(t, p, 0o600)
	}
	b, _ := os.ReadFile(p)
	if string(b) != "new" {
		t.Errorf("content %q", b)
	}
}

func TestQAWriteFileLargeAndEmpty(t *testing.T) {
	dir := t.TempDir()
	big := bytes.Repeat([]byte("0123456789"), 1<<20)
	p := filepath.Join(dir, "big")
	if err := WriteFile(p, big); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(p); !bytes.Equal(b, big) {
		t.Error("big content mismatch")
	}
	e := filepath.Join(dir, "empty")
	if err := WriteFile(e, nil); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(e); err != nil || fi.Size() != 0 {
		t.Error("empty file")
	}
}

func TestQAWriteFileErrors(t *testing.T) {
	dir := t.TempDir()
	// destination is a directory
	d := filepath.Join(dir, "adir")
	os.Mkdir(d, 0o700)
	if err := WriteFile(d, []byte("x")); err == nil {
		t.Error("wrote over a directory")
	}
	// no temp files left behind after failure
	ents, _ := os.ReadDir(dir)
	for _, e := range ents {
		if strings.Contains(e.Name(), ".tmp-") {
			t.Errorf("temp file left behind: %s", e.Name())
		}
	}
	// parent is a regular file
	f := filepath.Join(dir, "afile")
	os.WriteFile(f, []byte("x"), 0o600)
	if err := WriteFile(filepath.Join(f, "child"), []byte("x")); err == nil {
		t.Error("wrote under a regular file")
	}
	// missing path pieces
	if err := Restrict(filepath.Join(dir, "does-not-exist")); err == nil {
		t.Error("Restrict on missing file succeeded")
	}
	if err := RestrictDir(filepath.Join(dir, "does-not-exist")); err == nil {
		t.Error("RestrictDir on missing dir succeeded")
	}
	if _, err := IsPrivate(filepath.Join(dir, "does-not-exist")); err == nil {
		t.Error("IsPrivate on missing file gave no error")
	}
}

func TestQAWriteFileConcurrent(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "c")
	var wg sync.WaitGroup
	errs := make(chan error, 16)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			errs <- WriteFile(p, bytes.Repeat([]byte{byte('a' + i)}, 4096))
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Logf("concurrent WriteFile error (informational): %v", err)
		}
	}
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	// never a torn file
	if len(b) != 4096 || len(bytes.Trim(b, string(b[:1]))) != 0 {
		t.Errorf("torn write: len=%d", len(b))
	}
	ents, _ := os.ReadDir(dir)
	if len(ents) != 1 {
		t.Errorf("leftover files: %v", ents)
	}
}

func TestQAIsPrivateUnix(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip()
	}
	p := filepath.Join(t.TempDir(), "f")
	for mode, want := range map[os.FileMode]bool{0o600: true, 0o400: true, 0o640: false, 0o604: false, 0o660: false, 0o644: false, 0o777: false} {
		os.WriteFile(p, []byte("x"), 0o600)
		os.Chmod(p, mode)
		if got, _ := IsPrivate(p); got != want {
			t.Errorf("mode %v: IsPrivate=%v want %v", mode, got, want)
		}
	}
}

func TestQACreateFileExclusive(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "sub", "new.key")
	if err := CreateFile(p, []byte("first")); err != nil {
		t.Fatal(err)
	}
	err := CreateFile(p, []byte("second"))
	if !errors.Is(err, os.ErrExist) {
		t.Fatalf("second create: %v (want ErrExist)", err)
	}
	if b, _ := os.ReadFile(p); string(b) != "first" {
		t.Errorf("existing file modified: %q", b)
	}
	ents, _ := os.ReadDir(filepath.Dir(p))
	if len(ents) != 1 {
		t.Errorf("temp files left behind: %v", ents)
	}
	if runtime.GOOS == "windows" {
		assertOwnerOnlyWindows(t, p, false)
		assertOwnerOnlyWindows(t, filepath.Dir(p), true)
	} else {
		assertUnixMode(t, p, 0o600)
		assertUnixMode(t, filepath.Dir(p), 0o700)
	}
	// creating over a directory / over a dangling file path
	d := filepath.Join(dir, "adir")
	os.Mkdir(d, 0o700)
	if err := CreateFile(d, []byte("x")); err == nil {
		t.Error("CreateFile over directory succeeded")
	}
	// parent is a file
	if err := CreateFile(filepath.Join(p, "child"), []byte("x")); err == nil {
		t.Error("CreateFile under a regular file succeeded")
	}
	// empty + large payloads
	if err := CreateFile(filepath.Join(dir, "empty"), nil); err != nil {
		t.Error(err)
	}
	big := bytes.Repeat([]byte("z"), 3<<20)
	bp := filepath.Join(dir, "big")
	if err := CreateFile(bp, big); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(bp); !bytes.Equal(b, big) {
		t.Error("big content")
	}
	ents, _ = os.ReadDir(dir)
	for _, e := range ents {
		if strings.Contains(e.Name(), ".tmp-") {
			t.Errorf("temp left: %s", e.Name())
		}
	}
}

func TestQACreateFileConcurrent(t *testing.T) {
	for round := 0; round < 30; round++ {
		dir := t.TempDir()
		p := filepath.Join(dir, "x", "c.key")
		const n = 12
		var wg sync.WaitGroup
		start := make(chan struct{})
		results := make([]error, n)
		for i := 0; i < n; i++ {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				<-start
				results[i] = CreateFile(p, bytes.Repeat([]byte{byte('a' + i)}, 2048))
			}(i)
		}
		close(start)
		wg.Wait()
		wins := 0
		for i, err := range results {
			switch {
			case err == nil:
				wins++
			case errors.Is(err, os.ErrExist):
			default:
				t.Errorf("round %d caller %d unexpected error: %v", round, i, err)
			}
		}
		if wins != 1 {
			t.Fatalf("round %d: %d winners, want exactly 1", round, wins)
		}
		b, err := os.ReadFile(p)
		if err != nil || len(b) != 2048 || len(bytes.Trim(b, string(b[:1]))) != 0 {
			t.Fatalf("round %d: bad content len=%d err=%v", round, len(b), err)
		}
		ents, _ := os.ReadDir(filepath.Dir(p))
		if len(ents) != 1 {
			t.Fatalf("round %d: leftovers %v", round, ents)
		}
	}
}

// A reader polling while creators race must never see a partial/empty file.
func TestQACreateFileNoPartialRead(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "p.key")
	payload := bytes.Repeat([]byte("k"), 64*1024)
	done := make(chan struct{})
	var bad int
	go func() {
		defer close(done)
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			b, err := os.ReadFile(p)
			if err == nil && len(b) != len(payload) {
				bad++
			}
			if err == nil {
				return
			}
		}
	}()
	time.Sleep(5 * time.Millisecond)
	if err := CreateFile(p, payload); err != nil {
		t.Fatal(err)
	}
	<-done
	if bad != 0 {
		t.Errorf("reader observed %d partial files", bad)
	}
}
