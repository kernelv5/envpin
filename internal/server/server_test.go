package server

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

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

func mustCIDRs(t *testing.T, cidrs ...string) []*net.IPNet {
	t.Helper()
	var out []*net.IPNet
	for _, c := range cidrs {
		_, n, err := net.ParseCIDR(c)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, n)
	}
	return out
}

var okHandler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
	io.WriteString(w, "hello")
})

func newTestServer(t *testing.T, o Options) *Server {
	t.Helper()
	if o.Addr == "" {
		o.Addr = "127.0.0.1:0"
	}
	s, err := New(o)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func do(h http.Handler, method, target, remote string, hdr map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, nil)
	req.RemoteAddr = remote
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestCIDRFilter(t *testing.T) {
	tests := []struct {
		name   string
		cidrs  []string
		remote string
		want   int
	}{
		{"empty list allows all", nil, "203.0.113.9:1234", 200},
		{"inside cidr", []string{"10.0.0.0/8"}, "10.1.2.3:5555", 200},
		{"outside cidr", []string{"10.0.0.0/8"}, "192.168.1.5:5555", 403},
		{"second cidr", []string{"10.0.0.0/8", "192.168.1.0/24"}, "192.168.1.77:1", 200},
		{"loopback v4 always", []string{"10.0.0.0/8"}, "127.0.0.1:9", 200},
		{"loopback v6 always", []string{"10.0.0.0/8"}, "[::1]:9", 200},
		{"v4-mapped inside", []string{"10.0.0.0/8"}, "[::ffff:10.0.0.4]:9", 200},
		{"v6 outside", []string{"10.0.0.0/8"}, "[2001:db8::1]:9", 403},
		{"v6 inside", []string{"2001:db8::/32"}, "[2001:db8::1]:9", 200},
		{"v6 zone outside", []string{"10.0.0.0/8"}, "[fe80::1%eth0]:9", 403},
		{"garbage peer denied", []string{"10.0.0.0/8"}, "not-an-address", 403},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			s := newTestServer(t, Options{
				AllowedCIDRs: mustCIDRs(t, tc.cidrs...),
				Handler:      http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls++; io.WriteString(w, "ok") }),
			})
			rec := do(s.Handler(), "GET", "/api/v1/ping", tc.remote, map[string]string{"Authorization": "Bearer epk_x"})
			if rec.Code != tc.want {
				t.Fatalf("status %d, want %d", rec.Code, tc.want)
			}
			if tc.want == 403 {
				if calls != 0 {
					t.Fatal("handler ran for a denied client (filter must run before auth)")
				}
				var eb wire.ErrorBody
				if err := json.Unmarshal(rec.Body.Bytes(), &eb); err != nil {
					t.Fatal(err)
				}
				if eb.Error.Code != "forbidden" || eb.Error.Message != "client address not allowed" {
					t.Fatalf("body %+v", eb)
				}
				if rec.Header().Get(wire.VersionHeader) == "" {
					t.Fatal("403 lacks the version header")
				}
			}
		})
	}
}

func TestHeadersOnEveryResponse(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v1/x", func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "x") })
	mux.HandleFunc("/boom", func(w http.ResponseWriter, r *http.Request) { panic("value=SECRET123") })
	mux.HandleFunc("/web", func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "page") })
	mux.HandleFunc("/mcp", func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "mcp") })

	tests := []struct {
		name     string
		tls      bool
		path     string
		remote   string
		cidrs    []string
		code     int
		noStore  bool
		wantHSTS bool
	}{
		{"api ok", false, "/api/v1/x", "127.0.0.1:1", nil, 200, true, false},
		{"web ok", false, "/web", "127.0.0.1:1", nil, 200, false, false},
		{"mcp", false, "/mcp", "127.0.0.1:1", nil, 200, true, false},
		{"404", false, "/nope", "127.0.0.1:1", nil, 404, false, false},
		{"api 404", false, "/api/v1/none", "127.0.0.1:1", nil, 404, true, false},
		{"panic 500", false, "/boom", "127.0.0.1:1", nil, 500, false, false},
		{"cidr 403", false, "/api/v1/x", "8.8.8.8:1", []string{"10.0.0.0/8"}, 403, true, false},
		{"tls hsts", true, "/web", "127.0.0.1:1", nil, 200, false, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			s := newTestServer(t, Options{
				TLS: tc.tls, DataDir: t.TempDir(),
				AllowedCIDRs: mustCIDRs(t, tc.cidrs...), Handler: mux,
			})
			rec := do(s.Handler(), "GET", tc.path, tc.remote, nil)
			if rec.Code != tc.code {
				t.Fatalf("status %d want %d", rec.Code, tc.code)
			}
			h := rec.Header()
			want := map[string]string{
				"X-Envpin-Version":        version.Version,
				"X-Content-Type-Options":  "nosniff",
				"Referrer-Policy":         "no-referrer",
				"X-Frame-Options":         "DENY",
				"Content-Security-Policy": ContentSecurityPolicy,
			}
			for k, v := range want {
				if h.Get(k) != v {
					t.Errorf("%s = %q, want %q", k, h.Get(k), v)
				}
			}
			if (h.Get("Cache-Control") == "no-store") != tc.noStore {
				t.Errorf("Cache-Control = %q, noStore want %v", h.Get("Cache-Control"), tc.noStore)
			}
			if (h.Get("Strict-Transport-Security") == "max-age=31536000") != tc.wantHSTS {
				t.Errorf("HSTS = %q, want %v", h.Get("Strict-Transport-Security"), tc.wantHSTS)
			}
			if tc.code == 500 {
				if strings.Contains(rec.Body.String(), "SECRET123") {
					t.Fatal("panic value leaked into the response")
				}
				var eb wire.ErrorBody
				if err := json.Unmarshal(rec.Body.Bytes(), &eb); err != nil || eb.Error.Code != "internal" {
					t.Fatalf("500 body %q err %v", rec.Body.String(), err)
				}
			}
		})
	}
}

func TestCSPContainsRequiredDirectives(t *testing.T) {
	for _, d := range []string{"default-src 'self'", "script-src 'self'", "object-src 'none'", "base-uri 'none'", "form-action 'self'", "frame-ancestors 'none'", "img-src 'self' data:"} {
		if !strings.Contains(ContentSecurityPolicy, d) {
			t.Errorf("CSP lacks %q", d)
		}
	}
}

func TestAccessLogContent(t *testing.T) {
	var logs syncBuf
	s := newTestServer(t, Options{Log: &logs, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		w.WriteHeader(201)
	})})
	req := httptest.NewRequest("POST", "/api/v1/workspaces/dev/items/DB?value=TOPSECRETQUERY&x=1", strings.NewReader("TOPSECRETBODY"))
	req.RemoteAddr = "127.0.0.1:4321"
	req.Header.Set("Authorization", "Bearer epk_TOPSECRETTOKEN")
	req.Header.Set("Cookie", "envpin_session=TOPSECRETCOOKIE")
	s.Handler().ServeHTTP(httptest.NewRecorder(), req)

	// A path with injected newline must stay on one line.
	req2 := httptest.NewRequest("GET", "/api/v1/a%0Afake-line", nil)
	req2.RemoteAddr = "127.0.0.1:1"
	s.Handler().ServeHTTP(httptest.NewRecorder(), req2)

	out := logs.String()
	for _, bad := range []string{"TOPSECRET", "value=", "?", "Bearer", "Authorization", "Cookie"} {
		if strings.Contains(out, bad) {
			t.Fatalf("log contains %q:\n%s", bad, out)
		}
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) != 2 {
		t.Fatalf("want 2 log lines, got %d:\n%s", len(lines), out)
	}
	f := strings.Fields(lines[0])
	if len(f) != 6 || f[1] != "127.0.0.1" || f[2] != "POST" || f[3] != "/api/v1/workspaces/dev/items/DB" || f[4] != "201" {
		t.Fatalf("unexpected log line %q", lines[0])
	}
	if _, err := time.Parse(time.RFC3339, f[0]); err != nil {
		t.Fatalf("bad timestamp %q", f[0])
	}
}

func TestPanicLogHasNoValue(t *testing.T) {
	var logs syncBuf
	s := newTestServer(t, Options{Log: &logs, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		panic("db password hunter2")
	})})
	rec := do(s.Handler(), "GET", "/x", "127.0.0.1:1", nil)
	if rec.Code != 500 {
		t.Fatalf("status %d", rec.Code)
	}
	if strings.Contains(logs.String(), "hunter2") || strings.Contains(rec.Body.String(), "hunter2") {
		t.Fatal("panic value leaked")
	}
	if !strings.Contains(logs.String(), "panic in handler") {
		t.Fatalf("panic not logged: %q", logs.String())
	}
}

func TestBodyCap(t *testing.T) {
	s := newTestServer(t, Options{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, err := io.Copy(io.Discard, r.Body)
		if err == nil {
			io.WriteString(w, "read ok")
			return
		}
		w.WriteHeader(http.StatusRequestEntityTooLarge)
	})})
	big := io.LimitReader(zeroReader{}, MaxBodyBytes+1)
	req := httptest.NewRequest("PUT", "/x", big)
	req.RemoteAddr = "127.0.0.1:1"
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized body: status %d", rec.Code)
	}
	req = httptest.NewRequest("PUT", "/x", io.LimitReader(zeroReader{}, 1024))
	req.RemoteAddr = "127.0.0.1:1"
	rec = httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("small body: status %d", rec.Code)
	}
}

type zeroReader struct{}

func (zeroReader) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = 0
	}
	return len(p), nil
}

func TestServePortZeroAndShutdown(t *testing.T) {
	s := newTestServer(t, Options{Addr: "127.0.0.1:0", Handler: okHandler})
	if !strings.HasPrefix(s.URL(), "http://127.0.0.1:") || strings.HasSuffix(s.URL(), ":0") {
		t.Fatalf("URL %q does not expose the real port", s.URL())
	}
	if s.Fingerprint() != "" {
		t.Fatal("fingerprint without TLS")
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- s.Serve(ctx) }()

	resp, err := http.Get(s.URL() + "/api/v1/health")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if string(body) != "hello" || resp.Header.Get(wire.VersionHeader) != version.Version {
		t.Fatalf("body %q header %q", body, resp.Header.Get(wire.VersionHeader))
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Serve returned %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Serve did not return after cancel")
	}
	if _, err := http.Get(s.URL() + "/"); err == nil {
		t.Fatal("server still accepting after shutdown")
	}
}

func TestWildcardListenFamilies(t *testing.T) {
	has := func(t *testing.T, addr string) bool {
		t.Helper()
		l, err := net.Listen("tcp", addr)
		if err != nil {
			return false
		}
		l.Close()
		return true
	}
	if !has(t, "[::1]:0") || !has(t, "127.0.0.1:0") {
		t.Skip("needs both IPv4 and IPv6 loopback")
	}
	tests := []struct {
		name   string
		host   string
		wantV4 bool
		wantV6 bool
	}{
		{"::", "::", true, true}, // any address, both families
		{"0.0.0.0", "0.0.0.0", true, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			s := newTestServer(t, Options{Addr: net.JoinHostPort(tc.host, "0"), Handler: okHandler})
			go s.Serve(context.Background())
			port := s.Addr().(*net.TCPAddr).Port
			if want := "http://" + net.JoinHostPort(tc.host, strconv.Itoa(port)); s.URL() != want {
				t.Fatalf("URL %q, want %q", s.URL(), want)
			}
			for _, c := range []struct {
				addr string
				want bool
			}{
				{net.JoinHostPort("127.0.0.1", strconv.Itoa(port)), tc.wantV4},
				{net.JoinHostPort("::1", strconv.Itoa(port)), tc.wantV6},
			} {
				conn, err := net.DialTimeout("tcp", c.addr, 2*time.Second)
				if conn != nil {
					conn.Close()
				}
				if (err == nil) != c.want {
					t.Errorf("dial %s: err=%v, want reachable=%v", c.addr, err, c.want)
				}
			}
		})
	}
}

func TestListenErrors(t *testing.T) {
	first := newTestServer(t, Options{})
	if _, err := New(Options{Addr: first.Addr().String()}); err == nil {
		t.Fatal("binding a busy port should fail")
	}
	if _, err := New(Options{Addr: "bad address"}); err == nil {
		t.Fatal("bad address should fail")
	}
}

func TestRealCIDRRejectionOverTCP(t *testing.T) {
	// Loopback is always allowed even when allowed_cidrs excludes 127.0.0.1.
	s := newTestServer(t, Options{AllowedCIDRs: mustCIDRs(t, "10.99.0.0/16"), Handler: okHandler})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go s.Serve(ctx)
	resp, err := http.Get(s.URL() + "/x")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("loopback client got %d", resp.StatusCode)
	}
}

func TestTLSServeSelfSigned(t *testing.T) {
	dir := t.TempDir()
	s := newTestServer(t, Options{TLS: true, DataDir: dir, Handler: okHandler})
	if !strings.HasPrefix(s.URL(), "https://") || len(s.Fingerprint()) != 64 {
		t.Fatalf("url %q fp %q", s.URL(), s.Fingerprint())
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go s.Serve(ctx)

	pool := x509.NewCertPool()
	certPEM, err := os.ReadFile(filepath.Join(dir, "tls", "cert.pem"))
	if err != nil {
		t.Fatal(err)
	}
	pool.AppendCertsFromPEM(certPEM)
	c := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool}}}
	resp, err := c.Get(s.URL() + "/x") // verifies SAN for 127.0.0.1
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.Header.Get("Strict-Transport-Security") == "" {
		t.Fatal("no HSTS over TLS")
	}
	if resp.TLS.Version < tls.VersionTLS12 {
		t.Fatal("TLS below 1.2")
	}
	// TLS 1.1 must be refused.
	old := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool, MaxVersion: tls.VersionTLS11}}}
	if r, err := old.Get(s.URL() + "/x"); err == nil {
		r.Body.Close()
		t.Fatal("TLS 1.1 handshake succeeded")
	}
	// Plain HTTP to the TLS port is not served as an application response.
	if r, err := http.Get("http://" + s.Addr().String() + "/x"); err == nil {
		defer r.Body.Close()
		b, _ := io.ReadAll(r.Body)
		if string(b) == "hello" {
			t.Fatal("plain HTTP reached the handler on a TLS port")
		}
	}
}

func TestTLSUserCertificate(t *testing.T) {
	dir := t.TempDir()
	certPEM, keyPEM, err := generateSelfSigned(nil, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	cp, kp := filepath.Join(dir, "my.crt"), filepath.Join(dir, "my.key")
	os.WriteFile(cp, certPEM, 0o600)
	os.WriteFile(kp, keyPEM, 0o600)

	s := newTestServer(t, Options{TLS: true, CertFile: cp, KeyFile: kp, Handler: okHandler})
	if s.Fingerprint() == "" {
		t.Fatal("no fingerprint")
	}
	if _, err := os.Stat(filepath.Join(dir, "tls")); err == nil {
		t.Fatal("generated a certificate although one was supplied")
	}

	tests := []struct {
		name       string
		cert, key  string
		wantErrSub string
	}{
		{"missing cert", filepath.Join(dir, "nope.crt"), kp, "cannot load certificate"},
		{"bad key", cp, cp, "cannot load certificate"},
		{"only cert", cp, "", "set together"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := New(Options{Addr: "127.0.0.1:0", TLS: true, CertFile: tc.cert, KeyFile: tc.key})
			if err == nil || !strings.Contains(err.Error(), tc.wantErrSub) {
				t.Fatalf("err = %v, want containing %q", err, tc.wantErrSub)
			}
		})
	}
}

func TestSelfSignedReuseAndRegenerate(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "tls")
	now := time.Now()
	c1, err := selfSigned(dir, nil, now)
	if err != nil {
		t.Fatal(err)
	}
	fp1 := fingerprint(c1.Certificate[0])

	// Reused on restart.
	c2, err := selfSigned(dir, nil, now)
	if err != nil {
		t.Fatal(err)
	}
	if fingerprint(c2.Certificate[0]) != fp1 {
		t.Fatal("certificate was regenerated although still valid")
	}

	// Properties of the generated cert.
	leaf, err := x509.ParseCertificate(c1.Certificate[0])
	if err != nil {
		t.Fatal(err)
	}
	if leaf.PublicKeyAlgorithm != x509.ECDSA {
		t.Fatal("not ECDSA")
	}
	hasDNS := func(n string) bool {
		for _, d := range leaf.DNSNames {
			if d == n {
				return true
			}
		}
		return false
	}
	hasIP := func(s string) bool {
		for _, ip := range leaf.IPAddresses {
			if ip.Equal(net.ParseIP(s)) {
				return true
			}
		}
		return false
	}
	if !hasDNS("localhost") || !hasIP("127.0.0.1") || !hasIP("::1") {
		t.Fatalf("missing loopback SANs: %v %v", leaf.DNSNames, leaf.IPAddresses)
	}
	if h, _ := os.Hostname(); h != "" && net.ParseIP(h) == nil && !hasDNS(h) {
		t.Fatalf("hostname %q missing from SANs %v", h, leaf.DNSNames)
	}
	addrs, _ := net.InterfaceAddrs()
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok && !n.IP.IsLoopback() && !n.IP.IsUnspecified() && !hasIP(n.IP.String()) {
			t.Errorf("interface IP %s missing from SANs", n.IP)
		}
	}

	// Key file is owner-only on Unix.
	if runtime.GOOS != "windows" {
		fi, err := os.Stat(filepath.Join(dir, "key.pem"))
		if err != nil {
			t.Fatal(err)
		}
		if fi.Mode().Perm()&0o077 != 0 {
			t.Fatalf("key.pem mode %v", fi.Mode().Perm())
		}
	}

	// Expired cert is regenerated.
	long := now.Add(-selfSignedLifetime - 48*time.Hour)
	certPEM, keyPEM, err := generateSelfSigned(nil, long)
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(dir, "cert.pem"), certPEM, 0o600)
	os.WriteFile(filepath.Join(dir, "key.pem"), keyPEM, 0o600)
	c3, err := selfSigned(dir, nil, now)
	if err != nil {
		t.Fatal(err)
	}
	l3, _ := x509.ParseCertificate(c3.Certificate[0])
	if !l3.NotAfter.After(now) {
		t.Fatal("expired certificate was kept")
	}

	// Mismatched or corrupt files are regenerated too.
	os.WriteFile(filepath.Join(dir, "cert.pem"), []byte("junk"), 0o600)
	c4, err := selfSigned(dir, nil, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(c4.Certificate) == 0 {
		t.Fatal("no certificate after corrupt file")
	}
}

func TestExtraIPInSANs(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "tls")
	c, err := selfSigned(dir, []net.IP{net.ParseIP("203.0.113.7")}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	leaf, _ := x509.ParseCertificate(c.Certificate[0])
	found := false
	for _, ip := range leaf.IPAddresses {
		if ip.Equal(net.ParseIP("203.0.113.7")) {
			found = true
		}
	}
	if !found {
		t.Fatal("explicit bind IP missing from SANs")
	}
}

func TestTLSWithoutDataDir(t *testing.T) {
	if _, err := New(Options{Addr: "127.0.0.1:0", TLS: true}); err == nil {
		t.Fatal("expected an error without data dir")
	}
}

func TestNilHandler404(t *testing.T) {
	s := newTestServer(t, Options{})
	rec := do(s.Handler(), "GET", "/", "127.0.0.1:1", nil)
	if rec.Code != 404 {
		t.Fatalf("status %d", rec.Code)
	}
}
