package secfile

import (
	"os"
	"path/filepath"
	"testing"
)

func TestWriteFilePrivate(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "nested", "dir")
	p := filepath.Join(dir, "secret.key")
	if err := WriteFile(p, []byte("one")); err != nil {
		t.Fatal(err)
	}
	if err := WriteFile(p, []byte("two")); err != nil { // overwrite
		t.Fatal(err)
	}
	b, err := os.ReadFile(p)
	if err != nil || string(b) != "two" {
		t.Fatalf("read back %q, %v", b, err)
	}
	for _, path := range []string{p, dir} {
		ok, err := IsPrivate(path)
		if err != nil {
			t.Fatal(err)
		}
		if !ok {
			t.Errorf("%s is not owner-only", path)
		}
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		t.Errorf("temp files left behind: %v", entries)
	}
}

func TestIsPrivateDetectsOpenFile(t *testing.T) {
	p := filepath.Join(t.TempDir(), "open.txt")
	if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	openToOthers(t, p)
	ok, err := IsPrivate(p)
	if err != nil {
		t.Fatal(err)
	}
	if ok {
		t.Error("world-readable file reported private")
	}
	if err := Restrict(p); err != nil {
		t.Fatal(err)
	}
	if ok, _ := IsPrivate(p); !ok {
		t.Error("Restrict did not make file private")
	}
}
