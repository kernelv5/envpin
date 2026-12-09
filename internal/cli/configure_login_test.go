package cli

import (
	"strings"
	"testing"

	"github.com/kernelv5/envpin/internal/config"
	"github.com/kernelv5/envpin/internal/version"
)

// `ep configure` sets the address and then logs in, in one run.
func TestConfigureLogsIn(t *testing.T) {
	t.Run("asks for the token and stores it", func(t *testing.T) {
		_, srv := t09Start(t)
		cfg := t09Env(t, "", "")
		h, p := t09HostPort(t, srv.URL)
		out, errs := t09MustRun(t, h+"\n"+p+"\n"+t09Token+"\n", "configure")
		if !strings.Contains(errs, "Token: ") || !strings.Contains(errs, "Press Enter to skip") {
			t.Errorf("no token prompt: %q", errs)
		}
		if !strings.Contains(out, "Logged in as admin (admin) on "+srv.URL) {
			t.Errorf("out: %s", out)
		}
		if strings.Contains(out+errs, t09Token) {
			t.Error("the token was printed")
		}
		if got := t09LoadCfg(t, cfg); got.Server != srv.URL || got.Token != t09Token {
			t.Errorf("cfg: %+v", got)
		}
		t09Private(t, cfg)
	})
	t.Run("empty token skips the login", func(t *testing.T) {
		_, srv := t09Start(t)
		cfg := t09Env(t, "", "")
		h, p := t09HostPort(t, srv.URL)
		out, _ := t09MustRun(t, h+"\n"+p+"\n\n", "configure")
		if !strings.Contains(out, "Next: run `ep login`.") {
			t.Errorf("out: %s", out)
		}
		if got := t09LoadCfg(t, cfg); got.Server != srv.URL || got.Token != "" {
			t.Errorf("cfg: %+v", got)
		}
	})
	t.Run("input that ends before the token skips the login", func(t *testing.T) {
		_, srv := t09Start(t)
		cfg := t09Env(t, "", "")
		h, p := t09HostPort(t, srv.URL)
		out, _ := t09MustRun(t, "", "configure", "--host", h, "--port", p)
		if !strings.Contains(out, "Next: run `ep login`.") || t09LoadCfg(t, cfg).Server != srv.URL {
			t.Errorf("out: %s", out)
		}
	})
	t.Run("a rejected token fails and keeps the address", func(t *testing.T) {
		_, srv := t09Start(t)
		cfg := t09Env(t, "", "")
		h, p := t09HostPort(t, srv.URL)
		_, _, err := t09Run(t, "epk_wrong\n", "configure", "--host", h, "--port", p)
		if err == nil || !strings.Contains(err.Error(), "rejected this token") {
			t.Fatalf("err: %v", err)
		}
		if got := t09LoadCfg(t, cfg); got.Server != srv.URL || got.Token != "" {
			t.Errorf("cfg: %+v", got)
		}
	})
	t.Run("a valid stored token is kept without asking", func(t *testing.T) {
		_, srv := t09Start(t)
		cfg := t09Env(t, "", "")
		_ = (&config.Client{Token: t09Token, Path: cfg}).Save()
		h, p := t09HostPort(t, srv.URL)
		out, errs := t09MustRun(t, "", "configure", "--host", h, "--port", p)
		if !strings.Contains(out, "Already logged in as admin (admin).") || strings.Contains(errs, "Token: ") {
			t.Errorf("out: %s\nerr: %s", out, errs)
		}
		if t09LoadCfg(t, cfg).Token != t09Token {
			t.Error("token lost")
		}
	})
	t.Run("a stored token the server refuses is replaced", func(t *testing.T) {
		_, srv := t09Start(t)
		cfg := t09Env(t, "", "")
		_ = (&config.Client{Token: "epk_old", Path: cfg}).Save()
		h, p := t09HostPort(t, srv.URL)
		out, errs := t09MustRun(t, t09Token+"\n", "configure", "--host", h, "--port", p)
		if !strings.Contains(errs, "saved token is not valid") || !strings.Contains(out, "Logged in as admin") {
			t.Errorf("out: %s\nerr: %s", out, errs)
		}
		if t09LoadCfg(t, cfg).Token != t09Token {
			t.Error("token not replaced")
		}
	})
	t.Run("--yes asks nothing", func(t *testing.T) {
		_, srv := t09Start(t)
		t09Env(t, "", "")
		h, p := t09HostPort(t, srv.URL)
		out, errs := t09MustRun(t, t09Token+"\n", "configure", "--host", h, "--port", p, "--yes")
		if strings.Contains(errs, "Token: ") || !strings.Contains(out, "Next: run `ep login`.") {
			t.Errorf("out: %s\nerr: %s", out, errs)
		}
	})
}

// `ep secret` is the only name of the group; the old plural is not accepted.
func TestSecretCommandNames(t *testing.T) {
	out, _ := t09MustRun(t, "", "secret", "set", "--help")
	if !strings.Contains(out, "ep secret set <KEY>") {
		t.Errorf("ep secret set --help: %s", out)
	}
	if _, _, err := t09Run(t, "", "secrets", "set", "K", "v"); err == nil || !strings.Contains(err.Error(), "unknown command") {
		t.Errorf("ep secrets set: want an unknown command error, got %v", err)
	}
}

// `ep --version` prints the version of this program without contacting a server.
func TestVersionFlag(t *testing.T) {
	out, _ := t09MustRun(t, "", "--version")
	if !strings.HasPrefix(out, "envpin "+version.Version+" (") {
		t.Errorf("ep --version: %q", out)
	}
}
