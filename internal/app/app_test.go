package app

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kernelv5/envpin/internal/config"
	"github.com/kernelv5/envpin/internal/store"
	"github.com/kernelv5/envpin/internal/version"
	"github.com/kernelv5/envpin/internal/wire"
)

type syncBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuf) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuf) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func freePort(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port
}

func testCfg(t *testing.T) *config.Server {
	t.Helper()
	dir := t.TempDir()
	cfg := config.DefaultServer()
	cfg.Listen.Port = freePort(t)
	cfg.Storage.DataDir = filepath.Join(dir, "data")
	cfg.Unlock.KeyFile = filepath.Join(dir, "master.key")
	cfg.Path = filepath.Join(dir, "envpin-server.yaml")
	return &cfg
}

func TestServeRefusesNonLoopbackWithoutTLS(t *testing.T) {
	cfg := testCfg(t)
	cfg.Listen.Address = "0.0.0.0"
	err := Serve(context.Background(), cfg, io.Discard, io.Discard, nil)
	if !errors.Is(err, config.ErrTLSRequired) {
		t.Fatalf("err = %v, want ErrTLSRequired", err)
	}
	if !strings.Contains(err.Error(), "TLS is required") {
		t.Fatalf("message not clear: %v", err)
	}
	if _, serr := os.Stat(cfg.Storage.DataDir); serr == nil {
		t.Fatal("data dir was created before validation")
	}
}

func TestWarnsWhenCertSetButTLSDisabled(t *testing.T) {
	const want = "warning: tls.cert_file/key_file are set but tls.enabled is false: serving plain HTTP (set tls.enabled: true or --tls to use them)"
	tests := []struct {
		name       string
		tls        bool
		cert, key  string
		wantWarned bool
	}{
		{"cert and key, tls off", false, "c.pem", "k.pem", true},
		{"tls on", true, "c.pem", "k.pem", false},
		{"nothing set", false, "", "", false},
		{"tls on, auto cert", true, "", "", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cfg := testCfg(t)
			cfg.TLS = config.TLS{Enabled: tc.tls, CertFile: tc.cert, KeyFile: tc.key}
			var b syncBuf
			configWarnings(cfg, &b)
			if got := strings.Contains(b.String(), want); got != tc.wantWarned {
				t.Fatalf("warned=%v want %v; output %q", got, tc.wantWarned, b.String())
			}
		})
	}
}

func TestServeWarnsAndStillServesPlainHTTP(t *testing.T) {
	cfg := testCfg(t)
	cfg.TLS.CertFile, cfg.TLS.KeyFile = "unused.pem", "unused.key"
	out, errb, _ := startServe(t, cfg)
	if !strings.Contains(errb.String(), "serving plain HTTP") {
		t.Fatalf("no warning on stderr:\n%s", errb)
	}
	if !strings.Contains(out.String(), "listening on http://") {
		t.Fatalf("not plain HTTP:\n%s", out)
	}
}

var urlRe = regexp.MustCompile(`listening on (\S+)`)

func startServe(t *testing.T, cfg *config.Server) (out, errb *syncBuf, stop func() error) {
	t.Helper()
	out, errb = &syncBuf{}, &syncBuf{}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	var serveErr error
	go func() { serveErr = Serve(ctx, cfg, out, errb, nil); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	deadline := time.Now().Add(15 * time.Second)
	for !urlRe.MatchString(out.String()) {
		select {
		case <-done:
			t.Fatalf("Serve exited early: %v\nstdout:\n%s\nstderr:\n%s", serveErr, out, errb)
		default:
		}
		if time.Now().After(deadline) {
			t.Fatalf("no banner\nstdout:\n%s", out)
		}
		time.Sleep(20 * time.Millisecond)
	}
	return out, errb, func() error {
		cancel()
		<-done
		return serveErr
	}
}

func TestServeEndToEnd(t *testing.T) {
	defer func(a, m, w func(*Deps) http.Handler) { APIHandler, MCPHandler, WebHandler = a, m, w }(APIHandler, MCPHandler, WebHandler)
	var gotDeps *Deps
	APIHandler = func(d *Deps) http.Handler {
		gotDeps = d
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "api:"+r.URL.Path) })
	}
	MCPHandler = nil
	WebHandler = func(d *Deps) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "web") })
	}

	cfg := testCfg(t)
	out, errb, stop := startServe(t, cfg)

	banner := out.String()
	url := urlRe.FindStringSubmatch(banner)[1]
	for _, want := range []string{
		"ep server " + version.Version + " listening on http://127.0.0.1:",
		"Data directory: " + cfg.Storage.DataDir,
		"Unlock mode: keyfile",
		"MCP: enabled (run_with_secrets: off)",
		"first run: created user \"admin\"",
	} {
		if !strings.Contains(strings.ToLower(banner), strings.ToLower(want)) {
			t.Errorf("banner lacks %q:\n%s", want, banner)
		}
	}
	if strings.Contains(banner, "fingerprint") {
		t.Error("fingerprint printed without TLS")
	}
	if gotDeps == nil || gotDeps.Store == nil || gotDeps.Auth == nil || gotDeps.Sessions == nil || gotDeps.TLS {
		t.Fatalf("bad deps %+v", gotDeps)
	}
	if _, err := os.Stat(filepath.Join(cfg.Storage.DataDir, "admin-token.txt")); err != nil {
		t.Fatalf("bootstrap file: %v", err)
	}

	get := func(path string) (int, string, http.Header) {
		resp, err := http.Get(url + path)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b), resp.Header
	}
	if c, b, h := get("/api/v1/health"); c != 200 || b != "api:/api/v1/health" || h.Get(wire.VersionHeader) != version.Version {
		t.Fatalf("api route: %d %q %v", c, b, h)
	}
	if c, b, _ := get("/"); c != 200 || b != "web" {
		t.Fatalf("web route: %d %q", c, b)
	}
	// MCP hook is nil: JSON 404, not the web UI.
	c, b, _ := get("/mcp")
	var eb wire.ErrorBody
	if c != 404 || json.Unmarshal([]byte(b), &eb) != nil || eb.Error.Code != "not_found" {
		t.Fatalf("mcp with nil hook: %d %q", c, b)
	}
	if strings.Contains(errb.String(), "?") {
		t.Fatalf("access log has a query string: %q", errb.String())
	}

	if err := stop(); err != nil {
		t.Fatalf("shutdown: %v", err)
	}
}

func TestSecondRunKeepsDataAndPrintsNoToken(t *testing.T) {
	cfg := testCfg(t)
	out1, _, stop := startServe(t, cfg)
	// Output is not a terminal: only the credentials file path is printed, never the token.
	if !strings.Contains(out1.String(), "First run") || strings.Contains(out1.String(), "epk_") {
		t.Fatalf("first run output:\n%s", out1)
	}
	if err := stop(); err != nil {
		t.Fatal(err)
	}
	cfg.Listen.Port = freePort(t)
	out2, _, stop2 := startServe(t, cfg)
	if strings.Contains(out2.String(), "First run") || strings.Contains(out2.String(), "epk_") {
		t.Fatalf("second run printed credentials again:\n%s", out2)
	}
	stop2()
}

func TestMCPMountingFollowsConfig(t *testing.T) {
	defer func(m func(*Deps) http.Handler) { MCPHandler = m }(MCPHandler)
	MCPHandler = func(*Deps) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "mcp") })
	}
	for _, enabled := range []bool{true, false} {
		cfg := testCfg(t)
		cfg.MCP.Enabled = enabled
		h := NewMux(&Deps{Cfg: cfg})
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("POST", "/mcp", nil))
		if enabled && rec.Body.String() != "mcp" {
			t.Errorf("enabled: body %q", rec.Body.String())
		}
		if !enabled && rec.Code != 404 {
			t.Errorf("disabled: status %d", rec.Code)
		}
	}
}

func TestServeTLSBanner(t *testing.T) {
	cfg := testCfg(t)
	cfg.TLS.Enabled = true
	cfg.MCP.AllowRun = true
	out, _, stop := startServe(t, cfg)
	b := out.String()
	if !strings.Contains(b, "listening on https://127.0.0.1:") {
		t.Fatalf("banner:\n%s", b)
	}
	m := regexp.MustCompile(`fingerprint: ([0-9a-f]{64})`).FindStringSubmatch(b)
	if m == nil {
		t.Fatalf("no fingerprint in banner:\n%s", b)
	}
	if !strings.Contains(b, "run_with_secrets: on") {
		t.Fatalf("banner lacks run flag:\n%s", b)
	}
	// The served certificate has that fingerprint, and it is reused on restart.
	url := urlRe.FindStringSubmatch(b)[1]
	conn, err := tls.Dial("tcp", strings.TrimPrefix(url, "https://"), &tls.Config{InsecureSkipVerify: true})
	if err != nil {
		t.Fatal(err)
	}
	conn.Close()
	if err := stop(); err != nil {
		t.Fatal(err)
	}
	cfg.Listen.Port = freePort(t)
	out2, _, stop2 := startServe(t, cfg)
	defer stop2()
	if !strings.Contains(out2.String(), m[1]) {
		t.Fatalf("self-signed certificate not reused:\n%s", out2)
	}
}

func TestIdleTimeoutFromSetting(t *testing.T) {
	cfg := testCfg(t)
	cfg.Session.UIIdleTimeout = config.Duration(7 * time.Minute)
	st, err := store.Open(filepath.Join(t.TempDir(), "envpin.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	tests := []struct {
		name, setting string
		set           bool
		want          time.Duration
	}{
		{"absent uses config", "", false, 7 * time.Minute},
		{"setting wins", "30m", true, 30 * time.Minute},
		{"invalid falls back", "banana", true, 7 * time.Minute},
		{"zero falls back", "0", true, 7 * time.Minute},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if tc.set {
				if err := st.SetSetting("ui_idle_timeout", tc.setting); err != nil {
					t.Fatal(err)
				}
			}
			if got := idleTimeout(st, cfg, io.Discard); got != tc.want {
				t.Fatalf("got %v want %v", got, tc.want)
			}
		})
	}
}
