package config

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestClientMissingFile(t *testing.T) {
	home := isolate(t)
	c, err := LoadClient()
	if err != nil {
		t.Fatal(err)
	}
	if c.Path != filepath.Join(home, "client", "config.yaml") {
		t.Errorf("Path = %q", c.Path)
	}
	if c.Server != "" || c.Token != "" {
		t.Errorf("not empty: %+v", c)
	}
	if _, err := os.Stat(c.Path); !os.IsNotExist(err) {
		t.Error("LoadClient must not create the file")
	}
}

func TestClientDefaultPath(t *testing.T) {
	home := isolate(t)
	os.Unsetenv("ENVPIN_CLIENT_CONFIG")
	if got, want := ClientPath(), filepath.Join(home, ".envpin", "config.yaml"); got != want {
		t.Errorf("ClientPath = %q, want %q", got, want)
	}
}

func TestClientSaveLoad(t *testing.T) {
	isolate(t)
	c, _ := LoadClient()
	c.Server = "https://vault.example:7700"
	c.Token = "tok-file-123"
	c.Workspace = "prod"
	c.TLSFingerprint = strings.Repeat("ab", 32)
	c.ClipboardClear = Duration(30 * time.Second)
	if err := c.Save(); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		fi, err := os.Stat(c.Path)
		if err != nil {
			t.Fatal(err)
		}
		if fi.Mode().Perm() != 0o600 {
			t.Errorf("mode = %v, want 0600", fi.Mode().Perm())
		}
		di, _ := os.Stat(filepath.Dir(c.Path))
		if di.Mode().Perm() != 0o700 {
			t.Errorf("dir mode = %v, want 0700", di.Mode().Perm())
		}
	}
	back, err := LoadClient()
	if err != nil {
		t.Fatal(err)
	}
	if *back != *c {
		t.Errorf("round trip: %+v != %+v", back, c)
	}
}

func TestClientOmitsEmpty(t *testing.T) {
	isolate(t)
	c, _ := LoadClient()
	c.Server = "http://x:1"
	if err := c.Save(); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(c.Path)
	for _, k := range []string{"token", "workspace", "tls_fingerprint", "clipboard_clear"} {
		if strings.Contains(string(data), k) {
			t.Errorf("empty %s written:\n%s", k, data)
		}
	}
}

func TestClientEnvOverridesNeverSaved(t *testing.T) {
	isolate(t)
	c, _ := LoadClient()
	c.Server = "http://file:1"
	c.Token = "file-token"
	c.Workspace = "filews"
	if err := c.Save(); err != nil {
		t.Fatal(err)
	}

	t.Setenv("ENVPIN_SERVER", "https://env.example:9/")
	t.Setenv("ENVPIN_TOKEN", "SECRET-ENV-TOKEN")
	t.Setenv("ENVPIN_WORKSPACE", "envws")

	c2, err := LoadClient()
	if err != nil {
		t.Fatal(err)
	}
	r := c2.Resolve()
	if r.Server != "https://env.example:9" || r.Token != "SECRET-ENV-TOKEN" || r.Workspace != "envws" {
		t.Errorf("env not applied: %+v", r)
	}
	if !r.ServerFromEnv || !r.TokenFromEnv || !r.WorkspaceFromEnv {
		t.Errorf("FromEnv flags: %+v", r)
	}
	// Resolve must not mutate the Client, so a Save keeps file values only.
	if c2.Token != "file-token" || c2.Server != "http://file:1" || c2.Workspace != "filews" {
		t.Errorf("Resolve mutated client: %+v", c2)
	}
	c2.Workspace = "changed"
	if err := c2.Save(); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(c2.Path)
	text := string(data)
	for _, leak := range []string{"SECRET-ENV-TOKEN", "env.example", "envws"} {
		if strings.Contains(text, leak) {
			t.Errorf("env value %q leaked to file:\n%s", leak, text)
		}
	}
	if !strings.Contains(text, "file-token") || !strings.Contains(text, "changed") {
		t.Errorf("file values lost:\n%s", text)
	}
}

func TestResolveDefaults(t *testing.T) {
	isolate(t)
	tests := []struct {
		name string
		c    Client
		want Resolved
	}{
		{"empty", Client{}, Resolved{Server: "http://127.0.0.1:7700", Workspace: "default", ClipboardClear: 20 * time.Second}},
		{"file values", Client{Server: "http://h:1/", Token: "t", Workspace: "w", TLSFingerprint: "ff", ClipboardClear: Duration(5 * time.Second)},
			Resolved{Server: "http://h:1", Token: "t", Workspace: "w", TLSFingerprint: "ff", ClipboardClear: 5 * time.Second}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.c.Resolve(); got != tc.want {
				t.Errorf("got %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestClientBadFile(t *testing.T) {
	isolate(t)
	p := ClientPath()
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("server: ["), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadClient(); err == nil {
		t.Error("expected parse error")
	}
}
