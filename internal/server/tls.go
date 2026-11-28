package server

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"time"

	"github.com/kernelv5/envpin/internal/secfile"
)

// Self-signed certificate lifetime. Clients pin the fingerprint, so a long life avoids
// breaking pins; the cert is regenerated only once it has expired.
const selfSignedLifetime = 10 * 365 * 24 * time.Hour

// Names of the generated files inside <DataDir>/tls.
const (
	certName = "cert.pem"
	keyName  = "key.pem"
)

// Fingerprint returns the SHA-256 (lowercase hex) of a DER certificate.
func fingerprint(der []byte) string {
	sum := sha256.Sum256(der)
	return hex.EncodeToString(sum[:])
}

// loadTLS returns the TLS config for the options: the user's certificate, or a
// self-signed one that is generated on first run and reused afterwards.
func loadTLS(o Options, extraIPs []net.IP) (*tls.Config, string, error) {
	certFile, keyFile := o.CertFile, o.KeyFile
	if (certFile == "") != (keyFile == "") {
		return nil, "", errors.New("TLS: cert file and key file must be set together")
	}
	var cert tls.Certificate
	var err error
	if certFile != "" {
		cert, err = tls.LoadX509KeyPair(certFile, keyFile)
		if err != nil {
			return nil, "", fmt.Errorf("TLS: cannot load certificate %s and key %s: %w", certFile, keyFile, err)
		}
	} else {
		if o.DataDir == "" {
			return nil, "", errors.New("TLS: a data directory is required to store the self-signed certificate")
		}
		cert, err = selfSigned(filepath.Join(o.DataDir, "tls"), extraIPs, time.Now())
		if err != nil {
			return nil, "", err
		}
	}
	if len(cert.Certificate) == 0 {
		return nil, "", errors.New("TLS: certificate file contains no certificate")
	}
	cfg := &tls.Config{
		MinVersion:   tls.VersionTLS12,
		Certificates: []tls.Certificate{cert},
	}
	return cfg, fingerprint(cert.Certificate[0]), nil
}

// selfSigned loads <dir>/cert.pem + key.pem when present and still valid, otherwise
// generates a new ECDSA P-256 pair (key written owner-only).
func selfSigned(dir string, extraIPs []net.IP, now time.Time) (tls.Certificate, error) {
	certPath, keyPath := filepath.Join(dir, certName), filepath.Join(dir, keyName)
	if c, err := tls.LoadX509KeyPair(certPath, keyPath); err == nil && len(c.Certificate) > 0 {
		if leaf, perr := x509.ParseCertificate(c.Certificate[0]); perr == nil && now.Before(leaf.NotAfter) && !now.Before(leaf.NotBefore) {
			return c, nil
		}
	}
	// Missing, unreadable, mismatched or expired: generate a fresh pair.
	certPEM, keyPEM, err := generateSelfSigned(extraIPs, now)
	if err != nil {
		return tls.Certificate{}, err
	}
	if err := secfile.MkdirAll(dir); err != nil {
		return tls.Certificate{}, fmt.Errorf("TLS: create %s: %w", dir, err)
	}
	// Key first: a crash between the writes leaves a mismatched pair, which is regenerated next start.
	if err := secfile.WriteFile(keyPath, keyPEM); err != nil {
		return tls.Certificate{}, fmt.Errorf("TLS: write %s: %w", keyPath, err)
	}
	if err := secfile.WriteFile(certPath, certPEM); err != nil {
		return tls.Certificate{}, fmt.Errorf("TLS: write %s: %w", certPath, err)
	}
	c, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		return tls.Certificate{}, fmt.Errorf("TLS: generated certificate is unusable: %w", err)
	}
	return c, nil
}

// certHosts returns the SANs for a self-signed certificate: localhost, loopback IPs,
// the host name and every non-loopback interface address (plus extra).
func certHosts(extra []net.IP) (dns []string, ips []net.IP) {
	dns = []string{"localhost"}
	ips = []net.IP{net.IPv4(127, 0, 0, 1), net.IPv6loopback}
	if h, err := os.Hostname(); err == nil && h != "" && h != "localhost" {
		if ip := net.ParseIP(h); ip != nil {
			ips = append(ips, ip)
		} else {
			dns = append(dns, h)
		}
	}
	addrs, _ := net.InterfaceAddrs()
	for _, a := range addrs {
		var ip net.IP
		switch v := a.(type) {
		case *net.IPNet:
			ip = v.IP
		case *net.IPAddr:
			ip = v.IP
		}
		if ip != nil && !ip.IsLoopback() && !ip.IsUnspecified() {
			ips = append(ips, ip)
		}
	}
	for _, ip := range extra {
		if ip != nil && !ip.IsUnspecified() {
			ips = append(ips, ip)
		}
	}
	// De-duplicate IPs.
	seen := map[string]bool{}
	uniq := ips[:0]
	for _, ip := range ips {
		if k := ip.String(); !seen[k] {
			seen[k] = true
			uniq = append(uniq, ip)
		}
	}
	return dns, uniq
}

func generateSelfSigned(extra []net.IP, now time.Time) (certPEM, keyPEM []byte, err error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 126))
	if err != nil {
		return nil, nil, err
	}
	dns, ips := certHosts(extra)
	tmpl := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: "envpin", Organization: []string{"envpin"}},
		NotBefore:             now.Add(-time.Hour),
		NotAfter:              now.Add(selfSignedLifetime),
		KeyUsage:              x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		DNSNames:              dns,
		IPAddresses:           ips,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return nil, nil, err
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, nil, err
	}
	certPEM = pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyPEM = pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER})
	return certPEM, keyPEM, nil
}
