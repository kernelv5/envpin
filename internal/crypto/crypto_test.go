package crypto

import (
	"bytes"
	"encoding/base64"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kernelv5/envpin/internal/secfile"
)

func mustKey(t *testing.T) []byte {
	t.Helper()
	k, err := NewKey()
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func TestSealOpen(t *testing.T) {
	k := mustKey(t)
	pt := []byte("s3cr3t-value")
	aad := []byte("item|default|DB|1|value")
	ct, err := Seal(k, pt, aad)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(ct, pt) {
		t.Fatal("ciphertext contains plaintext")
	}
	got, err := Open(k, ct, aad)
	if err != nil || !bytes.Equal(got, pt) {
		t.Fatalf("round trip: %q %v", got, err)
	}
	ct2, _ := Seal(k, pt, aad)
	if bytes.Equal(ct, ct2) {
		t.Error("nonce reuse: identical ciphertexts")
	}

	tampered := append([]byte{}, ct...)
	tampered[len(tampered)-1] ^= 1
	cases := map[string]func() ([]byte, error){
		"tampered":  func() ([]byte, error) { return Open(k, tampered, aad) },
		"wrong key": func() ([]byte, error) { return Open(mustKey(t), ct, aad) },
		"wrong aad": func() ([]byte, error) { return Open(k, ct, []byte("item|default|OTHER|1|value")) },
		"truncated": func() ([]byte, error) { return Open(k, ct[:10], aad) },
		"empty":     func() ([]byte, error) { return Open(k, nil, aad) },
	}
	for name, f := range cases {
		if _, err := f(); err != ErrDecrypt {
			t.Errorf("%s: got %v, want ErrDecrypt", name, err)
		}
	}
	if _, err := Seal(k[:16], pt, nil); err == nil {
		t.Error("short key accepted")
	}
}

func TestDeriveKeyDeterministic(t *testing.T) {
	p := KDFParams{Time: 1, MemoryKiB: 8 * 1024, Threads: 1}
	salt := []byte("0123456789abcdef")
	a := DeriveKey([]byte("pw"), salt, p)
	b := DeriveKey([]byte("pw"), salt, p)
	c := DeriveKey([]byte("pw2"), salt, p)
	if !bytes.Equal(a, b) || bytes.Equal(a, c) || len(a) != KeySize {
		t.Fatal("DeriveKey not deterministic / not distinct")
	}
}

func TestPasswordHash(t *testing.T) {
	h, err := HashPassword("correct horse")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(h, "$argon2id$v=19$") || strings.Contains(h, "correct horse") {
		t.Fatalf("bad hash format %q", h)
	}
	if !VerifyPassword("correct horse", h) {
		t.Error("correct password rejected")
	}
	for _, bad := range []string{"wrong", "", "correct horse "} {
		if VerifyPassword(bad, h) {
			t.Errorf("wrong password %q accepted", bad)
		}
	}
	for _, malformed := range []string{"", "$argon2id$", "plain", "$argon2id$v=19$m=999999999,t=1,p=1$c2FsdHNhbHQ$aGFzaA"} {
		if VerifyPassword("x", malformed) {
			t.Errorf("malformed hash %q accepted", malformed)
		}
	}
	if _, err := HashPassword(""); err == nil {
		t.Error("empty password hashed")
	}
}

func TestPassphraseBlob(t *testing.T) {
	pt := []byte(`{"DB_PASSWORD":"s3cr3t-value"}`)
	blob, err := SealWithPassphrase([]byte("backup pass"), pt)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(blob, []byte("s3cr3t-value")) || !IsPassphraseBlob(blob) {
		t.Fatal("blob leaks plaintext or bad header")
	}
	got, err := OpenWithPassphrase([]byte("backup pass"), blob)
	if err != nil || !bytes.Equal(got, pt) {
		t.Fatalf("round trip: %v", err)
	}
	if _, err := OpenWithPassphrase([]byte("wrong"), blob); err != ErrDecrypt {
		t.Errorf("wrong passphrase: %v", err)
	}
	hdr := append([]byte{}, blob...)
	hdr[6] ^= 1 // alter time cost: header is AAD
	if _, err := OpenWithPassphrase([]byte("backup pass"), hdr); err == nil {
		t.Error("header tampering not detected")
	}
	if _, err := OpenWithPassphrase([]byte("x"), []byte("not a blob")); err != ErrNotPassphraseBlob {
		t.Errorf("non-blob: %v", err)
	}
	if _, err := SealWithPassphrase(nil, pt); err == nil {
		t.Error("empty passphrase accepted")
	}
}

func TestGeneratePassword(t *testing.T) {
	for _, l := range []int{8, 32, 128} {
		p, err := GeneratePassword(l, true, true, true)
		if err != nil || len(p) != l {
			t.Fatalf("len %d: %q %v", l, p, err)
		}
		if !strings.ContainsAny(p, Letters) || !strings.ContainsAny(p, Digits) || !strings.ContainsAny(p, Symbols) {
			t.Errorf("missing class in %q", p)
		}
	}
	p, _ := GeneratePassword(64, false, true, false)
	if strings.Trim(p, Digits) != "" {
		t.Errorf("digits-only produced %q", p)
	}
	p, _ = GeneratePassword(64, true, true, false)
	if strings.ContainsAny(p, Symbols) {
		t.Errorf("symbols disabled but present: %q", p)
	}
	for _, l := range []int{0, 7, 129} {
		if _, err := GeneratePassword(l, true, true, true); err == nil {
			t.Errorf("length %d accepted", l)
		}
	}
	if _, err := GeneratePassword(16, false, false, false); err == nil {
		t.Error("no classes accepted")
	}
	a, _ := GeneratePassword(32, true, true, true)
	b, _ := GeneratePassword(32, true, true, true)
	if a == b {
		t.Error("two passwords identical")
	}
}

func TestKeyFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "sub", "master.key")
	k1, created, err := LoadOrCreateKeyFile(path)
	if err != nil || !created || len(k1) != KeySize {
		t.Fatalf("create: %v %v", created, err)
	}
	if ok, err := secfile.IsPrivate(path); err != nil || !ok {
		t.Errorf("key file not owner-only: %v %v", ok, err)
	}
	k2, created, err := LoadOrCreateKeyFile(path)
	if err != nil || created || !bytes.Equal(k1, k2) {
		t.Fatalf("reuse: created=%v err=%v equal=%v", created, err, bytes.Equal(k1, k2))
	}

	k := mustKey(t)
	formats := map[string][]byte{
		"raw":       k,
		"hex":       []byte(hex.EncodeToString(k) + "\n"),
		"HEX":       []byte(strings.ToUpper(hex.EncodeToString(k))),
		"b64":       []byte(base64.StdEncoding.EncodeToString(k) + "\r\n"),
		"b64url":    []byte(base64.RawURLEncoding.EncodeToString(k)),
		"too short": []byte("abc"),
	}
	for name, data := range formats {
		p := filepath.Join(dir, name)
		os.WriteFile(p, data, 0o600)
		got, err := ReadKeyFile(p)
		if name == "too short" {
			if err == nil {
				t.Error("short key accepted")
			}
			continue
		}
		if err != nil || !bytes.Equal(got, k) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestVerifyPasswordRejectsOversizedTag(t *testing.T) {
	salt := base64.RawStdEncoding.EncodeToString(make([]byte, 16))
	for _, n := range []int{0, maxTagLen + 1} {
		tag := base64.RawStdEncoding.EncodeToString(make([]byte, n))
		enc := "$argon2id$v=19$m=64,t=1,p=1$" + salt + "$" + tag
		if VerifyPassword("pw", enc) {
			t.Errorf("tag of %d bytes accepted", n)
		}
	}
}
