package client

import (
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/kernelv5/envpin/internal/config"
	"github.com/kernelv5/envpin/internal/wire"
)

func jsonReply(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func versionHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set(wire.VersionHeader, "1.2.3")
		jsonReply(w, 200, wire.Version{Server: "1.2.3", API: "v1", MinCLI: "1.0.0"})
	})
}

func TestTLSPinning(t *testing.T) {
	srv := httptest.NewTLSServer(versionHandler())
	defer srv.Close()
	fp := Fingerprint(srv.Certificate().Raw)
	upper := strings.ToUpper(fp)
	var colon []string
	for i := 0; i < len(upper); i += 2 {
		colon = append(colon, upper[i:i+2])
	}

	tests := []struct {
		name    string
		pin     string
		wantErr func(error) bool // nil = success
	}{
		{"correct pin", fp, nil},
		{"pin with prefix", "sha256:" + fp, nil},
		{"pin upper with colons", strings.Join(colon, ":"), nil},
		{"wrong pin", strings.Repeat("ab", 32), func(err error) bool { var pe *PinError; return errors.As(err, &pe) }},
		{"no pin, self-signed rejected", "", func(err error) bool { return IsCertError(err) }},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			c, err := New(config.Resolved{Server: srv.URL, TLSFingerprint: tc.pin})
			if err != nil {
				t.Fatal(err)
			}
			_, err = c.Version()
			if tc.wantErr == nil {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err == nil || !tc.wantErr(err) {
				t.Fatalf("expected cert/pin error, got %v", err)
			}
			var ce *ConnError
			if !errors.As(err, &ce) {
				t.Fatalf("want *ConnError, got %T", err)
			}
		})
	}
	if _, err := New(config.Resolved{Server: srv.URL, TLSFingerprint: "not-hex"}); err == nil {
		t.Fatal("invalid fingerprint accepted")
	}
}

func TestNewValidatesServer(t *testing.T) {
	for _, s := range []string{"ftp://x:1", "127.0.0.1:7700", "http://"} {
		if _, err := New(config.Resolved{Server: s}); err == nil {
			t.Errorf("New(%q) should fail", s)
		}
	}
	c, err := New(config.Resolved{Server: "http://h:1/", Token: "epk_x"})
	if err != nil || c.BaseURL != "http://h:1" || c.HTTP.Timeout != DefaultTimeout {
		t.Fatalf("got %+v err=%v", c, err)
	}
}

func TestRequestShapes(t *testing.T) {
	type seen struct {
		method, path, rawQuery, auth, ctype, body, hdr string
	}
	var got seen
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got = seen{r.Method, r.URL.EscapedPath(), r.URL.RawQuery, r.Header.Get("Authorization"), r.Header.Get("Content-Type"), string(b), r.Header.Get("X-Backup-Passphrase")}
		w.Header().Set(wire.VersionHeader, "9.9.9")
		switch {
		case strings.HasSuffix(r.URL.Path, "/export") || r.URL.Path == "/api/v1/backup":
			_, _ = w.Write([]byte("RAWDATA"))
		case r.Method == "DELETE" || r.URL.Path == "/api/v1/restore":
			w.WriteHeader(204)
		case r.Method == "PUT":
			jsonReply(w, 201, wire.Item{Key: "k"})
		default:
			jsonReply(w, 200, map[string]any{})
		}
	}))
	defer srv.Close()
	c, _ := New(config.Resolved{Server: srv.URL, Token: "epk_secret"})

	tests := []struct {
		name string
		do   func() error
		want seen
	}{
		{"list items", func() error {
			_, err := c.ListItems("dev", []string{"a", "b"}, "secret", "db x", true)
			return err
		}, seen{"GET", "/api/v1/workspaces/dev/items", "mask=true&search=db+x&tag=a&tag=b&type=secret", "Bearer epk_secret", "", "", ""}},
		{"get item escaped key", func() error { _, err := c.GetItem("my ws", "a b/c", false, true); return err },
			seen{"GET", "/api/v1/workspaces/my%20ws/items/a%20b%2Fc", "reveal=true", "Bearer epk_secret", "", "", ""}},
		{"delete workspace force", func() error { return c.DeleteWorkspace("dev", true) },
			seen{"DELETE", "/api/v1/workspaces/dev", "force=true", "Bearer epk_secret", "", "", ""}},
		{"rollback", func() error { _, err := c.Rollback("dev", "K", 2); return err },
			seen{"POST", "/api/v1/workspaces/dev/items/K/rollback", "", "Bearer epk_secret", "application/json", `{"version":2}`, ""}},
		{"grant", func() error { _, err := c.Grant("bob", "dev", "read"); return err },
			seen{"POST", "/api/v1/users/bob/grants", "", "Bearer epk_secret", "application/json", `{"workspace":"dev","access":"read"}`, ""}},
		{"revoke", func() error { _, err := c.Revoke("bob", "dev"); return err },
			seen{"DELETE", "/api/v1/users/bob/grants/dev", "", "Bearer epk_secret", "", "", ""}},
		{"export", func() error {
			b, err := c.Export("dev", "env", []string{"t"}, "secret")
			if string(b) != "RAWDATA" {
				t.Errorf("export body %q", b)
			}
			return err
		}, seen{"GET", "/api/v1/workspaces/dev/export", "format=env&tag=t&type=secret", "Bearer epk_secret", "", "", ""}},
		{"import", func() error {
			_, err := c.Import("dev", []byte("A=1"), "env", []string{"x"}, true)
			return err
		}, seen{"POST", "/api/v1/workspaces/dev/import", "format=env&overwrite=true&tag=x", "Bearer epk_secret", "text/plain", "A=1", ""}},
		{"backup", func() error { _, err := c.Backup("pp"); return err },
			seen{"POST", "/api/v1/backup", "", "Bearer epk_secret", "application/json", `{"passphrase":"pp"}`, ""}},
		{"restore", func() error { return c.Restore([]byte("BLOB"), "pp") },
			seen{"POST", "/api/v1/restore", "", "Bearer epk_secret", "application/octet-stream", "BLOB", "pp"}},
		{"audit", func() error {
			_, err := c.Audit(AuditFilter{Since: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC), User: "u", Limit: 5})
			return err
		}, seen{"GET", "/api/v1/audit", "limit=5&since=2026-01-02T03%3A04%3A05Z&user=u", "Bearer epk_secret", "", "", ""}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got = seen{}
			if err := tc.do(); err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Fatalf("got  %+v\nwant %+v", got, tc.want)
			}
		})
	}
	if c.ServerVersion() != "9.9.9" {
		t.Fatalf("ServerVersion = %q", c.ServerVersion())
	}
	it, created, err := c.PutItem("dev", "K", wire.PutItem{Value: "v"})
	if err != nil || !created || it.Key != "k" {
		t.Fatalf("PutItem: %v %v %v", it, created, err)
	}
}

func TestAPIErrorParsing(t *testing.T) {
	tests := []struct {
		name   string
		status int
		body   string
		want   APIError
	}{
		{"wire error", 403, `{"error":{"code":"forbidden","message":"read-only token"}}`, APIError{403, "forbidden", "read-only token"}},
		{"not json", 502, `<html>bad gateway</html>`, APIError{502, "", "Bad Gateway"}},
		{"redirect", 301, ``, APIError{301, "", "unexpected redirect from server (check the server address and scheme)"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if tc.status == 301 {
					w.Header().Set("Location", "http://evil.example/")
				}
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()
			c, _ := New(config.Resolved{Server: srv.URL, Token: "t"})
			_, err := c.Ping()
			var ae *APIError
			if !errors.As(err, &ae) || *ae != tc.want {
				t.Fatalf("got %#v (%v), want %#v", ae, err, tc.want)
			}
		})
	}
}

func TestErrorsNeverCarryValuesOrPaths(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		jsonReply(w, 404, wire.ErrorBody{Error: wire.ErrorDetail{Code: "not_found", Message: "item not found"}})
	}))
	_, err0 := New(config.Resolved{Server: srv.URL})
	if err0 != nil {
		t.Fatal(err0)
	}
	c, _ := New(config.Resolved{Server: srv.URL, Token: "epk_TOPSECRET"})
	_, _, err := c.PutItem("dev", "KEY", wire.PutItem{Value: "hunter2-VALUE"})
	if err == nil || strings.Contains(err.Error(), "hunter2") || strings.Contains(err.Error(), "TOPSECRET") {
		t.Fatalf("bad error: %v", err)
	}
	srv.Close()
	c.HTTP.CloseIdleConnections()
	_, _, err = c.PutItem("dev", "KEY", wire.PutItem{Value: "hunter2-VALUE"})
	if err == nil {
		t.Fatal("expected conn error")
	}
	for _, bad := range []string{"hunter2", "TOPSECRET", "/items/KEY", "api/v1"} {
		if strings.Contains(err.Error(), bad) {
			t.Fatalf("error %q leaks %q", err, bad)
		}
	}
	if !IsUnreachable(err) {
		t.Fatalf("closed server should be unreachable: %T %v", err, err)
	}
}

func TestBadServerReply(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("hello")) }))
	defer srv.Close()
	c, _ := New(config.Resolved{Server: srv.URL})
	if _, err := c.Version(); err == nil {
		t.Fatal("non-envpin reply accepted")
	}
}

func TestProbe(t *testing.T) {
	plain := httptest.NewServer(versionHandler())
	defer plain.Close()
	tlsSrv := httptest.NewTLSServer(versionHandler())
	defer tlsSrv.Close()
	fp := Fingerprint(tlsSrv.Certificate().Raw)
	hp := func(s *httptest.Server) (string, int) {
		h, p, _ := net.SplitHostPort(strings.TrimPrefix(strings.TrimPrefix(s.URL, "https://"), "http://"))
		n := 0
		for _, ch := range p {
			n = n*10 + int(ch-'0')
		}
		return h, n
	}

	t.Run("plain http detected", func(t *testing.T) {
		h, p := hp(plain)
		r, err := Probe(h, p, "auto", "")
		if err != nil || r.Scheme != "http" || r.Fingerprint != "" || r.Version.Server != "1.2.3" {
			t.Fatalf("%+v %v", r, err)
		}
	})
	t.Run("self-signed https reports fingerprint", func(t *testing.T) {
		h, p := hp(tlsSrv)
		r, err := Probe(h, p, "", "")
		if err != nil || r.Scheme != "https" || r.Trusted || r.Fingerprint != fp {
			t.Fatalf("%+v %v", r, err)
		}
	})
	t.Run("known pin is trusted", func(t *testing.T) {
		h, p := hp(tlsSrv)
		r, err := Probe(h, p, "https", fp)
		if err != nil || r.Scheme != "https" || r.Fingerprint != fp {
			t.Fatalf("%+v %v", r, err)
		}
	})
	t.Run("wrong known pin reports the new fingerprint", func(t *testing.T) {
		h, p := hp(tlsSrv)
		r, err := Probe(h, p, "https", strings.Repeat("00", 32))
		if err != nil || r.Fingerprint != fp {
			t.Fatalf("%+v %v", r, err)
		}
	})
	t.Run("https forced against plain http fails", func(t *testing.T) {
		h, p := hp(plain)
		if _, err := Probe(h, p, "https", ""); err == nil {
			t.Fatal("expected error")
		}
	})
	t.Run("unreachable", func(t *testing.T) {
		l, _ := net.Listen("tcp", "127.0.0.1:0")
		port := l.Addr().(*net.TCPAddr).Port
		l.Close()
		_, err := Probe("127.0.0.1", port, "", "")
		if !IsUnreachable(err) {
			t.Fatalf("want unreachable, got %v", err)
		}
	})
	t.Run("bad scheme", func(t *testing.T) {
		if _, err := Probe("h", 1, "ftp", ""); err == nil {
			t.Fatal("expected error")
		}
	})
}

func TestCanonicalURL(t *testing.T) {
	tests := []struct{ in, want string }{
		{"http://127.0.0.1:7700", "http://127.0.0.1:7700"},
		{"HTTP://127.0.0.1:7700", "http://127.0.0.1:7700"},
		{"http://127.0.0.1:7700/", "http://127.0.0.1:7700"},
		{"http://127.0.0.1:7700//", "http://127.0.0.1:7700"},
		{" \thttp://127.0.0.1:7700 \n", "http://127.0.0.1:7700"},
		{"http://[::ffff:127.0.0.1]:7700", "http://127.0.0.1:7700"},
		{"http://[::FFFF:7f00:1]:7700", "http://127.0.0.1:7700"},
		{"https://LOCALHOST:7700", "https://localhost:7700"},
		{"https://localhost.:7700/", "https://localhost:7700"},
		{"HTTPS://LocalHost.:443", "https://localhost"},
		{"http://example.com:80", "http://example.com"},
		{"https://[::1]:7700", "https://[::1]:7700"},
		{"https://[0:0:0:0:0:0:0:1]:7700/", "https://[::1]:7700"},
		{"https://host:7700/base/", "https://host:7700/base"},
		{"127.0.0.1:7700", "127.0.0.1:7700"}, // not a URL: only trimmed and lowercased
		{"", ""},
	}
	for _, tc := range tests {
		if got := CanonicalURL(tc.in); got != tc.want {
			t.Errorf("CanonicalURL(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
	// different servers stay different
	for _, pair := range [][2]string{
		{"http://localhost:7700", "http://127.0.0.1:7700"},
		{"http://127.0.0.1:7700", "https://127.0.0.1:7700"},
		{"http://127.0.0.1:7700", "http://127.0.0.1:7701"},
		{"http://a.example", "http://b.example"},
	} {
		if CanonicalURL(pair[0]) == CanonicalURL(pair[1]) {
			t.Errorf("%q and %q must differ", pair[0], pair[1])
		}
	}
}
