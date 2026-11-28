package client

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"strconv"
	"time"

	"github.com/kernelv5/envpin/internal/wire"
)

// ProbeTimeout bounds each connection attempt made by Probe.
const ProbeTimeout = 5 * time.Second

// ProbeResult describes how an ep server answers at host:port.
type ProbeResult struct {
	Scheme      string // "https" or "http"
	URL         string // Scheme://host:port
	Trusted     bool   // https only: the certificate verifies against the system roots
	Fingerprint string // https, not trusted: SHA-256 hex of the server's leaf certificate
	Version     *wire.Version
}

// Probe finds out how the server at host:port is reachable. scheme is "" / "auto" (try HTTPS,
// then HTTP), "https" or "http". For an HTTPS server whose certificate is not trusted by the
// system (self-signed, unknown CA), the result carries the certificate's SHA-256 fingerprint
// so the caller can ask the user to pin it. pin, if not empty, is an already trusted fingerprint.
func Probe(host string, port int, scheme, pin string) (*ProbeResult, error) {
	addr := net.JoinHostPort(host, strconv.Itoa(port))
	switch scheme {
	case "", "auto", "http", "https":
	default:
		return nil, fmt.Errorf("invalid scheme %q: use http or https", scheme)
	}
	if scheme == "http" {
		return probeHTTP(addr)
	}
	res, err := probeHTTPS(addr, pin)
	if err == nil {
		return res, nil
	}
	if scheme == "https" || IsUnreachable(err) {
		return nil, err
	}
	hres, herr := probeHTTP(addr)
	if herr == nil {
		return hres, nil
	}
	if IsUnreachable(herr) {
		return nil, herr
	}
	return nil, &ConnError{URL: "https://" + addr, Err: fmt.Errorf("not an ep server over https (%v) or http (%v)", unwrapConn(err), unwrapConn(herr))}
}

func unwrapConn(err error) error {
	var ce *ConnError
	if errors.As(err, &ce) {
		return ce.Err
	}
	return err
}

func probeHTTP(addr string) (*ProbeResult, error) {
	c := &Client{BaseURL: "http://" + addr, HTTP: newHTTP(&tls.Config{MinVersion: tls.VersionTLS12}, ProbeTimeout)}
	v, err := c.Version()
	if err != nil {
		return nil, err
	}
	return &ProbeResult{Scheme: "http", URL: c.BaseURL, Version: v}, nil
}

func probeHTTPS(addr, pin string) (*ProbeResult, error) {
	base := "https://" + addr
	// 1. Normal verification against the system roots. A certificate the system trusts
	// is reported as Trusted even when a pin exists (the caller then drops the pin).
	tc, err := tlsConfig("")
	if err != nil {
		return nil, err
	}
	c := &Client{BaseURL: base, HTTP: newHTTP(tc, ProbeTimeout)}
	v, err := c.Version()
	if err == nil {
		return &ProbeResult{Scheme: "https", URL: base, Trusted: true, Version: v}, nil
	}
	if !IsCertError(err) {
		return nil, err
	}
	// 2. Not trusted by the system: does it match the known pin?
	if pin != "" {
		if pc, perr := tlsConfig(pin); perr == nil {
			c := &Client{BaseURL: base, HTTP: newHTTP(pc, ProbeTimeout)}
			if v, err := c.Version(); err == nil {
				return &ProbeResult{Scheme: "https", URL: base, Fingerprint: NormalizeFingerprint(pin), Version: v}, nil
			} else if !IsCertError(err) {
				return nil, err
			}
		}
	}
	// 3. Certificate not trusted: fetch it without verification, only to show its fingerprint.
	// Nothing sensitive is sent (no token) and the caller must pin the fingerprint to use it.
	var leaf []byte
	capture := &tls.Config{
		MinVersion:         tls.VersionTLS12,
		InsecureSkipVerify: true, // #nosec G402 -- probe only; the fingerprint is shown to the user, who decides
		VerifyConnection: func(cs tls.ConnectionState) error {
			if len(cs.PeerCertificates) > 0 {
				leaf = cs.PeerCertificates[0].Raw
			}
			return nil
		},
	}
	c2 := &Client{BaseURL: base, HTTP: newHTTP(capture, ProbeTimeout)}
	v, err = c2.Version()
	if err != nil {
		return nil, err
	}
	if len(leaf) == 0 {
		return nil, &ConnError{URL: base, Err: errors.New("server presented no certificate")}
	}
	return &ProbeResult{Scheme: "https", URL: base, Fingerprint: Fingerprint(leaf), Version: v}, nil
}

// IsCertError reports whether err is a certificate verification failure (including a pin mismatch).
func IsCertError(err error) bool {
	var (
		ua  x509.UnknownAuthorityError
		he  x509.HostnameError
		ci  x509.CertificateInvalidError
		cve *tls.CertificateVerificationError
		pe  *PinError
	)
	return errors.As(err, &ua) || errors.As(err, &he) || errors.As(err, &ci) || errors.As(err, &cve) || errors.As(err, &pe)
}
