package cli

import (
	"errors"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kernelv5/envpin/internal/client"
	"github.com/kernelv5/envpin/internal/config"
	"github.com/kernelv5/envpin/internal/wire"
	"github.com/spf13/cobra"
)

// ---- QA round 1 fixes ----

func TestConfigureNeverAutoReplacesPinnedCert(t *testing.T) {
	f := newT09API()
	srv := httptest.NewTLSServer(f.handler())
	defer srv.Close()
	h, p := t09HostPort(t, srv.URL)
	fp := client.Fingerprint(srv.Certificate().Raw)
	stale := strings.Repeat("ab", 32) // what was pinned before: the server cert "changed"

	pinStale := func(t *testing.T) string {
		cfg := t09Env(t, srv.URL, t09Token)
		c := t09LoadCfg(t, cfg)
		c.TLSFingerprint = stale
		if err := c.Save(); err != nil {
			t.Fatal(err)
		}
		return cfg
	}
	unchanged := func(t *testing.T, cfg string) {
		t.Helper()
		got := t09LoadCfg(t, cfg)
		if got.TLSFingerprint != stale || got.Server != srv.URL || got.Token != t09Token {
			t.Errorf("config was modified: %+v", got)
		}
	}
	setTTY := func(t *testing.T, v bool) {
		old := stdinIsTTY
		stdinIsTTY = func(*cobra.Command) bool { return v }
		t.Cleanup(func() { stdinIsTTY = old })
	}

	t.Run("--yes is refused", func(t *testing.T) {
		cfg := pinStale(t)
		_, errs, err := t09Run(t, "", "configure", "--host", h, "--port", p, "--yes")
		if err == nil {
			t.Fatal("--yes replaced a pinned certificate")
		}
		for _, want := range []string{"changed", stale, fp, "--trust-fingerprint", "type yes", "Nothing was changed"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("error lacks %q: %v", want, err)
			}
		}
		if !strings.Contains(errs, "WARNING") || !strings.Contains(errs, fp) {
			t.Errorf("stderr should warn and show both fingerprints:\n%s", errs)
		}
		unchanged(t, cfg)
	})
	t.Run("piped yes is refused (not a terminal)", func(t *testing.T) {
		cfg := pinStale(t)
		setTTY(t, false)
		if _, _, err := t09Run(t, "yes\n", "configure", "--host", h, "--port", p); err == nil {
			t.Fatal("non-interactive stdin replaced a pinned certificate")
		}
		unchanged(t, cfg)
	})
	t.Run("terminal: y is not enough, yes is", func(t *testing.T) {
		cfg := pinStale(t)
		setTTY(t, true)
		for _, ans := range []string{"y\n", "\n", "no\n", "YES please\n"} {
			if _, _, err := t09Run(t, ans, "configure", "--host", h, "--port", p); err == nil {
				t.Fatalf("answer %q replaced the pin", ans)
			}
			unchanged(t, cfg)
		}
		out, _ := t09MustRun(t, "yes\n", "configure", "--host", h, "--port", p)
		if !strings.Contains(out, "pinned") {
			t.Errorf("out: %s", out)
		}
		if got := t09LoadCfg(t, cfg); got.TLSFingerprint != fp || got.Token != t09Token {
			t.Errorf("cfg after yes: %+v", got)
		}
	})
	t.Run("--trust-fingerprint must equal the presented one", func(t *testing.T) {
		cfg := pinStale(t)
		_, _, err := t09Run(t, "", "configure", "--host", h, "--port", p, "--yes", "--trust-fingerprint", strings.Repeat("cd", 32))
		if err == nil || !strings.Contains(err.Error(), "does not match") {
			t.Fatalf("wrong fingerprint: %v", err)
		}
		unchanged(t, cfg)
		if _, _, err := t09Run(t, "", "configure", "--host", h, "--port", p, "--trust-fingerprint", "not-hex"); err == nil {
			t.Error("malformed fingerprint accepted")
		}
		unchanged(t, cfg)

		upper := strings.ToUpper(fp)
		t09MustRun(t, "", "configure", "--host", h, "--port", p, "--trust-fingerprint", "sha256:"+upper)
		if got := t09LoadCfg(t, cfg); got.TLSFingerprint != fp {
			t.Errorf("pin = %q, want %q", got.TLSFingerprint, fp)
		}
	})
	t.Run("first-time trust keeps working", func(t *testing.T) {
		cfg := t09Env(t, "", "")
		_, errs := t09MustRun(t, "", "configure", "--host", h, "--port", p, "--yes")
		if !strings.Contains(errs, fp) {
			t.Errorf("fingerprint not printed:\n%s", errs)
		}
		if t09LoadCfg(t, cfg).TLSFingerprint != fp {
			t.Error("first-time --yes did not pin")
		}
		cfg = t09Env(t, "", "")
		t09MustRun(t, "", "configure", "--host", h, "--port", p, "--trust-fingerprint", fp)
		if t09LoadCfg(t, cfg).TLSFingerprint != fp {
			t.Error("first-time --trust-fingerprint did not pin")
		}
	})
	// QA round 2: the check must not depend on how the stored URL is spelled, or on the URL at all.
	t.Run("every spelling of the stored server is refused", func(t *testing.T) {
		stored := []string{
			srv.URL,
			strings.ToUpper(srv.URL),          // HTTPS://127.0.0.1:PORT
			"HTTPS://" + h + ":" + p,          // scheme case
			srv.URL + "/",                     // trailing slash
			srv.URL + "//",                    //
			"  " + srv.URL + "  ",             // whitespace
			"https://" + h + ".:" + p,         // trailing dot
			"https://[::ffff:" + h + "]:" + p, // IPv4-mapped IPv6
			"https://localhost:" + p,          // another name for the same host
			"https://LOCALHOST:" + p + "/",    //
			"https://other.example:7700",      // a genuinely different server
			"http://127.0.0.1:" + p,           // other scheme
			"",                                // no server saved at all
		}
		for _, s := range stored {
			cfg := t09Env(t, "", t09Token)
			c := t09LoadCfg(t, cfg)
			c.Server, c.TLSFingerprint = s, stale
			if err := c.Save(); err != nil {
				t.Fatal(err)
			}
			for _, args := range [][]string{
				{"configure", "--host", h, "--port", p, "--yes"},
				{"configure", "--host", h, "--port", p, "--yes", "--scheme", "https"},
			} {
				_, _, err := t09Run(t, "", args...)
				if err == nil || !strings.Contains(err.Error(), "--trust-fingerprint") {
					t.Errorf("stored %q, %v: pinned certificate was replaced or wrong error: %v", s, args, err)
				}
				if got := t09LoadCfg(t, cfg); got.TLSFingerprint != stale || got.Server != c.Server {
					t.Errorf("stored %q: config modified: %+v", s, got)
				}
			}
		}
	})
	t.Run("switching server says what is replaced", func(t *testing.T) {
		cfg := t09Env(t, "https://other.example:7700", t09Token)
		c := t09LoadCfg(t, cfg)
		c.TLSFingerprint = stale
		_ = c.Save()
		_, errs, err := t09Run(t, "", "configure", "--host", h, "--port", p, "--yes")
		if err == nil || !strings.Contains(err.Error(), "https://other.example:7700") || !strings.Contains(errs, "replaces the certificate you trusted for https://other.example:7700") {
			t.Fatalf("err=%v\nstderr=%s", err, errs)
		}
		setTTY(t, true)
		t09MustRun(t, "yes\n", "configure", "--host", h, "--port", p)
		if got := t09LoadCfg(t, cfg); got.TLSFingerprint != fp || got.Server != srv.URL {
			t.Errorf("after typed yes: %+v", got)
		}
	})
	t.Run("same fingerprint at another address needs no prompt", func(t *testing.T) {
		cfg := t09Env(t, "https://other.example:7700", "")
		c := t09LoadCfg(t, cfg)
		c.TLSFingerprint = fp
		_ = c.Save()
		t09MustRun(t, "", "configure", "--host", h, "--port", p, "--yes")
		if got := t09LoadCfg(t, cfg); got.TLSFingerprint != fp || got.Server != srv.URL {
			t.Errorf("cfg: %+v", got)
		}
	})
}

func TestLoginRefusesServerEnvMismatch(t *testing.T) {
	_, srv := t09Start(t)
	other := httptest.NewServer(newT09API().handler())
	defer other.Close()

	t.Run("config for A, env B", func(t *testing.T) {
		cfg := t09Env(t, srv.URL, "")
		t.Setenv("ENVPIN_SERVER", other.URL)
		t.Setenv("ENVPIN_TOKEN", t09Token)
		_, _, err := t09Run(t, "", "login")
		want := "ENVPIN_SERVER points to " + other.URL + " but the config is for " + srv.URL + ": run `ep configure` first, or unset ENVPIN_SERVER"
		if err == nil || err.Error() != want {
			t.Fatalf("err = %v\nwant %s", err, want)
		}
		if t09LoadCfg(t, cfg).Token != "" {
			t.Error("token saved despite mismatch")
		}
	})
	t.Run("no saved server (default) and env B", func(t *testing.T) {
		cfg := t09Env(t, "", "")
		t.Setenv("ENVPIN_SERVER", other.URL)
		t.Setenv("ENVPIN_TOKEN", t09Token)
		_, _, err := t09Run(t, "", "login")
		if err == nil || !strings.Contains(err.Error(), config.DefaultServerURL) {
			t.Fatalf("err = %v", err)
		}
		if t09LoadCfg(t, cfg).Token != "" {
			t.Error("token saved despite mismatch")
		}
	})
	t.Run("other spellings of the saved server are the same server", func(t *testing.T) {
		hh, pp := t09HostPort(t, srv.URL)
		for _, env := range []string{"HTTP://" + hh + ":" + pp, srv.URL + "/", " " + srv.URL + " ", strings.ToUpper(srv.URL)} {
			cfg := t09Env(t, srv.URL, "")
			t.Setenv("ENVPIN_SERVER", env)
			t.Setenv("ENVPIN_TOKEN", t09Token)
			if _, _, err := t09Run(t, "", "login"); err != nil {
				t.Errorf("env %q refused: %v", env, err)
			}
			if t09LoadCfg(t, cfg).Token != t09Token {
				t.Errorf("env %q: token not saved", env)
			}
		}
	})
	t.Run("spellings of a different server are refused", func(t *testing.T) {
		for _, env := range []string{other.URL, other.URL + "/", strings.ToUpper(other.URL), "http://localhost:1/", "http://[::ffff:10.0.0.9]:7700"} {
			cfg := t09Env(t, srv.URL, "")
			t.Setenv("ENVPIN_SERVER", env)
			t.Setenv("ENVPIN_TOKEN", t09Token)
			if _, _, err := t09Run(t, "", "login"); err == nil || !strings.Contains(err.Error(), "ENVPIN_SERVER points to") {
				t.Errorf("env %q: err = %v", env, err)
			}
			if t09LoadCfg(t, cfg).Token != "" {
				t.Errorf("env %q: token saved", env)
			}
		}
	})
	t.Run("env equals saved (trailing slash ok)", func(t *testing.T) {
		cfg := t09Env(t, srv.URL, "")
		t.Setenv("ENVPIN_SERVER", srv.URL+"/")
		t.Setenv("ENVPIN_TOKEN", t09Token)
		t09MustRun(t, "", "login")
		if t09LoadCfg(t, cfg).Token != t09Token {
			t.Error("token not saved")
		}
	})
}

func TestWorkspaceDeleteHintOnce(t *testing.T) {
	_, srv := t09Start(t)
	t09Env(t, srv.URL, t09Token)
	_, _, err := t09Run(t, "", "workspace", "delete", "full")
	if err == nil {
		t.Fatal("expected error")
	}
	msg := err.Error()
	if strings.Count(msg, "force") != 1 || !strings.Contains(msg, "use --force") || !strings.Contains(msg, "workspace is not empty") {
		t.Errorf("want server message once plus one --force hint, got: %s", msg)
	}
	if strings.Contains(msg, "use force") {
		t.Errorf("server's own hint repeated: %s", msg)
	}
}

func TestPingJSONStatuses(t *testing.T) {
	status := func(t *testing.T, args ...string) (map[string]any, error) {
		t.Helper()
		out, _, err := t09Run(t, "", args...)
		var j map[string]any
		t09JSON(t, out, &j)
		return j, err
	}
	t.Run("429 is rate_limited", func(t *testing.T) {
		f, srv := t09Start(t)
		f.pingStatus = 429
		t09Env(t, srv.URL, t09Token)
		j, err := status(t, "ping", "--json")
		if err == nil || j["status"] != "rate_limited" || j["token_valid"] != false {
			t.Errorf("err=%v json=%v", err, j)
		}
	})
	t.Run("401 is unauthorized, token_valid false, server reachable", func(t *testing.T) {
		_, srv := t09Start(t)
		t09Env(t, srv.URL, "epk_WRONG")
		j, err := status(t, "ping", "--json")
		if err != nil || j["status"] != "unauthorized" || j["token_valid"] != false || j["token"] != "invalid" {
			t.Errorf("err=%v json=%v", err, j)
		}
		// human output matches the JSON status
		out, _ := t09MustRun(t, "", "ping")
		if !strings.Contains(out, "status: unauthorized") || strings.Contains(out, "status: ok") || !strings.Contains(out, "token valid: no") {
			t.Errorf("human 401:\n%s", out)
		}
	})
	t.Run("500 is error", func(t *testing.T) {
		f, srv := t09Start(t)
		f.pingStatus = 500
		t09Env(t, srv.URL, t09Token)
		j, err := status(t, "ping", "--json")
		if err == nil || j["status"] != "error" {
			t.Errorf("err=%v json=%v", err, j)
		}
	})
	t.Run("connection failure is unreachable", func(t *testing.T) {
		_, srv := t09Start(t)
		u := srv.URL
		srv.Close()
		t09Env(t, u, t09Token)
		j, err := status(t, "ping", "--json")
		if err == nil || j["status"] != "unreachable" || j["token_valid"] != false {
			t.Errorf("err=%v json=%v", err, j)
		}
	})
	t.Run("ok", func(t *testing.T) {
		_, srv := t09Start(t)
		t09Env(t, srv.URL, t09Token)
		j, err := status(t, "ping", "--json")
		if err != nil || j["status"] != "ok" || j["token_valid"] != true {
			t.Errorf("err=%v json=%v", err, j)
		}
	})
}

func TestSanitize(t *testing.T) {
	tests := []struct{ name, in, want string }{
		{"plain", "hello world-1_2", "hello world-1_2"},
		{"unicode kept", "héllo ✓ 日本", "héllo ✓ 日本"},
		{"esc", "a\x1b[31mred\x1b[0m", `a\x1b[31mred\x1b[0m`},
		{"newline cr tab", "a\nb\rc\td", `a\nb\rc\td`},
		{"nul and del", "a\x00b\x7fc", `a\x00b\x7fc`},
		{"C1 csi", "x\u009b2Jy", `x\x9b2Jy`},
		{"C1 nel", "x\u0085y", `x\x85y`},
		{"line separator", "a\u2028b", `a\u2028b`},
		{"bidi override", "a\u202eb", `a\u202eb`},
		{"osc title", "\x1b]0;pwned\x07", `\x1b]0;pwned\x07`},
		{"empty", "", ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := sanitize(tc.in)
			if got != tc.want {
				t.Errorf("sanitize(%q) = %q, want %q", tc.in, got, tc.want)
			}
			for _, r := range got {
				if needsEscape(r) {
					t.Errorf("output still contains control rune %U", r)
				}
			}
		})
	}
}

const evilESC = "\x1b[31mEVIL\x1b[0m"

func TestHumanOutputIsSanitizedJSONIsExact(t *testing.T) {
	f, srv := t09Start(t)
	f.workspaces = append(f.workspaces, wire.Workspace{Name: "ws" + evilESC, Access: "read\n"})
	f.users = append(f.users, wire.User{ID: "u9", Name: "bob" + evilESC, Role: "user", Grants: map[string]string{"ws" + evilESC: "read\r"}})
	f.tokens = append(f.tokens, wire.Token{ID: "t9" + evilESC, User: "bob" + evilESC, Label: "label\nsecond line" + evilESC, Workspaces: []string{"w\x1b[2J"}})
	t09Env(t, srv.URL, t09Token)

	for _, args := range [][]string{{"workspace", "list"}, {"user", "list"}, {"token", "list"}} {
		out, errs := t09MustRun(t, "", args...)
		if strings.ContainsAny(out+errs, "\x1b\r") {
			t.Errorf("%v printed raw control characters: %q", args, out)
		}
		if strings.Count(out, "\n") != strings.Count(strings.TrimRight(out, "\n"), "\n")+1 {
			t.Errorf("%v: output shape broken", args)
		}
		if !strings.Contains(out, `\x1b[31mEVIL`) {
			t.Errorf("%v: escape not shown visibly: %q", args, out)
		}
	}
	out, _ := t09MustRun(t, "", "token", "list")
	if got := len(strings.Split(strings.TrimRight(out, "\n"), "\n")); got != len(f.tokens)+1 {
		t.Errorf("a label with a newline added table rows: %d lines\n%q", got, out)
	}

	// JSON keeps the exact value
	out, _ = t09MustRun(t, "", "token", "list", "--json")
	var tl wire.TokenList
	t09JSON(t, out, &tl)
	if got := tl.Tokens[len(tl.Tokens)-1].Label; got != "label\nsecond line"+evilESC {
		t.Errorf("json label altered: %q", got)
	}
	out, _ = t09MustRun(t, "", "workspace", "list", "--json")
	if !strings.Contains(out, `\u001b[31mEVIL`) {
		t.Errorf("json workspace name altered: %s", out)
	}

	// selected workspace from the environment / flag, printed by `workspace show` and `status`
	out, _ = t09MustRun(t, "", "workspace", "show", "--workspace", "x"+evilESC)
	if strings.ContainsRune(out, 0x1b) {
		t.Errorf("workspace show: %q", out)
	}
	out, _ = t09MustRun(t, "", "status", "--workspace", "x"+evilESC)
	if strings.ContainsRune(out, 0x1b) {
		t.Errorf("status: %q", out)
	}
}

func TestServerErrorMessagesAreSanitized(t *testing.T) {
	ae := &client.APIError{Status: 409, Code: "conflict", Message: "bad\x1b[2J name\n"}
	got := friendly(ae)
	if strings.ContainsAny(got.Error(), "\x1b\n") {
		t.Errorf("friendly kept control chars: %q", got.Error())
	}
	var back *client.APIError
	if !errors.As(got, &back) || back.Message != ae.Message {
		t.Error("original error not preserved")
	}
	plain := &client.APIError{Status: 404, Message: "not found"}
	if friendly(plain) != error(plain) {
		t.Error("clean errors should pass through untouched")
	}
}

func TestStatusShowsCompatibilityWarning(t *testing.T) {
	t.Run("incompatible", func(t *testing.T) {
		f, srv := t09Start(t)
		f.serverVer, f.minCLI = "99.0.0", "99.0.0"
		t09Env(t, srv.URL, t09Token)
		out, errs := t09MustRun(t, "", "status")
		if !strings.Contains(errs, "Warning:") || !strings.Contains(errs, "major version") {
			t.Errorf("no warning on stderr: %q", errs)
		}
		if !strings.Contains(out, "99.0.0") {
			t.Errorf("out: %s", out)
		}
		out, errs = t09MustRun(t, "", "status", "--json")
		var j map[string]any
		t09JSON(t, out, &j)
		if j["compatible"] != false || j["reason"] == "" || !strings.Contains(errs, "Warning:") {
			t.Errorf("json: %s / %q", out, errs)
		}
	})
	t.Run("compatible", func(t *testing.T) {
		_, srv := t09Start(t)
		t09Env(t, srv.URL, t09Token)
		_, errs := t09MustRun(t, "", "status")
		if errs != "" {
			t.Errorf("unexpected stderr: %q", errs)
		}
	})
}

func TestStatusUnreachableCompatibilityUnknown(t *testing.T) {
	_, srv := t09Start(t)
	u := srv.URL
	srv.Close()
	t09Env(t, u, t09Token)
	out, errs := t09MustRun(t, "", "status", "--json")
	var j map[string]any
	t09JSON(t, out, &j)
	v, present := j["compatible"]
	if !present || v != nil || j["reason"] != "server unreachable" || j["server_reachable"] != false {
		t.Errorf("json: %s", out)
	}
	if strings.Contains(errs, "Warning:") {
		t.Errorf("no compatibility warning expected when the server is unreachable: %q", errs)
	}
}
