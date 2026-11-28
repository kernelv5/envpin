package config

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/spf13/pflag"
	"gopkg.in/yaml.v3"
)

// isolate points every home-ish env var at a temp dir and clears ENVPIN_* overrides.
func isolate(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("APPDATA", filepath.Join(home, "AppData", "Roaming"))
	t.Setenv("ENVPIN_CONFIG", filepath.Join(home, "cfg", "envpin-server.yaml"))
	t.Setenv("ENVPIN_CLIENT_CONFIG", filepath.Join(home, "client", "config.yaml"))
	for _, st := range settings {
		t.Setenv(st.env, "")
		os.Unsetenv(st.env)
	}
	for _, k := range []string{"ENVPIN_SERVER", "ENVPIN_TOKEN", "ENVPIN_WORKSPACE"} {
		t.Setenv(k, "")
		os.Unsetenv(k)
	}
	return home
}

func newFS(t *testing.T, args ...string) *pflag.FlagSet {
	t.Helper()
	fs := pflag.NewFlagSet("test", pflag.ContinueOnError)
	BindServerFlags(fs)
	if err := fs.Parse(args); err != nil {
		t.Fatal(err)
	}
	return fs
}

func writeCfg(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "s.yaml")
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestPaths(t *testing.T) {
	home := isolate(t)
	os.Unsetenv("ENVPIN_CONFIG")
	os.Unsetenv("ENVPIN_CLIENT_CONFIG")
	wantBase := filepath.Join(home, ".envpin")
	if runtime.GOOS == "windows" {
		wantBase = filepath.Join(home, "AppData", "Roaming", "envpin")
	}
	if got := BaseDir(); got != wantBase {
		t.Errorf("BaseDir = %q, want %q", got, wantBase)
	}
	if got, want := DefaultServerPath(), filepath.Join(wantBase, "envpin-server.yaml"); got != want {
		t.Errorf("DefaultServerPath = %q, want %q", got, want)
	}
	if got, want := ClientPath(), filepath.Join(home, ".envpin", "config.yaml"); got != want {
		t.Errorf("ClientPath = %q, want %q", got, want)
	}
	t.Setenv("ENVPIN_CONFIG", "/x/y.yaml")
	if got := DefaultServerPath(); got != "/x/y.yaml" && got != filepath.FromSlash("/x/y.yaml") {
		t.Errorf("ENVPIN_CONFIG ignored: %q", got)
	}
}

func TestExpandHome(t *testing.T) {
	home := isolate(t)
	tests := []struct{ in, want string }{
		{"~", home},
		{"~/a/b", filepath.Join(home, "a", "b")},
		{`~\a`, filepath.Join(home, "a")},
		{"/abs/~/x", "/abs/~/x"},
		{"~user/x", "~user/x"},
		{"", ""},
	}
	for _, tc := range tests {
		if got := ExpandHome(tc.in); got != tc.want {
			t.Errorf("ExpandHome(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestDefaults(t *testing.T) {
	isolate(t)
	d := DefaultServer()
	base := BaseDir()
	want := Server{
		Listen:  Listen{Address: "127.0.0.1", Port: 7700, AllowedCIDRs: []string{}},
		Storage: Storage{DataDir: filepath.Join(base, "data")},
		Unlock:  Unlock{Mode: "keyfile", KeyFile: filepath.Join(base, "master.key")},
		Session: Session{UIIdleTimeout: Duration(15 * time.Minute)},
		Audit:   Audit{RetentionDays: 90},
		MCP:     MCP{Enabled: true, RunAllowlist: []string{}},
	}
	if !reflect.DeepEqual(d, want) {
		t.Errorf("defaults = %+v, want %+v", d, want)
	}
	if err := d.Validate(); err != nil {
		t.Errorf("defaults invalid: %v", err)
	}
	if d.Addr() != "127.0.0.1:7700" {
		t.Errorf("Addr = %q", d.Addr())
	}
}

func TestFirstRunCreatesFile(t *testing.T) {
	home := isolate(t)
	cfg, created, err := LoadServer("", nil)
	if err != nil {
		t.Fatal(err)
	}
	if !created {
		t.Error("created = false on first run")
	}
	wantPath := filepath.Join(home, "cfg", "envpin-server.yaml")
	if cfg.Path != wantPath {
		t.Errorf("Path = %q, want %q", cfg.Path, wantPath)
	}
	data, err := os.ReadFile(wantPath)
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	for _, s := range []string{"# ", "listen:", "allowed_cidrs: []", "port: 7700", "mode: keyfile", "ui_idle_timeout: 15m", "default_token_ttl: 0", "retention_days: 90", "allow_run: false"} {
		if !strings.Contains(text, s) {
			t.Errorf("first-run file missing %q:\n%s", s, text)
		}
	}
	d := DefaultServer()
	if !reflect.DeepEqual(*cfg, withPath(d, wantPath)) {
		t.Errorf("loaded = %+v, want defaults", *cfg)
	}
	// The written file itself parses (strictly) to the defaults.
	var back Server
	dec := yaml.NewDecoder(strings.NewReader(text))
	dec.KnownFields(true)
	if err := dec.Decode(&back); err != nil {
		t.Fatal(err)
	}
	back.Path = wantPath
	if !reflect.DeepEqual(back, withPath(d, wantPath)) {
		t.Errorf("file contents = %+v, want defaults", back)
	}
	if runtime.GOOS != "windows" {
		fi, _ := os.Stat(wantPath)
		if fi.Mode().Perm() != 0o600 {
			t.Errorf("mode = %v, want 0600", fi.Mode().Perm())
		}
	}
	// Second load: exists, not created.
	_, created, err = LoadServer("", nil)
	if err != nil || created {
		t.Errorf("second load created=%v err=%v", created, err)
	}
}

func withPath(s Server, p string) Server { s.Path = p; return s }

func TestPrecedence(t *testing.T) {
	// Each case: a file value (A), an env value (B), a flag value (C), and a getter.
	// Shared file prelude keeps the config valid (TLS on, cert+key paired).
	const prelude = "tls:\n  enabled: true\n  cert_file: /c.pem\n  key_file: /k.pem\n"
	tests := []struct {
		name     string
		env      string
		flag     string
		fileYAML string // fragment replacing the prelude/defaults for this setting
		envVal   string
		flagVal  string
		get      func(*Server) any
		wantFile any
		wantEnv  any
		wantFlag any
		def      any
	}{
		{"address", "ENVPIN_LISTEN_ADDRESS", "address", "listen:\n  address: 127.0.0.2\n", "localhost", "::1",
			func(s *Server) any { return s.Listen.Address }, "127.0.0.2", "localhost", "::1", "127.0.0.1"},
		{"port", "ENVPIN_LISTEN_PORT", "port", "listen:\n  port: 8001\n", "8002", "8003",
			func(s *Server) any { return s.Listen.Port }, 8001, 8002, 8003, 7700},
		{"allowed_cidrs", "ENVPIN_LISTEN_ALLOWED_CIDRS", "allowed-cidrs", "listen:\n  allowed_cidrs: [\"10.0.0.0/8\"]\n", "192.168.0.0/16, 172.16.0.0/12", "10.1.0.0/16",
			func(s *Server) any { return s.Listen.AllowedCIDRs }, []string{"10.0.0.0/8"}, []string{"192.168.0.0/16", "172.16.0.0/12"}, []string{"10.1.0.0/16"}, []string{}},
		{"tls.enabled", "ENVPIN_TLS_ENABLED", "tls", "tls:\n  enabled: true\n", "false", "true",
			func(s *Server) any { return s.TLS.Enabled }, true, false, true, false},
		{"tls.cert_file", "ENVPIN_TLS_CERT_FILE", "tls-cert", "tls:\n  cert_file: /a.pem\n  key_file: /k.pem\n", "/b.pem", "/c.pem",
			func(s *Server) any { return filepath.ToSlash(s.TLS.CertFile) }, "/a.pem", "/b.pem", "/c.pem", ""},
		{"tls.key_file", "ENVPIN_TLS_KEY_FILE", "tls-key", "tls:\n  cert_file: /c.pem\n  key_file: /a.key\n", "/b.key", "/c.key",
			func(s *Server) any { return filepath.ToSlash(s.TLS.KeyFile) }, "/a.key", "/b.key", "/c.key", ""},
		{"storage.data_dir", "ENVPIN_STORAGE_DATA_DIR", "data-dir", "storage:\n  data_dir: /d/a\n", "/d/b", "/d/c",
			func(s *Server) any { return filepath.ToSlash(s.Storage.DataDir) }, "/d/a", "/d/b", "/d/c", "<base>/data"},
		{"unlock.mode", "ENVPIN_UNLOCK_MODE", "unlock-mode", "unlock:\n  mode: password\n", "keyfile", "password",
			func(s *Server) any { return s.Unlock.Mode }, "password", "keyfile", "password", "keyfile"},
		{"unlock.key_file", "ENVPIN_UNLOCK_KEY_FILE", "key-file", "unlock:\n  key_file: /k/a\n", "/k/b", "/k/c",
			func(s *Server) any { return filepath.ToSlash(s.Unlock.KeyFile) }, "/k/a", "/k/b", "/k/c", "<base>/master.key"},
		{"session.ui_idle_timeout", "ENVPIN_SESSION_UI_IDLE_TIMEOUT", "ui-idle-timeout", "session:\n  ui_idle_timeout: 1h\n", "30m", "5m",
			func(s *Server) any { return s.Session.UIIdleTimeout.D() }, time.Hour, 30 * time.Minute, 5 * time.Minute, 15 * time.Minute},
		{"session.default_token_ttl", "ENVPIN_SESSION_DEFAULT_TOKEN_TTL", "default-token-ttl", "session:\n  default_token_ttl: 24h\n", "48h", "0",
			func(s *Server) any { return s.Session.DefaultTokenTTL.D() }, 24 * time.Hour, 48 * time.Hour, time.Duration(0), time.Duration(0)},
		{"audit.retention_days", "ENVPIN_AUDIT_RETENTION_DAYS", "audit-retention-days", "audit:\n  retention_days: 10\n", "20", "30",
			func(s *Server) any { return s.Audit.RetentionDays }, 10, 20, 30, 90},
		{"mcp.enabled", "ENVPIN_MCP_ENABLED", "mcp", "mcp:\n  enabled: false\n", "true", "false",
			func(s *Server) any { return s.MCP.Enabled }, false, true, false, true},
		{"mcp.allow_run", "ENVPIN_MCP_ALLOW_RUN", "mcp-allow-run", "mcp:\n  allow_run: true\n", "false", "true",
			func(s *Server) any { return s.MCP.AllowRun }, true, false, true, false},
		{"mcp.run_allowlist", "ENVPIN_MCP_RUN_ALLOWLIST", "mcp-run-allowlist", "mcp:\n  run_allowlist: [make]\n", "go,npm", "git",
			func(s *Server) any { return s.MCP.RunAllowlist }, []string{"make"}, []string{"go", "npm"}, []string{"git"}, []string{}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			check := func(layer string, got, want any) {
				t.Helper()
				if !reflect.DeepEqual(got, want) {
					t.Errorf("%s: got %#v, want %#v", layer, got, want)
				}
			}
			isolate(t)
			// Valid baseline: bare-bones TLS so non-loopback test addresses never trip Validate.
			file := writeCfg(t, prelude+tc.fileYAML)
			// The setting's own fragment may redefine "tls:"; duplicate keys are invalid YAML, so
			// only prepend the prelude when the fragment does not start its own tls block.
			if strings.HasPrefix(tc.fileYAML, "tls:") {
				file = writeCfg(t, tc.fileYAML)
			}
			noFile := filepath.Join(t.TempDir(), "none.yaml")

			// default (no file contents: first run creates defaults)
			cfg, _, err := LoadServer(noFile, nil)
			if err != nil {
				t.Fatal(err)
			}
			def := tc.def
			if s, ok := def.(string); ok && strings.HasPrefix(s, "<base>") {
				def = filepath.ToSlash(BaseDir()) + strings.TrimPrefix(s, "<base>")
			}
			check("default", tc.get(cfg), def)

			// file > default
			cfg, _, err = LoadServer(file, newFS(t))
			if err != nil {
				t.Fatal(err)
			}
			check("file", tc.get(cfg), tc.wantFile)

			// env > file
			t.Setenv(tc.env, tc.envVal)
			cfg, _, err = LoadServer(file, newFS(t))
			if err != nil {
				t.Fatal(err)
			}
			check("env", tc.get(cfg), tc.wantEnv)

			// flag > env
			cfg, _, err = LoadServer(file, newFS(t, "--"+tc.flag+"="+tc.flagVal))
			if err != nil {
				t.Fatal(err)
			}
			check("flag", tc.get(cfg), tc.wantFlag)
		})
	}
}

func TestUnsetFlagDoesNotOverride(t *testing.T) {
	isolate(t)
	t.Setenv("ENVPIN_LISTEN_PORT", "9100")
	cfg, _, err := LoadServer(filepath.Join(t.TempDir(), "s.yaml"), newFS(t)) // flag default is 7700, not Changed
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Listen.Port != 9100 {
		t.Errorf("port = %d, want env 9100", cfg.Listen.Port)
	}
}

func TestConfigFlag(t *testing.T) {
	isolate(t)
	p := writeCfg(t, "listen:\n  port: 8123\n")
	cfg, _, err := LoadServer("", newFS(t, "--config", p))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Path != p || cfg.Listen.Port != 8123 {
		t.Errorf("got path=%q port=%d", cfg.Path, cfg.Listen.Port)
	}
}

func TestTildeExpansionInFile(t *testing.T) {
	home := isolate(t)
	p := writeCfg(t, "storage:\n  data_dir: ~/d\nunlock:\n  key_file: ~/k.key\n")
	cfg, _, err := LoadServer(p, nil)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Storage.DataDir != filepath.Join(home, "d") || cfg.Unlock.KeyFile != filepath.Join(home, "k.key") {
		t.Errorf("not expanded: %q %q", cfg.Storage.DataDir, cfg.Unlock.KeyFile)
	}
	t.Setenv("ENVPIN_STORAGE_DATA_DIR", "~/envdir")
	cfg, _, err = LoadServer(p, newFS(t, "--key-file", "~/flag.key"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Storage.DataDir != filepath.Join(home, "envdir") || cfg.Unlock.KeyFile != filepath.Join(home, "flag.key") {
		t.Errorf("env/flag not expanded: %q %q", cfg.Storage.DataDir, cfg.Unlock.KeyFile)
	}
}

func TestBadEnvAndFlag(t *testing.T) {
	tests := []struct {
		name    string
		env     map[string]string
		args    []string
		wantSub string
	}{
		{"port not number", map[string]string{"ENVPIN_LISTEN_PORT": "abc"}, nil, "ENVPIN_LISTEN_PORT"},
		{"bool", map[string]string{"ENVPIN_TLS_ENABLED": "maybe"}, nil, "ENVPIN_TLS_ENABLED"},
		{"duration env", map[string]string{"ENVPIN_SESSION_UI_IDLE_TIMEOUT": "soon"}, nil, "ENVPIN_SESSION_UI_IDLE_TIMEOUT"},
		{"duration flag", nil, []string{"--default-token-ttl=forever"}, "--default-token-ttl"},
		{"retention env", map[string]string{"ENVPIN_AUDIT_RETENTION_DAYS": "1.5"}, nil, "ENVPIN_AUDIT_RETENTION_DAYS"},
		{"mcp bool", map[string]string{"ENVPIN_MCP_ENABLED": "x"}, nil, "ENVPIN_MCP_ENABLED"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			isolate(t)
			for k, v := range tc.env {
				t.Setenv(k, v)
			}
			_, _, err := LoadServer(filepath.Join(t.TempDir(), "s.yaml"), newFS(t, tc.args...))
			if err == nil || !strings.Contains(err.Error(), tc.wantSub) {
				t.Errorf("err = %v, want mention of %q", err, tc.wantSub)
			}
		})
	}
}

func TestBadFile(t *testing.T) {
	isolate(t)
	for name, body := range map[string]string{
		"syntax":        "listen: [",
		"unknown key":   "listen:\n  prot: 1\n",
		"bad duration":  "session:\n  ui_idle_timeout: abc\n",
		"duration type": "session:\n  ui_idle_timeout: [1]\n",
	} {
		if _, _, err := LoadServer(writeCfg(t, body), nil); err == nil {
			t.Errorf("%s: expected error", name)
		}
	}
	// Empty file -> defaults.
	if _, _, err := LoadServer(writeCfg(t, ""), nil); err != nil {
		t.Errorf("empty file: %v", err)
	}
}

func TestDurationYAML(t *testing.T) {
	tests := []struct {
		in   string
		want time.Duration
	}{
		{"15m", 15 * time.Minute}, {"24h", 24 * time.Hour}, {"0", 0}, {"90s", 90 * time.Second}, {"1h30m", 90 * time.Minute}, {`""`, 0},
	}
	for _, tc := range tests {
		var d Duration
		if err := yaml.Unmarshal([]byte(tc.in), &d); err != nil {
			t.Errorf("%s: %v", tc.in, err)
			continue
		}
		if d.D() != tc.want {
			t.Errorf("%s = %v, want %v", tc.in, d.D(), tc.want)
		}
	}
	for _, d := range []time.Duration{0, 15 * time.Minute, 24 * time.Hour, 90 * time.Second, 90 * time.Minute, 36 * time.Hour} {
		out, err := yaml.Marshal(struct {
			D Duration `yaml:"d"`
		}{Duration(d)})
		if err != nil {
			t.Fatal(err)
		}
		var back struct {
			D Duration `yaml:"d"`
		}
		if err := yaml.Unmarshal(out, &back); err != nil || back.D.D() != d {
			t.Errorf("round trip %v: %q -> %v (%v)", d, out, back.D.D(), err)
		}
	}
	if s := Duration(15 * time.Minute).String(); s != "15m" {
		t.Errorf("String = %q", s)
	}
	if s := Duration(24 * time.Hour).String(); s != "24h" {
		t.Errorf("String = %q", s)
	}
}

func TestValidate(t *testing.T) {
	mod := func(f func(s *Server)) Server {
		s := DefaultServer()
		f(&s)
		return s
	}
	tests := []struct {
		name    string
		cfg     Server
		wantErr string // substring; "" = valid
		wantTLS bool
	}{
		{"defaults", DefaultServer(), "", false},
		{"localhost", mod(func(s *Server) { s.Listen.Address = "localhost" }), "", false},
		{"127.0.0.5", mod(func(s *Server) { s.Listen.Address = "127.0.0.5" }), "", false},
		{"ipv6 loopback", mod(func(s *Server) { s.Listen.Address = "::1" }), "", false},
		{"0.0.0.0 no tls", mod(func(s *Server) { s.Listen.Address = "0.0.0.0" }), "refusing to listen on 0.0.0.0", true},
		{"lan no tls", mod(func(s *Server) { s.Listen.Address = "192.168.1.10" }), "refusing to listen on 192.168.1.10", true},
		{"[::] no tls", mod(func(s *Server) { s.Listen.Address = "::" }), "refusing to listen on ::", true},
		{"0.0.0.0 tls", mod(func(s *Server) { s.Listen.Address = "0.0.0.0"; s.TLS.Enabled = true }), "", false},
		{"lan tls with cert", mod(func(s *Server) {
			s.Listen.Address = "10.0.0.5"
			s.TLS = TLS{Enabled: true, CertFile: "c", KeyFile: "k"}
		}), "", false},
		{"cert without key", mod(func(s *Server) { s.TLS = TLS{Enabled: true, CertFile: "c"} }), "tls.cert_file and tls.key_file", false},
		{"port 0", mod(func(s *Server) { s.Listen.Port = 0 }), "listen.port", false},
		{"port 65536", mod(func(s *Server) { s.Listen.Port = 65536 }), "listen.port", false},
		{"port 65535", mod(func(s *Server) { s.Listen.Port = 65535 }), "", false},
		{"empty address", mod(func(s *Server) { s.Listen.Address = "" }), "listen.address", false},
		{"hostname", mod(func(s *Server) { s.Listen.Address = "example.com" }), "listen.address", false},
		{"bad cidr", mod(func(s *Server) { s.Listen.AllowedCIDRs = []string{"10.0.0.0/8", "nope"} }), "allowed_cidrs", false},
		{"bare ip cidr", mod(func(s *Server) { s.Listen.AllowedCIDRs = []string{"10.0.0.1"} }), "allowed_cidrs", false},
		{"good cidrs", mod(func(s *Server) { s.Listen.AllowedCIDRs = []string{"10.0.0.0/8", "fd00::/8"} }), "", false},
		{"bad mode", mod(func(s *Server) { s.Unlock.Mode = "magic" }), "unlock.mode", false},
		{"keyfile no file", mod(func(s *Server) { s.Unlock.KeyFile = "" }), "unlock.key_file", false},
		{"password no file ok", mod(func(s *Server) { s.Unlock.Mode = "password"; s.Unlock.KeyFile = "" }), "", false},
		{"retention 0", mod(func(s *Server) { s.Audit.RetentionDays = 0 }), "retention_days", false},
		{"retention 1", mod(func(s *Server) { s.Audit.RetentionDays = 1 }), "", false},
		{"neg idle", mod(func(s *Server) { s.Session.UIIdleTimeout = -1 }), "ui_idle_timeout", false},
		{"neg ttl", mod(func(s *Server) { s.Session.DefaultTokenTTL = -5 }), "default_token_ttl", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.cfg.Validate()
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("err = %v, want containing %q", err, tc.wantErr)
			}
			if errors.Is(err, ErrTLSRequired) != tc.wantTLS {
				t.Errorf("errors.Is(ErrTLSRequired) = %v, want %v", !tc.wantTLS, tc.wantTLS)
			}
		})
	}
	// Exact message for the TLS rule.
	s := DefaultServer()
	s.Listen.Address = "0.0.0.0"
	want := "refusing to listen on 0.0.0.0: TLS is required when not bound to loopback (set tls.enabled: true; leave cert_file empty to auto-generate a self-signed certificate)"
	if err := s.Validate(); err == nil || err.Error() != want {
		t.Errorf("message = %v", err)
	}
}

func TestLoadServerRefusesPublicWithoutTLS(t *testing.T) {
	isolate(t)
	for _, addr := range []string{"0.0.0.0", "192.168.1.5", "::"} {
		t.Setenv("ENVPIN_LISTEN_ADDRESS", addr)
		_, _, err := LoadServer(filepath.Join(t.TempDir(), "s.yaml"), nil)
		if !errors.Is(err, ErrTLSRequired) {
			t.Errorf("%s: err = %v", addr, err)
		}
	}
	t.Setenv("ENVPIN_TLS_ENABLED", "true")
	if _, _, err := LoadServer(filepath.Join(t.TempDir(), "s.yaml"), nil); err != nil {
		t.Errorf("with TLS: %v", err)
	}
}

func TestIsLoopback(t *testing.T) {
	tests := map[string]bool{
		"127.0.0.1": true, "127.1.2.3": true, "::1": true, "[::1]": true, "localhost": true, "LOCALHOST": true,
		"0.0.0.0": false, "::": false, "10.0.0.1": false, "192.168.1.1": false, "": false, "example.com": false,
		"::ffff:127.0.0.1": true,
	}
	for in, want := range tests {
		if got := IsLoopback(in); got != want {
			t.Errorf("IsLoopback(%q) = %v, want %v", in, got, want)
		}
	}
}

func TestAddrAndCIDRs(t *testing.T) {
	s := DefaultServer()
	s.Listen.Address = "::1"
	s.Listen.Port = 8080
	if got := s.Addr(); got != "[::1]:8080" {
		t.Errorf("Addr = %q", got)
	}
	s.Listen.AllowedCIDRs = []string{"10.0.0.0/8", " 192.168.1.0/24 ", "bogus"}
	nets := s.ParsedCIDRs()
	if len(nets) != 2 || nets[0].String() != "10.0.0.0/8" || nets[1].String() != "192.168.1.0/24" {
		t.Errorf("ParsedCIDRs = %v", nets)
	}
}

func TestSaveServerRoundTrip(t *testing.T) {
	isolate(t)
	p := filepath.Join(t.TempDir(), "sub", "s.yaml")
	cfg, _, err := LoadServer(p, nil)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Unlock.Mode = UnlockPassword
	cfg.Session.DefaultTokenTTL = Duration(24 * time.Hour)
	cfg.Listen.AllowedCIDRs = []string{"10.0.0.0/8"}
	if err := SaveServer(cfg); err != nil {
		t.Fatal(err)
	}
	back, created, err := LoadServer(p, nil)
	if err != nil || created {
		t.Fatalf("reload: created=%v err=%v", created, err)
	}
	if !reflect.DeepEqual(cfg, back) {
		t.Errorf("round trip mismatch:\n%+v\n%+v", cfg, back)
	}
	if err := SaveServer(&Server{}); err == nil {
		t.Error("SaveServer with no path should fail")
	}
}
