package cli

import (
	"strings"
	"testing"
)

// A pinned TLS server that now answers only plain HTTP must never be accepted by the
// automatic scheme detection (downgrade), with or without --yes.
func TestConfigureRefusesAutoDowngradeFromPinnedTLS(t *testing.T) {
	_, srv := t09Start(t) // plain HTTP fake API
	h, p := t09HostPort(t, srv.URL)
	pin := strings.Repeat("ab", 32)
	pinned := "https://" + h + ":" + p

	setup := func(t *testing.T) string {
		cfg := t09Env(t, pinned, t09Token)
		c := t09LoadCfg(t, cfg)
		c.TLSFingerprint = pin
		if err := c.Save(); err != nil {
			t.Fatal(err)
		}
		return cfg
	}

	for _, args := range [][]string{
		{"configure", "--host", h, "--port", p, "--yes"},
		{"configure", "--host", h, "--port", p, "--scheme", "auto", "--yes"},
		{"configure", "--host", h, "--port", p},
	} {
		cfg := setup(t)
		_, _, err := t09Run(t, "y\nyes\n", args...)
		if err == nil || !strings.Contains(err.Error(), "refusing to downgrade") || !strings.Contains(err.Error(), "--scheme http") {
			t.Fatalf("%v: want downgrade refusal, got %v", args, err)
		}
		got := t09LoadCfg(t, cfg)
		if got.TLSFingerprint != pin || got.Server != pinned {
			t.Fatalf("%v: config changed: %+v", args, got)
		}
	}

	// An explicit --scheme http is a deliberate choice: allowed, with a warning, pin removed.
	cfg := setup(t)
	_, errs := t09MustRun(t, "", "configure", "--host", h, "--port", p, "--scheme", "http", "--yes")
	if !strings.Contains(errs, "removes the TLS certificate you pinned") {
		t.Fatalf("no pin-removal warning:\n%s", errs)
	}
	if got := t09LoadCfg(t, cfg); got.TLSFingerprint != "" || !strings.HasPrefix(got.Server, "http://") {
		t.Fatalf("explicit http: %+v", got)
	}
}

// A saved https:// server WITHOUT a pin (CA-trusted earlier) must not be downgraded either.
func TestConfigureRefusesAutoDowngradeFromUnpinnedHTTPS(t *testing.T) {
	_, srv := t09Start(t)
	h, p := t09HostPort(t, srv.URL)
	for _, saved := range []string{"https://" + h + ":" + p, "  HTTPS://" + h + ":" + p + "/ "} {
		cfg := t09Env(t, saved, t09Token)
		_, _, err := t09Run(t, "yes\n", "configure", "--host", h, "--port", p, "--yes")
		if err == nil || !strings.Contains(err.Error(), "refusing to downgrade") {
			t.Fatalf("saved %q: want downgrade refusal, got %v", saved, err)
		}
		if got := t09LoadCfg(t, cfg); got.Server != saved {
			t.Fatalf("config changed: %+v", got)
		}
	}
	// A previously plain-HTTP config is not affected.
	cfg := t09Env(t, "http://"+h+":"+p, t09Token)
	t09MustRun(t, "", "configure", "--host", h, "--port", p, "--yes")
	if got := t09LoadCfg(t, cfg); !strings.HasPrefix(got.Server, "http://") {
		t.Fatalf("http config: %+v", got)
	}
}

func TestServerLabelNeverBlank(t *testing.T) {
	if serverLabel("") == "" || serverLabel("  ") == "" {
		t.Fatal("blank server label")
	}
	if got := serverLabel("https://h\x1b[31m:1"); strings.ContainsRune(got, 0x1b) {
		t.Fatalf("not sanitized: %q", got)
	}
}
