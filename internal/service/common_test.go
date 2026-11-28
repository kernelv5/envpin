package service

import (
	"encoding/xml"
	"os"
	"path"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kernelv5/envpin/internal/config"
)

func TestSystemdQuote(t *testing.T) {
	tests := []struct {
		in   string
		exec bool
		want string
	}{
		{"/usr/bin/ep", true, "/usr/bin/ep"},
		{"", true, `""`},
		{"/home/a b/ep", true, `"/home/a b/ep"`},
		{"/home/tab\there/x", true, "\"/home/tab\there/x\""},
		{`/srv/a"b`, true, `"/srv/a\"b"`},
		{`/srv/a'b`, true, `"/srv/a'b"`},
		{`/srv/a\b`, true, `"/srv/a\\b"`},
		{"/srv/100%/x", true, "/srv/100%%/x"},
		{"/srv/$HOME/x", true, "/srv/$$HOME/x"},
		{"/srv/$HOME/x", false, "/srv/$HOME/x"},
		{"/srv/a;b", true, `"/srv/a;b"`},
		{"/srv/a&b", true, "/srv/a&b"},
		{"/srv/Ünï cödé/日本", true, `"/srv/Ünï cödé/日本"`},
		{"/srv/Ünïcödé/日本", true, "/srv/Ünïcödé/日本"},
		{"/a b/100%", false, `"/a b/100%%"`},
	}
	for _, tc := range tests {
		if got := systemdQuote(tc.in, tc.exec); got != tc.want {
			t.Errorf("systemdQuote(%q, %v) = %q, want %q", tc.in, tc.exec, got, tc.want)
		}
	}
}

func testPlan() *Plan {
	return &Plan{
		Exe:        "/opt/my tools/ep",
		ConfigPath: "/home/al ice/.envpin/envpin-server.yaml",
		DataDir:    "/home/al ice/.envpin/data",
		KeyFile:    "/home/al ice/.envpin/master.key",
		UnlockMode: config.UnlockKeyfile,
	}
}

func TestRenderSystemdUnitUser(t *testing.T) {
	u := RenderSystemdUnit(testPlan(), false, "")
	for _, want := range []string{
		"[Unit]\n", "[Service]\n", "[Install]\n",
		`ExecStart="/opt/my tools/ep" server --config "/home/al ice/.envpin/envpin-server.yaml"` + "\n",
		"Restart=on-failure\n", "NoNewPrivileges=true\n", "PrivateTmp=true\n",
		"WantedBy=default.target\n",
	} {
		if !strings.Contains(u, want) {
			t.Errorf("user unit lacks %q:\n%s", want, u)
		}
	}
	for _, bad := range []string{"User=", "ProtectSystem", "ProtectHome", "ReadWritePaths", "network-online", "EnvironmentFile"} {
		if strings.Contains(u, bad) {
			t.Errorf("user unit must not contain %q:\n%s", bad, u)
		}
	}
}

func TestRenderSystemdUnitSystem(t *testing.T) {
	p := testPlan()
	p.ExtraArgs = []string{"--data-dir", p.DataDir}
	u := RenderSystemdUnit(p, true, "al ice")
	for _, want := range []string{
		`ExecStart="/opt/my tools/ep" server --config "/home/al ice/.envpin/envpin-server.yaml" --data-dir "/home/al ice/.envpin/data"` + "\n",
		"User=al ice\n",
		"ProtectSystem=strict\n", "ProtectHome=read-only\n",
		`ReadWritePaths="/home/al ice/.envpin/data" "/home/al ice/.envpin"` + "\n",
		"WantedBy=multi-user.target\n", "After=network-online.target\n",
	} {
		if !strings.Contains(u, want) {
			t.Errorf("system unit lacks %q:\n%s", want, u)
		}
	}
	// Config dir == data dir: listed once.
	p.DataDir = path.Dir(p.ConfigPath)
	u = RenderSystemdUnit(p, true, "x")
	if strings.Count(u, `/home/al ice/.envpin"`) != 1 {
		t.Errorf("duplicate ReadWritePaths entry:\n%s", u)
	}
}

func TestRenderSystemdUnitPasswordHint(t *testing.T) {
	p := testPlan()
	p.UnlockMode = config.UnlockPassword
	u := RenderSystemdUnit(p, false, "")
	if !strings.Contains(u, "#EnvironmentFile=") || strings.Contains(u, "\nEnvironmentFile=") {
		t.Errorf("password mode should only hint at EnvironmentFile (commented):\n%s", u)
	}
}

func TestRenderLaunchdPlist(t *testing.T) {
	p := &Plan{
		Exe:        `/Applications/Env & <Tool>/ep`,
		ConfigPath: `/Users/jörg/My "Vault"/cfg.yaml`,
		DataDir:    "/Users/jörg/data",
		UnlockMode: config.UnlockKeyfile,
		ExtraArgs:  []string{"--data-dir", "/Users/jörg/data&more"},
	}
	home := "/Users/jörg & co"
	s := RenderLaunchdPlist(p, home)
	if strings.Contains(s, "Env & <Tool>") || strings.Contains(s, "jörg & co") {
		t.Errorf("unescaped XML special characters:\n%s", s)
	}
	// Parse it back as XML and check the values survive.
	dec := xml.NewDecoder(strings.NewReader(s))
	dec.Strict = true
	var strs []string
	var inString bool
	for {
		tok, err := dec.Token()
		if err != nil {
			if err.Error() == "EOF" {
				break
			}
			t.Fatalf("plist is not well-formed XML: %v\n%s", err, s)
		}
		switch e := tok.(type) {
		case xml.StartElement:
			inString = e.Name.Local == "string" || e.Name.Local == "key"
		case xml.EndElement:
			inString = false
		case xml.CharData:
			if inString {
				strs = append(strs, string(e))
			}
		}
	}
	joined := strings.Join(strs, "\x00")
	for _, want := range []string{
		"Label\x00dev.envpin.server",
		"ProgramArguments\x00" + p.Exe + "\x00server\x00--config\x00" + p.ConfigPath + "\x00--data-dir\x00/Users/jörg/data&more",
		"StandardOutPath\x00" + path.Join(home, "Library", "Logs", "envpin", "envpin.out.log"),
		"StandardErrorPath\x00" + path.Join(home, "Library", "Logs", "envpin", "envpin.err.log"),
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("plist lacks %q; strings: %q", want, strs)
		}
	}
	for _, want := range []string{"<key>RunAtLoad</key>\n\t<true/>", "<key>KeepAlive</key>\n\t<true/>"} {
		if !strings.Contains(s, want) {
			t.Errorf("plist lacks %q", want)
		}
	}
}

func TestLaunchdPaths(t *testing.T) {
	if got, want := LaunchdPlistPath("/Users/a"), path.Join("/Users/a", "Library", "LaunchAgents", "dev.envpin.server.plist"); got != want {
		t.Errorf("plist path %q, want %q", got, want)
	}
}

func TestEscapeWinArg(t *testing.T) {
	tests := []struct{ in, want string }{
		{"", `""`},
		{`C:\envpin\ep.exe`, `C:\envpin\ep.exe`},
		{`C:\Program Files\envpin\ep.exe`, `"C:\Program Files\envpin\ep.exe"`},
		{`C:\Users\a b\cfg.yaml`, `"C:\Users\a b\cfg.yaml"`},
		{`C:\dir with space\`, `"C:\dir with space\\"`},
		{`a"b`, `a\"b`},
		{`a b"c`, `"a b\"c"`},
		{`C:\x\"y`, `C:\x\\\"y`},
		{`C:\Users\jörg & co\x.yaml`, `"C:\Users\jörg & co\x.yaml"`},
	}
	for _, tc := range tests {
		if got := escapeWinArg(tc.in); got != tc.want {
			t.Errorf("escapeWinArg(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestWindowsCommandLine(t *testing.T) {
	got := WindowsCommandLine(`C:\Program Files\envpin\ep.exe`, []string{"server", "--config", `C:\Users\a b\envpin-server.yaml`})
	want := `"C:\Program Files\envpin\ep.exe" server --config "C:\Users\a b\envpin-server.yaml"`
	if got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestPrepare(t *testing.T) {
	dir := t.TempDir()
	abs := func(p string) string { return filepath.Join(dir, p) }
	for _, k := range []string{"ENVPIN_STORAGE_DATA_DIR", "ENVPIN_UNLOCK_KEY_FILE", "ENVPIN_LISTEN_PORT", "ENVPIN_MCP_ENABLED"} {
		t.Setenv(k, "")
	}

	tests := []struct {
		name     string
		yaml     string // config file content; "" = no file
		mode     string
		env      map[string]string
		wantArgs []string
		wantNote string
	}{
		{
			name:     "absolute paths in file: only --config",
			yaml:     "storage:\n  data_dir: " + yamlQ(abs("data")) + "\nunlock:\n  key_file: " + yamlQ(abs("k.key")) + "\n",
			mode:     "keyfile",
			wantArgs: []string{"server", "--config", abs("cfg.yaml")},
		},
		{
			name:     "no file yet: it will be created with absolute defaults",
			mode:     "keyfile",
			wantArgs: []string{"server", "--config", abs("cfg.yaml")},
		},
		{
			name:     "file without storage/unlock paths: defaults are pinned",
			yaml:     "listen:\n  port: 7700\n",
			mode:     "keyfile",
			wantArgs: []string{"server", "--config", abs("cfg.yaml"), "--data-dir", abs("data"), "--key-file", abs("k.key")},
			wantNote: "passed to the service",
		},
		{
			name:     "relative data_dir pinned, key_file absolute",
			yaml:     "storage:\n  data_dir: rel/data\nunlock:\n  key_file: " + yamlQ(abs("k.key")) + "\n",
			mode:     "keyfile",
			wantArgs: []string{"server", "--config", abs("cfg.yaml"), "--data-dir", abs("data")},
		},
		{
			name:     "password mode: no key-file flag",
			yaml:     "storage:\n  data_dir: " + yamlQ(abs("data")) + "\nunlock:\n  mode: password\n",
			mode:     "password",
			wantArgs: []string{"server", "--config", abs("cfg.yaml")},
		},
		{
			name:     "env var pins the value and others are reported",
			yaml:     "storage:\n  data_dir: " + yamlQ(abs("data")) + "\nunlock:\n  key_file: " + yamlQ(abs("k.key")) + "\n",
			mode:     "keyfile",
			env:      map[string]string{"ENVPIN_STORAGE_DATA_DIR": abs("data"), "ENVPIN_LISTEN_PORT": "9999"},
			wantArgs: []string{"server", "--config", abs("cfg.yaml"), "--data-dir", abs("data")},
			wantNote: "ENVPIN_LISTEN_PORT",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cfgPath := abs("cfg.yaml")
			os.Remove(cfgPath)
			if tc.yaml != "" {
				writeFile(t, cfgPath, tc.yaml)
			}
			for k, v := range tc.env {
				t.Setenv(k, v)
			}
			cfg := config.DefaultServer()
			cfg.Path = cfgPath
			cfg.Storage.DataDir = abs("data")
			cfg.Unlock.KeyFile = abs("k.key")
			cfg.Unlock.Mode = tc.mode
			p, err := Prepare(Options{Cfg: &cfg, Exe: abs("ep")})
			if err != nil {
				t.Fatal(err)
			}
			if got := strings.Join(p.Args(), "|"); got != strings.Join(tc.wantArgs, "|") {
				t.Errorf("args = %q, want %q", p.Args(), tc.wantArgs)
			}
			if tc.wantNote != "" && !strings.Contains(strings.Join(p.Notes, "\n"), tc.wantNote) {
				t.Errorf("notes %q lack %q", p.Notes, tc.wantNote)
			}
		})
	}
}

func yamlQ(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }

func TestPrepareMakesPathsAbsoluteAndRejectsControlChars(t *testing.T) {
	cfg := config.DefaultServer()
	cfg.Path = "rel-config.yaml"
	cfg.Storage.DataDir = "rel-data"
	cfg.Unlock.KeyFile = "rel.key"
	p, err := Prepare(Options{Cfg: &cfg, Exe: "bin/ep"})
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range []string{p.ConfigPath, p.DataDir, p.KeyFile, p.Exe} {
		_ = v
	}
	if !filepath.IsAbs(p.ConfigPath) || !filepath.IsAbs(p.DataDir) || !filepath.IsAbs(p.KeyFile) {
		t.Errorf("paths not absolute: %+v", p)
	}

	cfg.Storage.DataDir = "bad\ndir"
	if _, err := Prepare(Options{Cfg: &cfg, Exe: "/bin/ep"}); err == nil || !strings.Contains(err.Error(), "control character") {
		t.Errorf("control character in a path should be rejected, got %v", err)
	}
	if _, err := Prepare(Options{}); err == nil {
		t.Error("nil config should be rejected")
	}
}

func TestResolveExeAbsolute(t *testing.T) {
	old := executable
	defer func() { executable = old }()
	dir := t.TempDir()
	real := filepath.Join(dir, "real-envpin")
	writeFile(t, real, "x")
	executable = func() (string, error) { return real, nil }
	got, err := resolveExe()
	if err != nil {
		t.Fatal(err)
	}
	want, _ := filepath.EvalSymlinks(real)
	if got != want {
		t.Errorf("resolveExe = %q, want %q", got, want)
	}
}
