package client

import (
	"crypto/x509"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/kernelv5/envpin/internal/wire"
)

func versionServer() *httptest.Server {
	return httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(wire.Version{Server: "1.0.0", API: "v1", MinCLI: "1.0.0", TLS: true})
	}))
}

func hostPort(t *testing.T, raw string) (string, int) {
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	p, _ := strconv.Atoi(u.Port())
	return u.Hostname(), p
}

// A certificate the system trusts is reported as Trusted even when an (old) pin exists,
// so `configure` drops the pin instead of demanding a re-trust.
func TestProbeSystemTrustedBeatsPin(t *testing.T) {
	srv := versionServer()
	defer srv.Close()
	pool := x509.NewCertPool()
	pool.AddCert(srv.Certificate())
	rootCAs = pool
	defer func() { rootCAs = nil }()

	h, p := hostPort(t, srv.URL)
	stalePin := strings.Repeat("ab", 32)
	res, err := Probe(h, p, "auto", stalePin)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Trusted || res.Fingerprint != "" || res.Scheme != "https" {
		t.Fatalf("system-trusted cert with stale pin: %+v", res)
	}
}

// Not trusted by the system: the known pin is accepted, a different one yields the
// presented fingerprint (untrusted) so the caller can apply the re-trust rules.
func TestProbePinAndMismatch(t *testing.T) {
	srv := versionServer()
	defer srv.Close()
	h, p := hostPort(t, srv.URL)
	fp := Fingerprint(srv.Certificate().Raw)

	res, err := Probe(h, p, "auto", fp)
	if err != nil || res.Trusted || res.Fingerprint != fp {
		t.Fatalf("matching pin: %+v %v", res, err)
	}
	res, err = Probe(h, p, "auto", strings.Repeat("cd", 32))
	if err != nil || res.Trusted || res.Fingerprint != fp {
		t.Fatalf("mismatching pin: %+v %v", res, err)
	}
	res, err = Probe(h, p, "auto", "")
	if err != nil || res.Trusted || res.Fingerprint != fp {
		t.Fatalf("no pin: %+v %v", res, err)
	}
}
