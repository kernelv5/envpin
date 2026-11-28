package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kernelv5/envpin/internal/config"
)

func TestServerSubcommandsRegistered(t *testing.T) {
	root := NewRootCmd()
	for _, name := range []string{"run", "status", "install", "start", "stop", "uninstall", "reset-admin", "rekey", "background"} {
		cmd, _, err := root.Find([]string{"server", name})
		if err != nil || cmd == nil || cmd.Name() != name {
			t.Errorf("server %s not registered: %v", name, err)
		}
	}
	bg, _, _ := root.Find([]string{"server", "background"})
	if bg != nil && !bg.Hidden {
		t.Error("server background must be hidden")
	}
}

func TestServerURL(t *testing.T) {
	cases := []struct {
		addr string
		tls  bool
		want string
	}{
		{"127.0.0.1", false, "http://127.0.0.1:7700"},
		{"0.0.0.0", true, "https://127.0.0.1:7700"},
		{"::", true, "https://127.0.0.1:7700"},
		{"::1", false, "http://[::1]:7700"},
		{"10.1.2.3", true, "https://10.1.2.3:7700"},
	}
	for _, c := range cases {
		cfg := config.DefaultServer()
		cfg.Listen.Address, cfg.Listen.Port, cfg.TLS.Enabled = c.addr, 7700, c.tls
		if got := serverURL(&cfg); got != c.want {
			t.Errorf("serverURL(%s, tls=%v) = %q, want %q", c.addr, c.tls, got, c.want)
		}
	}
}

func TestReadAndPrintAdminCredentials(t *testing.T) {
	dir := t.TempDir()
	var out bytes.Buffer
	printAdminCredentials(&out, dir)
	if !strings.Contains(out.String(), "ep server reset-admin") {
		t.Errorf("missing file should point at reset-admin:\n%s", out.String())
	}
	content := "# comment\nadmin_token=epk_test-token\nweb_user=admin\nweb_password=pw=with=equals\n"
	if err := os.WriteFile(filepath.Join(dir, "admin-token.txt"), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	tok, pw, file, ok := readAdminCredentials(dir)
	if !ok || tok != "epk_test-token" || pw != "pw=with=equals" || filepath.Dir(file) != dir {
		t.Fatalf("parsed %q %q %q %v", tok, pw, file, ok)
	}
	// Not a terminal: the values must not be printed, only where they are.
	out.Reset()
	printAdminCredentials(&out, dir)
	if strings.Contains(out.String(), tok) || strings.Contains(out.String(), pw) || !strings.Contains(out.String(), file) {
		t.Errorf("credentials leaked to a non-terminal output, or the path is missing:\n%s", out.String())
	}
}
