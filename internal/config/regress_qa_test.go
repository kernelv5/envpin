package config

import (
	"errors"
	"net"
	"strings"
	"testing"
)

// Regression probes for the round-1 fixes (address normalisation, empty data_dir, YAML strictness).

func TestQAAddressForms(t *testing.T) {
	isolate(t)
	type tc struct {
		addr     string
		tls      bool
		wantErr  bool
		wantTLS  bool // error must be ErrTLSRequired
		wantAddr string
	}
	cases := []tc{
		{"[::1]", false, false, false, "[::1]:7700"},
		{" [::1] ", false, false, false, "[::1]:7700"},
		{"[ ::1 ]", false, false, false, "[::1]:7700"},
		{"  127.0.0.1\t", false, false, false, "127.0.0.1:7700"},
		{"[127.0.0.1]", false, false, false, "127.0.0.1:7700"},
		{"\tlocalhost ", false, false, false, "localhost:7700"},
		{"::1", false, false, false, "[::1]:7700"},
		{"[[::1]]", false, true, false, ""},
		{"[::1", false, true, false, ""},
		{"::1]", false, true, false, ""},
		{"[]", false, true, false, ""},
		{"[", false, true, false, ""},
		{"]", false, true, false, ""},
		{"[localhost]", false, false, false, "localhost:7700"},
		{"fe80::1%eth0", false, true, false, ""},
		{"[fe80::1%eth0]", true, true, false, ""},
		{"::1%lo", false, true, false, ""},
		{"fe80::1%25eth0", true, true, false, ""},
		{"[0.0.0.0]", false, true, true, ""},
		{" 0.0.0.0 ", false, true, true, ""},
		{"[::]", false, true, true, ""},
		{" :: ", false, true, true, ""},
		{"[::ffff:10.0.0.1]", false, true, true, ""},
		{"[0.0.0.0]", true, false, false, "0.0.0.0:7700"},
		{" 0.0.0.0 ", true, false, false, "0.0.0.0:7700"},
		{"[::]", true, false, false, "[::]:7700"},
		{"[2001:db8::1]", true, false, false, "[2001:db8::1]:7700"},
		{"127.0.0.1:7700", false, true, false, ""},
		{"[::1]:7700", false, true, false, ""},
		{"\u00a0127.0.0.1", false, false, false, "127.0.0.1:7700"}, // Go TrimSpace also trims NBSP; harmless
		{"127.0.0.1\n", false, false, false, "127.0.0.1:7700"},
	}
	for _, c := range cases {
		s := DefaultServer()
		s.Listen.Address = c.addr
		s.TLS.Enabled = c.tls
		err := s.Validate()
		if (err != nil) != c.wantErr {
			t.Errorf("%q tls=%v: err=%v wantErr=%v", c.addr, c.tls, err, c.wantErr)
			continue
		}
		if c.wantTLS && !errors.Is(err, ErrTLSRequired) {
			t.Errorf("%q: want ErrTLSRequired, got %v", c.addr, err)
		}
		if err == nil {
			got := s.Addr()
			if got != c.wantAddr {
				t.Errorf("%q: Addr()=%q want %q", c.addr, got, c.wantAddr)
			}
			// Addr must be accepted by the real resolver.
			if _, perr := net.ResolveTCPAddr("tcp", got); perr != nil {
				t.Errorf("%q: Addr()=%q not resolvable: %v", c.addr, got, perr)
			}
		}
	}
}

// Whatever Validate accepts, IsLoopback on the *normalised* address must agree with the TLS decision:
// no input may be accepted without TLS unless the listen host really is loopback.
func TestQANoTLSBypassViaNormalisation(t *testing.T) {
	isolate(t)
	inputs := []string{"[0.0.0.0]", " 0.0.0.0", "[ 0.0.0.0 ]", "[::]", "[ :: ]", "[10.0.0.1]", "\t192.168.0.1\n", "[fe80::1]", "[example.com]", "[localhost.evil.com]", "[127.0.0.1.evil]", "[[127.0.0.1]]", "[::ffff:8.8.8.8]", "[::2]", "[128.0.0.1]", "[1.1.1.1]"}
	for _, a := range inputs {
		s := DefaultServer()
		s.Listen.Address = a
		if err := s.Validate(); err == nil {
			t.Errorf("%q accepted without TLS (Addr=%q)", a, s.Addr())
		}
	}
	// through LoadServer (file / env / flag) the address stored is normalised and still guarded
	for _, a := range []string{"[0.0.0.0]", " 0.0.0.0 "} {
		if _, _, err := LoadServer(writeCfg(t, "listen:\n  address: \""+a+"\"\n"), nil); !errors.Is(err, ErrTLSRequired) {
			t.Errorf("file %q: %v", a, err)
		}
		if _, _, err := LoadServer("", newFS(t, "--address", a)); !errors.Is(err, ErrTLSRequired) {
			t.Errorf("flag %q: %v", a, err)
		}
	}
	t.Setenv("ENVPIN_LISTEN_ADDRESS", "[0.0.0.0]")
	if _, _, err := LoadServer("", nil); !errors.Is(err, ErrTLSRequired) {
		t.Errorf("env: %v", err)
	}
}

func TestQALoadNormalisesAddress(t *testing.T) {
	isolate(t)
	cfg, _, err := LoadServer(writeCfg(t, "listen:\n  address: \" [::1] \"\n"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Listen.Address != "::1" || cfg.Addr() != "[::1]:7700" {
		t.Errorf("address=%q Addr=%q", cfg.Listen.Address, cfg.Addr())
	}
	// Saved + reloaded stays stable.
	cfg.Path = writeCfg(t, "")
	if err := SaveServer(cfg); err != nil {
		t.Fatal(err)
	}
	again, _, err := LoadServer(cfg.Path, nil)
	if err != nil || again.Listen.Address != "::1" {
		t.Fatalf("%v %+v", err, again)
	}
}

func TestQAZoneIDs(t *testing.T) {
	isolate(t)
	for _, a := range []string{"fe80::1%eth0", "fe80::1%25eth0", "[fe80::1%eth0]", "::1%lo", "fe80::1%"} {
		for _, tls := range []bool{false, true} {
			s := DefaultServer()
			s.Listen.Address = a
			s.TLS.Enabled = tls
			err := s.Validate()
			if err == nil {
				t.Errorf("%q tls=%v accepted; Addr=%q", a, tls, s.Addr())
			} else if strings.TrimSpace(err.Error()) == "" {
				t.Errorf("empty error")
			}
		}
	}
	if IsLoopback("::1%lo") {
		t.Log("note: IsLoopback(\"::1%lo\") true")
	}
}

func TestQAEmptyDataDirVariants(t *testing.T) {
	isolate(t)
	for _, body := range []string{
		"storage:\n  data_dir: \"\"\n",
		"storage:\n  data_dir: \"   \"\n",
		"storage:\n  data_dir: \"\\t\"\n",
	} {
		if cfg, _, err := LoadServer(writeCfg(t, body), nil); err == nil {
			t.Errorf("%q accepted as %q", body, cfg.Storage.DataDir)
		}
	}
	// env empty is "unset" -> default; flag empty explicitly -> error
	if _, _, err := LoadServer("", newFS(t, "--data-dir=")); err == nil {
		t.Error("--data-dir= accepted")
	}
	t.Setenv("ENVPIN_STORAGE_DATA_DIR", "   ")
	if _, _, err := LoadServer("", nil); err == nil {
		t.Error("whitespace env data dir accepted")
	}
	t.Setenv("ENVPIN_STORAGE_DATA_DIR", "")
	// `data_dir:` (null) keeps the default (documented yaml behaviour) - must not become empty
	cfg, _, err := LoadServer(writeCfg(t, "storage:\n  data_dir:\n"), nil)
	if err != nil || cfg.Storage.DataDir == "" {
		t.Errorf("null data_dir: %v %q", err, cfg.Storage.DataDir)
	}
	// "~" alone expands to home, not empty
	cfg, _, err = LoadServer(writeCfg(t, "storage:\n  data_dir: ~\n"), nil)
	if err != nil || cfg.Storage.DataDir == "" {
		t.Errorf("~: %v %q", err, cfg.Storage.DataDir)
	}
}

func TestQAIntFieldsInYAML(t *testing.T) {
	isolate(t)
	ok := map[string]int{
		"listen:\n  port: 7700\n":          7700,
		"listen:\n  port: 0x1E14\n":        7700,
		"listen:\n  port: 0o17\n":          15,
		"listen:\n  port: +8000\n":         8000,
		"listen:\n  port: 7_700\n":         7700,
		"listen:\n  port: 8800 # c\n":      8800,
		"listen:\n  \"port\": 8801\n":      8801,
		"listen: {port: 8802}\n":           8802,
		"listen:\n  port:\n":               7700, // null keeps default
		"listen:\n  port: ~\n":             7700,
		"listen:\n  port: 8803.0e0\n":      -1, // see below: either accept as 8803 or reject; just must not be a wrong number
		"x: &a 8804\nlisten:\n  port: 1\n": -2,
	}
	for body, want := range ok {
		cfg, _, err := LoadServer(writeCfg(t, body), nil)
		switch want {
		case -1, -2:
			if err == nil && want == -1 && cfg.Listen.Port != 8803 {
				t.Errorf("%q => %d", body, cfg.Listen.Port)
			}
			continue
		}
		if err != nil || cfg.Listen.Port != want {
			t.Errorf("%q => %v, %v", body, cfg, err)
		}
	}
	// Must be rejected with a readable message (not panic, not silently truncated)
	bad := []string{
		"listen:\n  port: \"7700\"\n", // quoted numeric string
		"listen:\n  port: '7700'\n",
		"listen:\n  port: 77.5\n",
		"listen:\n  port: 7700.0\n",
		"listen:\n  port: 1e3\n",
		"listen:\n  port: .inf\n",
		"listen:\n  port: .nan\n",
		"listen:\n  port: true\n",
		"listen:\n  port: [7700]\n",
		"listen:\n  port: {a: 1}\n",
		"listen:\n  port: 99999999999999999999\n",
		"listen:\n  port: -1\n",
		"audit:\n  retention_days: 90.5\n",
		"audit:\n  retention_days: \"90\"\n",
		"audit:\n  retention_days: ninety\n",
	}
	for _, b := range bad {
		cfg, _, err := LoadServer(writeCfg(t, b), nil)
		if err == nil {
			t.Errorf("%q accepted: port=%d retention=%d", b, cfg.Listen.Port, cfg.Audit.RetentionDays)
		} else if strings.TrimSpace(err.Error()) == "" {
			t.Errorf("empty error for %q", b)
		}
	}
	// the error for the quoted string should be understandable and point at the setting
	_, _, err := LoadServer(writeCfg(t, "listen:\n  port: \"7700\"\n"), nil)
	if err == nil || !(strings.Contains(err.Error(), "port") || strings.Contains(err.Error(), "line 2")) {
		t.Errorf("quoted port error unhelpful: %v", err)
	}
	// aliases and anchors must not make checkIntFields panic
	for _, b := range []string{"a: &p 7700\nlisten:\n  port: *p\n", "listen: &l {port: 8000}\naudit: {retention_days: 5}\n", "listen: *x\n", "? [a]\n: b\n", "- 1\n- 2\n", "5\n", "listen: null\n"} {
		func() {
			defer func() {
				if r := recover(); r != nil {
					t.Errorf("panic on %q: %v", b, r)
				}
			}()
			_, _, _ = LoadServer(writeCfg(t, b), nil)
		}()
	}
}

func TestQAMultiDocument(t *testing.T) {
	isolate(t)
	bad := []string{
		"listen: {port: 1}\n---\nlisten: {port: 2}\n",
		"---\nlisten: {port: 1}\n---\n",
		"listen: {port: 1}\n---\n{}\n",
		"listen: {port: 1}\n...\n---\nfoo: bar\n",
		"---\n---\n",
	}
	for _, b := range bad {
		if cfg, _, err := LoadServer(writeCfg(t, b), nil); err == nil {
			t.Logf("accepted multi-doc %q -> port %d", b, cfg.Listen.Port)
			if strings.Count(b, "---") >= 2 && strings.Contains(b, "port: 2") {
				t.Errorf("second document ignored: %q", b)
			}
		}
	}
	// single-document forms must still load
	for _, b := range []string{"---\nlisten: {port: 9001}\n", "listen: {port: 9001}\n...\n", "# c\n---\nlisten: {port: 9001}\n", "listen: {port: 9001}\n---\n# trailing comment only\n"} {
		if cfg, _, err := LoadServer(writeCfg(t, b), nil); err != nil || cfg.Listen.Port != 9001 {
			t.Logf("single-doc form %q: err=%v", b, err)
		}
	}
	// a file with a UTF-8 BOM and CRLF line endings (Windows editors) must load
	cfg, _, err := LoadServer(writeCfg(t, "\xef\xbb\xbflisten:\r\n  port: 9002\r\n"), nil)
	if err != nil || cfg.Listen.Port != 9002 {
		t.Errorf("BOM+CRLF file: %v", err)
	}
	cfg, _, err = LoadServer(writeCfg(t, "listen:\r\n  port: 9003\r\n"), nil)
	if err != nil || cfg.Listen.Port != 9003 {
		t.Errorf("CRLF file: %v", err)
	}
}
