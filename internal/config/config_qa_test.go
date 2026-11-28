package config

import (
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"
)

// ---------- first run / defaults ----------

func TestQAFirstRunDefaultsMatchSpec(t *testing.T) {
	home := isolate(t)
	cfgPath := filepath.Join(home, "fresh", "sub", "envpin-server.yaml")
	cfg, created, err := LoadServer(cfgPath, nil)
	if err != nil || !created {
		t.Fatalf("err=%v created=%v", err, created)
	}
	base := BaseDir()
	if runtime.GOOS == "windows" {
		if base != filepath.Join(home, "AppData", "Roaming", "envpin") {
			t.Fatalf("windows base %q", base)
		}
	} else if base != filepath.Join(home, ".envpin") {
		t.Fatalf("unix base %q", base)
	}
	want := Server{
		Listen:  Listen{Address: "127.0.0.1", Port: 7700, AllowedCIDRs: []string{}},
		TLS:     TLS{},
		Storage: Storage{DataDir: filepath.Join(base, "data")},
		Unlock:  Unlock{Mode: "keyfile", KeyFile: filepath.Join(base, "master.key")},
		Session: Session{UIIdleTimeout: Duration(15 * time.Minute), DefaultTokenTTL: 0},
		Audit:   Audit{RetentionDays: 90},
		MCP:     MCP{Enabled: true, AllowRun: false, RunAllowlist: []string{}},
		Path:    cfgPath,
	}
	if !reflect.DeepEqual(*cfg, want) {
		t.Fatalf("got  %+v\nwant %+v", *cfg, want)
	}
	// generated file loads again identically and is not "created" the second time.
	cfg2, created2, err := LoadServer(cfgPath, nil)
	if err != nil || created2 {
		t.Fatalf("second load err=%v created=%v", err, created2)
	}
	if !reflect.DeepEqual(*cfg2, want) {
		t.Fatalf("round trip differs: %+v", *cfg2)
	}
	b, _ := os.ReadFile(cfgPath)
	txt := string(b)
	for _, s := range []string{"address: 127.0.0.1", "port: 7700", "allowed_cidrs: []", "enabled: false", "mode: keyfile", "ui_idle_timeout: 15m", "default_token_ttl: 0", "retention_days: 90", "allow_run: false", "run_allowlist: []"} {
		if !strings.Contains(txt, s) {
			t.Errorf("generated file lacks %q:\n%s", s, txt)
		}
	}
}

func TestQAFirstRunViaDefaultServerPathEnv(t *testing.T) {
	home := isolate(t)
	p := filepath.Join(home, "viaenv.yaml")
	t.Setenv("ENVPIN_CONFIG", p)
	if DefaultServerPath() != p {
		t.Fatalf("DefaultServerPath=%q", DefaultServerPath())
	}
	cfg, created, err := LoadServer("", nil)
	if err != nil || !created || cfg.Path != p {
		t.Fatalf("err=%v created=%v path=%q", err, created, cfg.Path)
	}
	if _, err := os.Stat(p); err != nil {
		t.Fatal(err)
	}
}

func TestQAFirstRunDefaultPathWithoutEnv(t *testing.T) {
	home := isolate(t)
	os.Unsetenv("ENVPIN_CONFIG")
	want := filepath.Join(BaseDir(), "envpin-server.yaml")
	if DefaultServerPath() != want {
		t.Fatalf("got %q want %q", DefaultServerPath(), want)
	}
	if !strings.HasPrefix(want, home) {
		t.Fatalf("default path escaped the temp home: %q", want)
	}
}

func TestQAFirstRunHostilePathChars(t *testing.T) {
	home := isolate(t)
	// Home with quote, hash, colon, unicode – the generated yaml must still round-trip.
	weird := filepath.Join(home, "o'brien # x ü")
	t.Setenv("HOME", weird)
	t.Setenv("USERPROFILE", weird)
	t.Setenv("APPDATA", filepath.Join(weird, "AppData", "Roaming"))
	p := filepath.Join(home, "w.yaml")
	cfg, _, err := LoadServer(p, nil)
	if err != nil {
		t.Fatal(err)
	}
	cfg2, created, err := LoadServer(p, nil)
	if err != nil || created {
		t.Fatalf("reload: %v created=%v", err, created)
	}
	if cfg2.Storage.DataDir != cfg.Storage.DataDir || !strings.Contains(cfg2.Storage.DataDir, "o'brien # x ü") {
		t.Fatalf("data dir mangled: %q vs %q", cfg2.Storage.DataDir, cfg.Storage.DataDir)
	}
}

// ---------- precedence for every setting ----------

type precCase struct {
	name       string
	env, flag  string
	fileYAML   string // fragment
	envV, flgV string
	get        func(*Server) any
	wantFile   any
	wantEnv    any
	wantFlag   any
}

func TestQAPrecedenceEveryFlag(t *testing.T) {
	cases := []precCase{
		{name: "address", env: "ENVPIN_LISTEN_ADDRESS", flag: "address", fileYAML: "listen:\n  address: 127.0.0.2\n", envV: "127.0.0.3", flgV: "127.0.0.4",
			get: func(s *Server) any { return s.Listen.Address }, wantFile: "127.0.0.2", wantEnv: "127.0.0.3", wantFlag: "127.0.0.4"},
		{name: "port", env: "ENVPIN_LISTEN_PORT", flag: "port", fileYAML: "listen:\n  port: 8001\n", envV: "8002", flgV: "8003",
			get: func(s *Server) any { return s.Listen.Port }, wantFile: 8001, wantEnv: 8002, wantFlag: 8003},
		{name: "allowed_cidrs", env: "ENVPIN_LISTEN_ALLOWED_CIDRS", flag: "allowed-cidrs", fileYAML: "listen:\n  allowed_cidrs: [\"10.0.0.0/8\"]\n", envV: "192.168.0.0/16, 172.16.0.0/12", flgV: "1.2.3.0/24,5.6.0.0/16",
			get: func(s *Server) any { return s.Listen.AllowedCIDRs }, wantFile: []string{"10.0.0.0/8"}, wantEnv: []string{"192.168.0.0/16", "172.16.0.0/12"}, wantFlag: []string{"1.2.3.0/24", "5.6.0.0/16"}},
		{name: "tls", env: "ENVPIN_TLS_ENABLED", flag: "tls", fileYAML: "tls:\n  enabled: false\n", envV: "true", flgV: "false",
			get: func(s *Server) any { return s.TLS.Enabled }, wantFile: false, wantEnv: true, wantFlag: false},
		{name: "tls_cert", env: "ENVPIN_TLS_CERT_FILE", flag: "tls-cert", fileYAML: "tls:\n  cert_file: /f/c\n  key_file: /f/k\n", envV: "/e/c", flgV: "/g/c",
			get: func(s *Server) any { return s.TLS.CertFile }, wantFile: "/f/c", wantEnv: "/e/c", wantFlag: "/g/c"},
		{name: "tls_key", env: "ENVPIN_TLS_KEY_FILE", flag: "tls-key", fileYAML: "tls:\n  cert_file: /f/c\n  key_file: /f/k\n", envV: "/e/k", flgV: "/g/k",
			get: func(s *Server) any { return s.TLS.KeyFile }, wantFile: "/f/k", wantEnv: "/e/k", wantFlag: "/g/k"},
		{name: "data_dir", env: "ENVPIN_STORAGE_DATA_DIR", flag: "data-dir", fileYAML: "storage:\n  data_dir: /f/d\n", envV: "/e/d", flgV: "/g/d",
			get: func(s *Server) any { return s.Storage.DataDir }, wantFile: "/f/d", wantEnv: "/e/d", wantFlag: "/g/d"},
		{name: "unlock_mode", env: "ENVPIN_UNLOCK_MODE", flag: "unlock-mode", fileYAML: "unlock:\n  mode: keyfile\n", envV: "password", flgV: "keyfile",
			get: func(s *Server) any { return s.Unlock.Mode }, wantFile: "keyfile", wantEnv: "password", wantFlag: "keyfile"},
		{name: "key_file", env: "ENVPIN_UNLOCK_KEY_FILE", flag: "key-file", fileYAML: "unlock:\n  key_file: /f/mk\n", envV: "/e/mk", flgV: "/g/mk",
			get: func(s *Server) any { return s.Unlock.KeyFile }, wantFile: "/f/mk", wantEnv: "/e/mk", wantFlag: "/g/mk"},
		{name: "ui_idle_timeout", env: "ENVPIN_SESSION_UI_IDLE_TIMEOUT", flag: "ui-idle-timeout", fileYAML: "session:\n  ui_idle_timeout: 5m\n", envV: "7m", flgV: "9m",
			get: func(s *Server) any { return s.Session.UIIdleTimeout.D() }, wantFile: 5 * time.Minute, wantEnv: 7 * time.Minute, wantFlag: 9 * time.Minute},
		{name: "default_token_ttl", env: "ENVPIN_SESSION_DEFAULT_TOKEN_TTL", flag: "default-token-ttl", fileYAML: "session:\n  default_token_ttl: 24h\n", envV: "48h", flgV: "0",
			get: func(s *Server) any { return s.Session.DefaultTokenTTL.D() }, wantFile: 24 * time.Hour, wantEnv: 48 * time.Hour, wantFlag: time.Duration(0)},
		{name: "retention", env: "ENVPIN_AUDIT_RETENTION_DAYS", flag: "audit-retention-days", fileYAML: "audit:\n  retention_days: 30\n", envV: "31", flgV: "32",
			get: func(s *Server) any { return s.Audit.RetentionDays }, wantFile: 30, wantEnv: 31, wantFlag: 32},
		{name: "mcp", env: "ENVPIN_MCP_ENABLED", flag: "mcp", fileYAML: "mcp:\n  enabled: true\n", envV: "false", flgV: "true",
			get: func(s *Server) any { return s.MCP.Enabled }, wantFile: true, wantEnv: false, wantFlag: true},
		{name: "mcp_allow_run", env: "ENVPIN_MCP_ALLOW_RUN", flag: "mcp-allow-run", fileYAML: "mcp:\n  allow_run: false\n", envV: "true", flgV: "false",
			get: func(s *Server) any { return s.MCP.AllowRun }, wantFile: false, wantEnv: true, wantFlag: false},
		{name: "mcp_run_allowlist", env: "ENVPIN_MCP_RUN_ALLOWLIST", flag: "mcp-run-allowlist", fileYAML: "mcp:\n  run_allowlist: [ls]\n", envV: "git, make", flgV: "npm,go",
			get: func(s *Server) any { return s.MCP.RunAllowlist }, wantFile: []string{"ls"}, wantEnv: []string{"git", "make"}, wantFlag: []string{"npm", "go"}},
	}
	// make sure we covered every registered setting
	covered := map[string]bool{}
	for _, c := range cases {
		covered[c.env] = true
	}
	for _, st := range settings {
		if !covered[st.env] {
			t.Errorf("QA matrix does not cover %s", st.env)
		}
	}
	for _, c := range cases {
		c := c
		t.Run(c.name, func(t *testing.T) {
			isolate(t)
			p := writeCfg(t, c.fileYAML)
			// file only
			cfg, _, err := LoadServer(p, newFS(t))
			if err != nil {
				t.Fatal(err)
			}
			if got := c.get(cfg); !reflect.DeepEqual(got, c.wantFile) {
				t.Errorf("file: got %#v want %#v", got, c.wantFile)
			}
			// env > file
			t.Setenv(c.env, c.envV)
			cfg, _, err = LoadServer(p, newFS(t))
			if err != nil {
				t.Fatal(err)
			}
			if got := c.get(cfg); !reflect.DeepEqual(got, c.wantEnv) {
				t.Errorf("env: got %#v want %#v", got, c.wantEnv)
			}
			// flag > env > file
			cfg, _, err = LoadServer(p, newFS(t, "--"+c.flag+"="+c.flgV))
			if err != nil {
				t.Fatal(err)
			}
			if got := c.get(cfg); !reflect.DeepEqual(got, c.wantFlag) {
				t.Errorf("flag: got %#v want %#v", got, c.wantFlag)
			}
			// flag > default (no file value, no env)
			os.Unsetenv(c.env)
			args := []string{"--" + c.flag + "=" + c.flgV}
			switch c.flag {
			case "tls-cert":
				args = append(args, "--tls-key=/g/k")
			case "tls-key":
				args = append(args, "--tls-cert=/g/c")
			}
			cfg, _, err = LoadServer(filepath.Join(t.TempDir(), "none.yaml"), newFS(t, args...))
			if err != nil {
				t.Fatal(err)
			}
			if got := c.get(cfg); !reflect.DeepEqual(got, c.wantFlag) {
				t.Errorf("flag vs default: got %#v want %#v", got, c.wantFlag)
			}
		})
	}
}

func TestQAPrecedenceSpecExamples(t *testing.T) {
	isolate(t)
	p := writeCfg(t, "listen:\n  port: 9000\n")
	t.Setenv("ENVPIN_LISTEN_PORT", "8000")
	cfg, _, err := LoadServer(p, newFS(t, "--port", "8800"))
	if err != nil || cfg.Listen.Port != 8800 {
		t.Fatalf("flag --port 8800: %v %+v", err, cfg)
	}
	cfg, _, err = LoadServer(p, newFS(t))
	if err != nil || cfg.Listen.Port != 8000 {
		t.Fatalf("env: %v", err)
	}
	// flag explicitly set to the default value must still beat env/file
	cfg, _, err = LoadServer(p, newFS(t, "--port", "7700"))
	if err != nil || cfg.Listen.Port != 7700 {
		t.Fatalf("flag equal to default should win: %v port=%d", err, cfg.Listen.Port)
	}
	// explicit empty flag clears a file value
	p2 := writeCfg(t, "tls:\n  cert_file: /a\n  key_file: /b\n")
	cfg, _, err = LoadServer(p2, newFS(t, "--tls-cert=", "--tls-key="))
	if err != nil || cfg.TLS.CertFile != "" || cfg.TLS.KeyFile != "" {
		t.Fatalf("empty flag should clear: %v %+v", err, cfg.TLS)
	}
	// explicit empty list flag clears file value
	p3 := writeCfg(t, "listen:\n  allowed_cidrs: [\"10.0.0.0/8\"]\n")
	cfg, _, err = LoadServer(p3, newFS(t, "--allowed-cidrs="))
	if err != nil || len(cfg.Listen.AllowedCIDRs) != 0 {
		t.Fatalf("empty cidr flag should clear: %v %+v", err, cfg.Listen.AllowedCIDRs)
	}
}

func TestQAFlagBeatsEnvForSecurityRelevantRefusal(t *testing.T) {
	isolate(t)
	// env says safe TLS-on non-loopback, flag turns TLS off => must refuse.
	t.Setenv("ENVPIN_LISTEN_ADDRESS", "0.0.0.0")
	t.Setenv("ENVPIN_TLS_ENABLED", "true")
	if _, _, err := LoadServer("", newFS(t)); err != nil {
		t.Fatalf("env tls on should be OK: %v", err)
	}
	_, _, err := LoadServer("", newFS(t, "--tls=false"))
	if !errors.Is(err, ErrTLSRequired) {
		t.Fatalf("want ErrTLSRequired, got %v", err)
	}
}

// ---------- parsing ----------

func TestQATildeExpansionEveryPath(t *testing.T) {
	home := isolate(t)
	p := writeCfg(t, "storage:\n  data_dir: ~/d\nunlock:\n  key_file: ~/k\ntls:\n  cert_file: ~/c\n  key_file: ~/tk\n")
	cfg, _, err := LoadServer(p, nil)
	if err != nil {
		t.Fatal(err)
	}
	for name, got := range map[string]string{"data": cfg.Storage.DataDir, "key": cfg.Unlock.KeyFile, "cert": cfg.TLS.CertFile, "tlskey": cfg.TLS.KeyFile} {
		// "~/" or "~\\", not any "~": Windows short paths (RUNNER~1) contain one.
		if !strings.HasPrefix(got, home) || strings.HasPrefix(got, "~") || strings.Contains(got, "~/") || strings.Contains(got, `~\`) {
			t.Errorf("%s not expanded: %q", name, got)
		}
	}
	// env and flag values expand too
	t.Setenv("ENVPIN_STORAGE_DATA_DIR", "~/envd")
	cfg, _, _ = LoadServer(p, newFS(t, "--key-file", "~/flagk"))
	if cfg.Storage.DataDir != filepath.Join(home, "envd") || cfg.Unlock.KeyFile != filepath.Join(home, "flagk") {
		t.Errorf("env/flag not expanded: %q %q", cfg.Storage.DataDir, cfg.Unlock.KeyFile)
	}
	// ~user form and mid-string ~ must be left alone
	for _, in := range []string{"~bob/x", "/a/~/b", "a~", "~~"} {
		if got := ExpandHome(in); got != in {
			t.Errorf("ExpandHome(%q)=%q, want unchanged", in, got)
		}
	}
	if got := ExpandHome(`~\x`); got != filepath.Join(home, "x") {
		t.Errorf("backslash form: %q", got)
	}
	// ENVPIN_CONFIG with ~
	t.Setenv("ENVPIN_CONFIG", "~/cfgdir/s.yaml")
	if DefaultServerPath() != filepath.Join(home, "cfgdir", "s.yaml") {
		t.Errorf("ENVPIN_CONFIG ~ not expanded: %q", DefaultServerPath())
	}
}

func TestQADurationParsing(t *testing.T) {
	good := map[string]time.Duration{"15m": 15 * time.Minute, "0": 0, "": 0, "24h": 24 * time.Hour, "90s": 90 * time.Second, "1h30m": 90 * time.Minute, " 5m ": 5 * time.Minute}
	for in, want := range good {
		d, err := ParseDuration(in)
		if err != nil || d.D() != want {
			t.Errorf("%q => %v,%v", in, d, err)
		}
	}
	// "0s" / "0m" are valid via time.ParseDuration
	for _, in := range []string{"0s", "0m"} {
		if d, err := ParseDuration(in); err != nil || d != 0 {
			t.Errorf("%q => %v,%v", in, d, err)
		}
	}
	for _, in := range []string{"abc", "15", "1d", "5 m", "m5", "1e3s", "--5m", "9999999999999h"} {
		if _, err := ParseDuration(in); err == nil {
			t.Errorf("%q should be rejected", in)
		}
	}
	// String() round trips
	for _, d := range []time.Duration{0, time.Second, 15 * time.Minute, 24 * time.Hour, 90 * time.Minute, 36*time.Hour + 5*time.Second} {
		got, err := ParseDuration(Duration(d).String())
		if err != nil || got.D() != d {
			t.Errorf("round trip %v via %q => %v %v", d, Duration(d).String(), got, err)
		}
	}
}

func TestQADurationInFile(t *testing.T) {
	isolate(t)
	for _, body := range []string{
		"session:\n  ui_idle_timeout: 900\n",    // bare number
		"session:\n  ui_idle_timeout: [1]\n",    // sequence
		"session:\n  ui_idle_timeout: {a: 1}\n", // mapping
		"session:\n  ui_idle_timeout: banana\n", // junk
		"session:\n  ui_idle_timeout: -5m\n",    // negative
		"session:\n  default_token_ttl: -1h\n",  // negative
		"session:\n  default_token_ttl: 1d\n",   // unsupported unit
	} {
		if cfg, _, err := LoadServer(writeCfg(t, body), nil); err == nil {
			t.Errorf("expected error for %q, got %+v", body, cfg.Session)
		}
	}
	cfg, _, err := LoadServer(writeCfg(t, "session:\n  ui_idle_timeout: \"30s\"\n  default_token_ttl: 0\n"), nil)
	if err != nil || cfg.Session.UIIdleTimeout.D() != 30*time.Second {
		t.Fatalf("%v %+v", err, cfg)
	}
}

func TestQACIDRParsing(t *testing.T) {
	isolate(t)
	good := []string{"10.0.0.0/8", "192.168.1.0/24", "127.0.0.1/32", "::1/128", "fd00::/8", "0.0.0.0/0"}
	cfg := DefaultServer()
	cfg.Listen.AllowedCIDRs = good
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	if n := len(cfg.ParsedCIDRs()); n != len(good) {
		t.Fatalf("parsed %d of %d", n, len(good))
	}
	// a host address inside a /24 is normalised by ParseCIDR; make sure containment works
	cfg.Listen.AllowedCIDRs = []string{"192.168.1.77/24"}
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	nets := cfg.ParsedCIDRs()
	if len(nets) != 1 || !nets[0].Contains(parseIP(t, "192.168.1.5")) || nets[0].Contains(parseIP(t, "192.168.2.5")) {
		t.Fatalf("containment wrong: %v", nets)
	}
	for _, bad := range []string{"10.0.0.0", "10.0.0.0/33", "10.0.0.0/-1", "::/129", "garbage", "", " ", "10.0.0.0/8/8", "10.0.0/8", "300.0.0.0/8", "10.0.0.0/abc", "*", "10.0.0.0-10.0.0.255"} {
		c := DefaultServer()
		c.Listen.AllowedCIDRs = []string{"10.0.0.0/8", bad}
		if err := c.Validate(); err == nil {
			t.Errorf("Validate accepted bad CIDR %q", bad)
		}
	}
	// bad CIDR via env / flag / file surfaces at load
	t.Setenv("ENVPIN_LISTEN_ALLOWED_CIDRS", "10.0.0.0/8,nope")
	if _, _, err := LoadServer("", nil); err == nil {
		t.Error("env bad CIDR accepted")
	}
	os.Unsetenv("ENVPIN_LISTEN_ALLOWED_CIDRS")
	if _, _, err := LoadServer("", newFS(t, "--allowed-cidrs", "1.1.1.1/99")); err == nil {
		t.Error("flag bad CIDR accepted")
	}
	if _, _, err := LoadServer(writeCfg(t, "listen:\n  allowed_cidrs: [\"x\"]\n"), nil); err == nil {
		t.Error("file bad CIDR accepted")
	}
	// scalar instead of list in file
	if _, _, err := LoadServer(writeCfg(t, "listen:\n  allowed_cidrs: 10.0.0.0/8\n"), nil); err == nil {
		t.Error("scalar allowed_cidrs accepted")
	}
	// error message must not be empty and should mention the setting
	c := DefaultServer()
	c.Listen.AllowedCIDRs = []string{"zzz"}
	if err := c.Validate(); err == nil || !strings.Contains(err.Error(), "allowed_cidrs") {
		t.Errorf("unhelpful error: %v", err)
	}
	// env list with blanks / trailing comma
	t.Setenv("ENVPIN_LISTEN_ALLOWED_CIDRS", " 10.0.0.0/8 , ,192.168.0.0/16,")
	l, _, err := LoadServer("", nil)
	if err != nil || !reflect.DeepEqual(l.Listen.AllowedCIDRs, []string{"10.0.0.0/8", "192.168.0.0/16"}) {
		t.Fatalf("%v %v", err, l)
	}
}

func parseIP(t *testing.T, s string) (ip net.IP) {
	t.Helper()
	ip = net.ParseIP(s)
	if ip == nil {
		t.Fatalf("bad ip %s", s)
	}
	return
}

// ---------- validation ----------

func TestQAMalformedYAML(t *testing.T) {
	isolate(t)
	bodies := map[string]string{
		"tab indent":      "listen:\n\taddress: 127.0.0.1\n",
		"unclosed":        "listen: {address: \"127.0.0.1\n",
		"binary":          "\x00\x01\x02\xff\xfe",
		"unknown key":     "listen:\n  hostname_typo: 127.0.0.1\n",
		"unknown section": "bogus: 1\n",
		"port string":     "listen:\n  port: eighty\n",
		"bool junk":       "tls:\n  enabled: maybe-not\n",
		"list for scalar": "listen:\n  address: [1,2]\n",
		"scalar for map":  "listen: 5\n",
		"dup key":         "listen:\n  port: 1\n  port: 2\n",
	}
	for name, b := range bodies {
		if cfg, _, err := LoadServer(writeCfg(t, b), nil); err == nil {
			t.Errorf("%s: accepted malformed YAML: %+v", name, cfg)
		} else if strings.Contains(err.Error(), "panic") {
			t.Errorf("%s: %v", name, err)
		}
	}
	// benign: empty file, comment only -> defaults
	for _, b := range []string{"", "# nothing\n", "---\n"} {
		cfg, created, err := LoadServer(writeCfg(t, b), nil)
		if err != nil || created {
			t.Errorf("%q: err=%v created=%v", b, err, created)
			continue
		}
		if cfg.Listen.Port != 7700 || cfg.Listen.Address != "127.0.0.1" {
			t.Errorf("%q: defaults not applied: %+v", b, cfg.Listen)
		}
	}
	// partial file keeps defaults for the rest
	cfg, _, err := LoadServer(writeCfg(t, "listen:\n  port: 9999\n"), nil)
	if err != nil || cfg.Listen.Address != "127.0.0.1" || cfg.Audit.RetentionDays != 90 || !cfg.MCP.Enabled {
		t.Fatalf("partial file lost defaults: %v %+v", err, cfg)
	}
	// unreadable path: a directory
	if _, _, err := LoadServer(t.TempDir(), nil); err == nil {
		t.Error("directory as config accepted")
	}
}

func TestQAErrorsDoNotLeakNothingSensitiveButNameTheSetting(t *testing.T) {
	isolate(t)
	t.Setenv("ENVPIN_LISTEN_PORT", "notanumber")
	_, _, err := LoadServer("", nil)
	if err == nil || !strings.Contains(err.Error(), "ENVPIN_LISTEN_PORT") {
		t.Fatalf("env error should name var: %v", err)
	}
	os.Unsetenv("ENVPIN_LISTEN_PORT")
	_, _, err = LoadServer("", newFS(t, "--audit-retention-days", "0"))
	if err == nil || !strings.Contains(err.Error(), "retention") {
		t.Fatalf("%v", err)
	}
}

func TestQAPortRange(t *testing.T) {
	isolate(t)
	for _, p := range []int{-1, 0, 65536, 99999, 1 << 31} {
		c := DefaultServer()
		c.Listen.Port = p
		if c.Validate() == nil {
			t.Errorf("port %d accepted", p)
		}
	}
	for _, p := range []int{1, 80, 7700, 65535} {
		c := DefaultServer()
		c.Listen.Port = p
		if err := c.Validate(); err != nil {
			t.Errorf("port %d rejected: %v", p, err)
		}
	}
	for _, v := range []string{"0", "65536", "-5", "1e3", "80.5", "0x50", "99999999999999999999", " "} {
		t.Setenv("ENVPIN_LISTEN_PORT", v)
		if cfg, _, err := LoadServer("", nil); err == nil {
			t.Errorf("env port %q accepted: %d", v, cfg.Listen.Port)
		}
	}
	os.Unsetenv("ENVPIN_LISTEN_PORT")
	if _, _, err := LoadServer("", newFS(t, "--port", "70000")); err == nil {
		t.Error("flag port 70000 accepted")
	}
	if _, _, err := LoadServer(writeCfg(t, "listen:\n  port: 0\n"), nil); err == nil {
		t.Error("file port 0 accepted")
	}
}

func TestQAValidateTLSRule(t *testing.T) {
	isolate(t)
	nonLoop := []string{"0.0.0.0", "::", "[::]", "192.168.1.10", "10.1.2.3", "8.8.8.8", "fe80::1", "2001:db8::1", "example.com", "myhost", "0:0:0:0:0:0:0:0", "::ffff:10.0.0.1"}
	for _, a := range nonLoop {
		c := DefaultServer()
		c.Listen.Address = a
		err := c.Validate()
		if err == nil {
			t.Errorf("%q without TLS accepted", a)
			continue
		}
		// pure IP forms must produce ErrTLSRequired specifically
		if net.ParseIP(strings.Trim(a, "[]")) != nil && !errors.Is(err, ErrTLSRequired) {
			t.Errorf("%q: want ErrTLSRequired, got %v", a, err)
		}
	}
	// with TLS enabled, IPs are fine
	for _, a := range []string{"0.0.0.0", "::", "192.168.1.10", "fe80::1"} {
		c := DefaultServer()
		c.Listen.Address = a
		c.TLS.Enabled = true
		if err := c.Validate(); err != nil {
			t.Errorf("%q with TLS rejected: %v", a, err)
		}
	}
	// loopback OK without TLS
	for _, a := range []string{"127.0.0.1", "127.0.0.2", "127.255.255.254", "::1", "[::1]", "localhost", "LOCALHOST", "0:0:0:0:0:0:0:1", "::ffff:127.0.0.1", "0000:0000:0000:0000:0000:0000:0000:0001"} {
		c := DefaultServer()
		c.Listen.Address = a
		if err := c.Validate(); err != nil {
			t.Errorf("loopback %q rejected: %v", a, err)
		}
		if !IsLoopback(a) {
			t.Errorf("IsLoopback(%q)=false", a)
		}
	}
	// tricky NON-loopback that must not be mistaken for loopback
	for _, a := range []string{"128.0.0.1", "127.0.0.1.evil.com", "localhost.evil.com", "localhost6x", "1270.0.0.1", "::2", "::1:1", "0.0.0.0", "", " ", "127.0.0.1/8", "127.0.0.1 ", "evil\x00localhost"} {
		if a == "127.0.0.1 " {
			continue // whitespace-trimmed on purpose; covered below
		}
		if IsLoopback(a) {
			t.Errorf("IsLoopback(%q)=true", a)
		}
		c := DefaultServer()
		c.Listen.Address = a
		if c.Validate() == nil {
			t.Errorf("Validate accepted %q without TLS", a)
		}
	}
	// via file / env / flag
	if _, _, err := LoadServer(writeCfg(t, "listen:\n  address: 0.0.0.0\n"), nil); !errors.Is(err, ErrTLSRequired) {
		t.Errorf("file 0.0.0.0: %v", err)
	}
	if _, _, err := LoadServer(writeCfg(t, "listen:\n  address: \"::\"\n"), nil); !errors.Is(err, ErrTLSRequired) {
		t.Errorf("file ::: %v", err)
	}
	t.Setenv("ENVPIN_LISTEN_ADDRESS", "192.168.1.5")
	if _, _, err := LoadServer("", nil); !errors.Is(err, ErrTLSRequired) {
		t.Errorf("env LAN IP: %v", err)
	}
	os.Unsetenv("ENVPIN_LISTEN_ADDRESS")
	if _, _, err := LoadServer("", newFS(t, "--address", "0.0.0.0")); !errors.Is(err, ErrTLSRequired) {
		t.Errorf("flag: %v", err)
	}
	if _, _, err := LoadServer("", newFS(t, "--address", "0.0.0.0", "--tls")); err != nil {
		t.Errorf("flag + tls: %v", err)
	}
}

// BUG candidate: Validate accepts "[::1]" (brackets) but Addr() then yields "[[::1]]:7700",
// which net.Listen rejects, so the server could not start.
func TestQAAddrBracketedIPv6(t *testing.T) {
	isolate(t)
	c := DefaultServer()
	c.Listen.Address = "[::1]"
	if err := c.Validate(); err != nil {
		t.Skipf("Validate rejects brackets (acceptable): %v", err)
	}
	a := c.Addr()
	if strings.Contains(a, "[[") {
		t.Errorf("Validate accepted %q but Addr()=%q is malformed", c.Listen.Address, a)
	}
	c.Listen.Address = "::1"
	if c.Addr() != "[::1]:7700" {
		t.Errorf("Addr()=%q", c.Addr())
	}
	c.Listen.Address = "0.0.0.0"
	c.Listen.Port = 8800
	if c.Addr() != "0.0.0.0:8800" {
		t.Errorf("Addr()=%q", c.Addr())
	}
}

// BUG candidate: whitespace around the address passes Validate but is not trimmed for Addr().
func TestQAAddrWhitespace(t *testing.T) {
	isolate(t)
	c := DefaultServer()
	c.Listen.Address = " 127.0.0.1 "
	if err := c.Validate(); err != nil {
		return
	}
	if strings.Contains(c.Addr(), " ") {
		t.Errorf("Validate accepted padded address, Addr()=%q is not listenable", c.Addr())
	}
}

func TestQAOtherValidation(t *testing.T) {
	isolate(t)
	mut := map[string]func(*Server){
		"mode bogus":     func(s *Server) { s.Unlock.Mode = "bogus" },
		"mode empty":     func(s *Server) { s.Unlock.Mode = "" },
		"mode case":      func(s *Server) { s.Unlock.Mode = "Keyfile" },
		"keyfile empty":  func(s *Server) { s.Unlock.KeyFile = "" },
		"retention 0":    func(s *Server) { s.Audit.RetentionDays = 0 },
		"retention -1":   func(s *Server) { s.Audit.RetentionDays = -1 },
		"cert w/o key":   func(s *Server) { s.TLS.CertFile = "/c" },
		"key w/o cert":   func(s *Server) { s.TLS.KeyFile = "/k" },
		"neg idle":       func(s *Server) { s.Session.UIIdleTimeout = -1 },
		"empty address":  func(s *Server) { s.Listen.Address = "" },
		"zone id":        func(s *Server) { s.Listen.Address = "fe80::1%eth0" },
		"address w/port": func(s *Server) { s.Listen.Address = "127.0.0.1:7700" },
		"url address":    func(s *Server) { s.Listen.Address = "http://127.0.0.1" },
	}
	for n, m := range mut {
		c := DefaultServer()
		m(&c)
		if c.Validate() == nil {
			t.Errorf("%s accepted", n)
		}
	}
	// password mode needs no key file
	c := DefaultServer()
	c.Unlock.Mode = "password"
	c.Unlock.KeyFile = ""
	if err := c.Validate(); err != nil {
		t.Errorf("password mode: %v", err)
	}
	// large retention ok
	c = DefaultServer()
	c.Audit.RetentionDays = 36500
	if err := c.Validate(); err != nil {
		t.Error(err)
	}
}

// data_dir "" is not validated: store would open ./envpin.db relative to cwd.
func TestQAEmptyDataDir(t *testing.T) {
	isolate(t)
	cfg, _, err := LoadServer(writeCfg(t, "storage:\n  data_dir: \"\"\n"), nil)
	if err == nil && cfg.Storage.DataDir == "" {
		t.Errorf("empty storage.data_dir accepted; server would store data relative to the cwd")
	}
}

func TestQABoolEnvForms(t *testing.T) {
	isolate(t)
	for v, want := range map[string]bool{"true": true, "TRUE": true, "1": true, "t": true, "false": false, "0": false, "False": false} {
		t.Setenv("ENVPIN_MCP_ALLOW_RUN", v)
		cfg, _, err := LoadServer("", nil)
		if err != nil || cfg.MCP.AllowRun != want {
			t.Errorf("%q => %v %v", v, cfg, err)
		}
	}
	for _, v := range []string{"yes", "on", "enabled", "2"} {
		t.Setenv("ENVPIN_MCP_ALLOW_RUN", v)
		if _, _, err := LoadServer("", nil); err == nil {
			t.Errorf("%q accepted as bool (ambiguous)", v)
		}
	}
	// hostile string env (quotes, $, backtick, newline, unicode) must not crash
	t.Setenv("ENVPIN_MCP_ALLOW_RUN", "tr\"ue$`\n\u00fc")
	if _, _, err := LoadServer("", nil); err == nil {
		t.Error("hostile bool accepted")
	}
}

func TestQAEnvEmptyIsIgnored(t *testing.T) {
	isolate(t)
	p := writeCfg(t, "listen:\n  port: 9100\n")
	t.Setenv("ENVPIN_LISTEN_PORT", "")
	cfg, _, err := LoadServer(p, nil)
	if err != nil || cfg.Listen.Port != 9100 {
		t.Fatalf("empty env should fall through to file: %v %+v", err, cfg)
	}
}

func TestQAHostileStringValuesRoundTrip(t *testing.T) {
	home := isolate(t)
	cfg := DefaultServer()
	cfg.Path = filepath.Join(home, "rt.yaml")
	cfg.Storage.DataDir = "/data/with 'quote' \"dq\" $HOME `bt` #hash: colon\nnewline ü"
	cfg.MCP.RunAllowlist = []string{"a b", "c,d", "e'f", "$(x)", "ü"}
	cfg.Listen.AllowedCIDRs = []string{"10.0.0.0/8"}
	cfg.Session.DefaultTokenTTL = Duration(24 * time.Hour)
	if err := SaveServer(&cfg); err != nil {
		t.Fatal(err)
	}
	got, _, err := LoadServer(cfg.Path, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got.Storage.DataDir != cfg.Storage.DataDir {
		t.Errorf("data dir: %q != %q", got.Storage.DataDir, cfg.Storage.DataDir)
	}
	if !reflect.DeepEqual(got.MCP.RunAllowlist, cfg.MCP.RunAllowlist) {
		t.Errorf("allowlist %v != %v", got.MCP.RunAllowlist, cfg.MCP.RunAllowlist)
	}
	if got.Session.DefaultTokenTTL != cfg.Session.DefaultTokenTTL {
		t.Errorf("ttl %v", got.Session.DefaultTokenTTL)
	}
	if got.Path != cfg.Path {
		t.Errorf("path %q", got.Path)
	}
}

func TestQASaveServerErrors(t *testing.T) {
	if err := SaveServer(nil); err == nil {
		t.Error("nil accepted")
	}
	if err := SaveServer(&Server{}); err == nil {
		t.Error("no path accepted")
	}
}

func TestQAServerConfigFilePermissions(t *testing.T) {
	home := isolate(t)
	p := filepath.Join(home, "sec", "envpin-server.yaml")
	if _, _, err := LoadServer(p, nil); err != nil {
		t.Fatal(err)
	}
	assertOwnerOnly(t, p)
}

// ---------- client ----------

func TestQAClientPermissionsOwnerOnly(t *testing.T) {
	home := isolate(t)
	p := filepath.Join(home, "cdir", "config.yaml")
	t.Setenv("ENVPIN_CLIENT_CONFIG", p)
	c, err := LoadClient()
	if err != nil {
		t.Fatal(err)
	}
	c.Server, c.Token, c.Workspace = "http://10.0.0.5:7700", "epk_SECRET_TOKEN_VALUE", "prod"
	if err := c.Save(); err != nil {
		t.Fatal(err)
	}
	assertOwnerOnly(t, p)
	// Overwrite a pre-existing world-readable file: must become owner-only.
	if runtime.GOOS != "windows" {
		if err := os.Chmod(p, 0o644); err != nil {
			t.Fatal(err)
		}
		if err := c.Save(); err != nil {
			t.Fatal(err)
		}
		assertOwnerOnly(t, p)
	}
	// Pre-existing loose file created by someone else with 0644 content: Save must tighten it.
	p2 := filepath.Join(home, "loose.yaml")
	if err := os.WriteFile(p2, []byte("server: http://x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ENVPIN_CLIENT_CONFIG", p2)
	c2, err := LoadClient()
	if err != nil {
		t.Fatal(err)
	}
	c2.Token = "epk_tok"
	if err := c2.Save(); err != nil {
		t.Fatal(err)
	}
	assertOwnerOnly(t, p2)
}

func assertOwnerOnly(t *testing.T, p string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		out, err := exec.Command("icacls", p).CombinedOutput()
		if err != nil {
			t.Fatalf("icacls: %v %s", err, out)
		}
		s := string(out)
		for _, bad := range []string{"Everyone", "BUILTIN\\Users", "Authenticated Users", "NT AUTHORITY\\Authenticated"} {
			if strings.Contains(s, bad) {
				t.Errorf("%s grants %s:\n%s", p, bad, s)
			}
		}
		// inherited ACEs would show (I) flag
		if strings.Contains(s, "(I)") {
			t.Errorf("%s still inherits ACEs:\n%s", p, s)
		}
		me := os.Getenv("USERNAME")
		if me != "" && !strings.Contains(strings.ToLower(s), strings.ToLower(me)) {
			t.Errorf("current user %q not in ACL:\n%s", me, s)
		}
		return
	}
	st, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	if m := st.Mode().Perm(); m != 0o600 {
		t.Errorf("%s mode %o, want 600", p, m)
	}
}

func TestQAClientEnvNeverLeaksIntoFile(t *testing.T) {
	home := isolate(t)
	p := filepath.Join(home, "c.yaml")
	t.Setenv("ENVPIN_CLIENT_CONFIG", p)
	c, _ := LoadClient()
	c.Server, c.Workspace = "http://file:1", "fromfile"
	if err := c.Save(); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ENVPIN_TOKEN", "epk_ENVSECRET")
	t.Setenv("ENVPIN_SERVER", "http://env-server:9")
	t.Setenv("ENVPIN_WORKSPACE", "envws")
	c2, err := LoadClient()
	if err != nil {
		t.Fatal(err)
	}
	if c2.Token != "" || c2.Server != "http://file:1" || c2.Workspace != "fromfile" {
		t.Fatalf("LoadClient applied env: %+v", c2)
	}
	r := c2.Resolve()
	if r.Token != "epk_ENVSECRET" || r.Server != "http://env-server:9" || r.Workspace != "envws" || !r.TokenFromEnv || !r.ServerFromEnv || !r.WorkspaceFromEnv {
		t.Fatalf("Resolve: %+v", r)
	}
	// Resolve must not mutate c2
	if c2.Token != "" || c2.Server != "http://file:1" {
		t.Fatalf("Resolve mutated client: %+v", c2)
	}
	// A realistic flow: load, Resolve, change something, Save.
	c2.Workspace = "newws"
	if err := c2.Save(); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(p)
	for _, leak := range []string{"ENVSECRET", "env-server", "envws"} {
		if strings.Contains(string(b), leak) {
			t.Errorf("env value %q leaked to file:\n%s", leak, b)
		}
	}
	// and a fresh client with only env set and empty file
	p3 := filepath.Join(home, "empty.yaml")
	t.Setenv("ENVPIN_CLIENT_CONFIG", p3)
	c3, _ := LoadClient()
	_ = c3.Save()
	b, _ = os.ReadFile(p3)
	if strings.Contains(string(b), "ENVSECRET") {
		t.Errorf("leak into fresh file: %s", b)
	}
}

func TestQAResolvePrecedenceAndDefaults(t *testing.T) {
	isolate(t)
	c := &Client{Server: "http://file:1/", Token: "filetok", Workspace: "fw", ClipboardClear: Duration(5 * time.Second)}
	r := c.Resolve()
	if r.Server != "http://file:1" || r.Token != "filetok" || r.Workspace != "fw" || r.ClipboardClear != 5*time.Second || r.ServerFromEnv || r.TokenFromEnv || r.WorkspaceFromEnv {
		t.Fatalf("%+v", r)
	}
	t.Setenv("ENVPIN_SERVER", "https://env///")
	if got := c.Resolve().Server; got != "https://env" {
		t.Errorf("trailing slashes: %q", got)
	}
	r = (&Client{}).Resolve()
	if r.Server != "http://127.0.0.1:7700" && r.Server != "https://env" {
		t.Errorf("%q", r.Server)
	}
	os.Unsetenv("ENVPIN_SERVER")
	r = (&Client{}).Resolve()
	if r.Server != "http://127.0.0.1:7700" || r.Workspace != "default" || r.ClipboardClear != 20*time.Second || r.Token != "" {
		t.Fatalf("defaults %+v", r)
	}
	// negative clipboard falls back to default
	r = (&Client{ClipboardClear: Duration(-time.Second)}).Resolve()
	if r.ClipboardClear != 20*time.Second {
		t.Errorf("negative clipboard: %v", r.ClipboardClear)
	}
	// empty-string env vars are ignored
	t.Setenv("ENVPIN_TOKEN", "")
	r = (&Client{Token: "ft"}).Resolve()
	if r.Token != "ft" || r.TokenFromEnv {
		t.Errorf("%+v", r)
	}
}

func TestQAClientPathEnvAndDefault(t *testing.T) {
	home := isolate(t)
	os.Unsetenv("ENVPIN_CLIENT_CONFIG")
	if got := ClientPath(); got != filepath.Join(home, ".envpin", "config.yaml") {
		t.Errorf("default ClientPath %q", got)
	}
	t.Setenv("ENVPIN_CLIENT_CONFIG", "~/x/y.yaml")
	if got := ClientPath(); got != filepath.Join(home, "x", "y.yaml") {
		t.Errorf("ClientPath ~: %q", got)
	}
}

func TestQAClientBadFiles(t *testing.T) {
	home := isolate(t)
	p := filepath.Join(home, "bad.yaml")
	t.Setenv("ENVPIN_CLIENT_CONFIG", p)
	for _, body := range []string{"server: [1,2]\n", "{{{", "\x00\xff", "clipboard_clear: banana\n", "token: [a]\n"} {
		_ = os.WriteFile(p, []byte(body), 0o600)
		if c, err := LoadClient(); err == nil {
			t.Errorf("accepted %q: %+v", body, c)
		}
	}
	// error must not echo the token value from a malformed file
	_ = os.WriteFile(p, []byte("token: epk_LEAKME\nserver: [1,2]\n"), 0o600)
	if _, err := LoadClient(); err == nil {
		t.Error("expected error")
	} else if strings.Contains(err.Error(), "epk_LEAKME") {
		t.Errorf("token leaked in error: %v", err)
	}
	// empty / comment-only file OK
	_ = os.WriteFile(p, []byte("# hi\n"), 0o600)
	if _, err := LoadClient(); err != nil {
		t.Errorf("comment-only: %v", err)
	}
	// directory instead of file
	t.Setenv("ENVPIN_CLIENT_CONFIG", home)
	if _, err := LoadClient(); err == nil {
		t.Error("dir accepted")
	}
}

func TestQAClientHostileValuesRoundTrip(t *testing.T) {
	home := isolate(t)
	p := filepath.Join(home, "h.yaml")
	t.Setenv("ENVPIN_CLIENT_CONFIG", p)
	c := &Client{Server: "http://h:1", Token: "e\"t'k_$`\\\n#: ü ", Workspace: "w s", TLSFingerprint: "ab:cd", ClipboardClear: Duration(45 * time.Second)}
	if err := c.Save(); err != nil {
		t.Fatal(err)
	}
	g, err := LoadClient()
	if err != nil {
		t.Fatal(err)
	}
	if g.Token != c.Token || g.Workspace != c.Workspace || g.TLSFingerprint != c.TLSFingerprint || g.ClipboardClear != c.ClipboardClear {
		t.Errorf("round trip: %+v vs %+v", g, c)
	}
}

func TestQAClientSaveIsAtomicNoTempLeft(t *testing.T) {
	home := isolate(t)
	dir := filepath.Join(home, "atomic")
	p := filepath.Join(dir, "config.yaml")
	t.Setenv("ENVPIN_CLIENT_CONFIG", p)
	c, _ := LoadClient()
	c.Token = "a"
	for i := 0; i < 5; i++ {
		if err := c.Save(); err != nil {
			t.Fatal(err)
		}
	}
	ents, _ := os.ReadDir(dir)
	if len(ents) != 1 {
		var names []string
		for _, e := range ents {
			names = append(names, e.Name())
		}
		t.Errorf("leftover files: %v", names)
	}
}

func TestQAClientSaveToUnwritable(t *testing.T) {
	home := isolate(t)
	// parent is a regular file -> error, no panic
	f := filepath.Join(home, "afile")
	_ = os.WriteFile(f, []byte("x"), 0o600)
	t.Setenv("ENVPIN_CLIENT_CONFIG", filepath.Join(f, "config.yaml"))
	c := &Client{Token: "t"}
	if err := c.Save(); err == nil {
		t.Error("save under a file succeeded")
	}
}

// Server config loading must never print/return clear secrets: server config has none,
// but env ENVPIN_TOKEN must not influence LoadServer or its file.
func TestQAServerIgnoresClientEnv(t *testing.T) {
	home := isolate(t)
	t.Setenv("ENVPIN_TOKEN", "epk_SHOULD_NOT_APPEAR")
	p := filepath.Join(home, "s.yaml")
	if _, _, err := LoadServer(p, nil); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(p)
	if strings.Contains(string(b), "SHOULD_NOT_APPEAR") {
		t.Error("token leaked into server file")
	}
}
