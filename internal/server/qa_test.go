package server

import (
	"context"
	"crypto/tls"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// QA: a spoofed forwarding header must never get a disallowed peer past allowed_cidrs.
func TestQAForwardingHeadersIgnored(t *testing.T) {
	s := newTestServer(t, Options{AllowedCIDRs: mustCIDRs(t, "10.0.0.0/8"), Handler: okHandler})
	for _, hdr := range []map[string]string{
		{"X-Forwarded-For": "127.0.0.1"},
		{"X-Real-IP": "10.1.2.3"},
		{"Forwarded": "for=10.1.2.3"},
	} {
		rec := do(s.Handler(), "GET", "/api/v1/x", "203.0.113.9:5555", hdr)
		if rec.Code != 403 {
			t.Errorf("%v: status %d, want 403", hdr, rec.Code)
		}
	}
	// IPv4-mapped IPv6 peers are matched against IPv4 CIDRs and loopback.
	if rec := do(s.Handler(), "GET", "/", "[::ffff:10.2.3.4]:1", nil); rec.Code != 200 {
		t.Errorf("v4-mapped in cidr: %d", rec.Code)
	}
	if rec := do(s.Handler(), "GET", "/", "[::ffff:127.0.0.1]:1", nil); rec.Code != 200 {
		t.Errorf("v4-mapped loopback: %d", rec.Code)
	}
	if rec := do(s.Handler(), "GET", "/", "[::ffff:203.0.113.9]:1", nil); rec.Code != 403 {
		t.Errorf("v4-mapped outside: %d", rec.Code)
	}
	if rec := do(s.Handler(), "GET", "/", "garbage", nil); rec.Code != 403 {
		t.Errorf("unparseable peer: %d", rec.Code)
	}
}

// QA: a panic carrying a secret yields a generic 500 with all headers, and neither the
// response nor the log contains the secret or the query string.
func TestQAPanicGeneric500NoLeak(t *testing.T) {
	var logs syncBuf
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		panic("boom value=s3cr3tvalue " + r.URL.RawQuery)
	})
	s := newTestServer(t, Options{Handler: h, Log: &logs})
	ts := httptest.NewServer(s.Handler())
	defer ts.Close()
	req, _ := http.NewRequest("GET", ts.URL+"/api/v1/x?token=s3cr3tquery", nil)
	req.Header.Set("Authorization", "Bearer s3cr3tbearer")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 500 {
		t.Fatalf("status %d", resp.StatusCode)
	}
	if resp.Header.Get("X-Envpin-Version") == "" || resp.Header.Get("Content-Security-Policy") == "" || resp.Header.Get("Cache-Control") != "no-store" {
		t.Errorf("500 lacks headers: %v", resp.Header)
	}
	for _, leak := range []string{"s3cr3t"} {
		if strings.Contains(string(body), leak) {
			t.Errorf("response leaks %q: %s", leak, body)
		}
		if strings.Contains(logs.String(), leak) {
			t.Errorf("log leaks %q:\n%s", leak, logs.String())
		}
	}
}

// QA: panic after the response has started must not append a second body.
func TestQAPanicAfterWrite(t *testing.T) {
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(202)
		io.WriteString(w, "partial")
		panic("late")
	})
	s := newTestServer(t, Options{Handler: h})
	rec := do(s.Handler(), "GET", "/x", "127.0.0.1:1", nil)
	if rec.Code != 202 || rec.Body.String() != "partial" {
		t.Errorf("got %d %q", rec.Code, rec.Body.String())
	}
}

// QA: over a real TLS socket, TLS 1.0 / 1.1 are refused and 1.2 works.
func TestQATLSMinVersionOverTCP(t *testing.T) {
	s := newTestServer(t, Options{TLS: true, DataDir: t.TempDir(), Handler: okHandler})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- s.Serve(ctx) }()
	defer func() { cancel(); <-done }()
	for _, v := range []uint16{tls.VersionTLS10, tls.VersionTLS11} {
		c, err := tls.Dial("tcp", s.Addr().String(), &tls.Config{InsecureSkipVerify: true, MinVersion: v, MaxVersion: v})
		if err == nil {
			c.Close()
			t.Errorf("TLS %#x was accepted", v)
		}
	}
	c, err := tls.Dial("tcp", s.Addr().String(), &tls.Config{InsecureSkipVerify: true, MaxVersion: tls.VersionTLS12})
	if err != nil {
		t.Fatalf("TLS 1.2: %v", err)
	}
	c.Close()
}

// QA: a stalled (half-sent) request must not make shutdown hang beyond the grace period.
func TestQAShutdownWithStalledClient(t *testing.T) {
	s := newTestServer(t, Options{Handler: okHandler})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- s.Serve(ctx) }()
	c, err := net.Dial("tcp", s.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	io.WriteString(c, "GET / HTTP/1.1\r\nHost: x\r\n") // never finished
	time.Sleep(100 * time.Millisecond)
	start := time.Now()
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("Serve returned %v", err)
		}
		if d := time.Since(start); d > 12*time.Second {
			t.Errorf("shutdown took %v", d)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("shutdown hung")
	}
}

// QA: access log never contains query, userinfo-like path suffix, headers or bodies, and
// control characters in the path cannot forge extra log lines.
func TestQALogNoForgery(t *testing.T) {
	var logs syncBuf
	s := newTestServer(t, Options{Handler: okHandler, Log: &logs})
	ts := httptest.NewServer(s.Handler())
	defer ts.Close()
	req, _ := http.NewRequest("POST", ts.URL+"/api/v1/a%0d%0a2026-01-01T00:00:00Z%20127.0.0.1%20GET%20/forged?x=s3cr3t", strings.NewReader("value=s3cr3tbody"))
	req.Header.Set("Authorization", "Bearer s3cr3tbearer")
	req.Header.Set("Cookie", "s=s3cr3tcookie")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	out := logs.String()
	if strings.Contains(out, "s3cr3t") {
		t.Errorf("log leaks: %s", out)
	}
	if n := strings.Count(strings.TrimSpace(out), "\n"); n != 0 {
		t.Errorf("log forged extra lines (%d):\n%s", n, out)
	}
}
