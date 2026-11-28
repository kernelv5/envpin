// Package crypto holds every cryptographic primitive envpin uses:
// AES-256-GCM sealing, Argon2id key derivation and password hashing,
// passphrase-sealed blobs (backups), master key files and password generation.
// Nothing outside this package should touch crypto/aes, crypto/cipher or argon2 directly.
package crypto

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/subtle"
	"errors"
	"fmt"
)

// KeySize is the size of every symmetric key (AES-256).
const KeySize = 32

const sealVersion byte = 1

// ErrDecrypt is returned for any authentication or decryption failure.
// It deliberately carries no detail.
var ErrDecrypt = errors.New("decryption failed")

// RandomBytes returns n bytes from crypto/rand.
func RandomBytes(n int) ([]byte, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return nil, fmt.Errorf("crypto/rand: %w", err)
	}
	return b, nil
}

// NewKey returns a fresh random 256-bit key.
func NewKey() ([]byte, error) { return RandomBytes(KeySize) }

func newGCM(key []byte) (cipher.AEAD, error) {
	if len(key) != KeySize {
		return nil, fmt.Errorf("crypto: key must be %d bytes, got %d", KeySize, len(key))
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

// Seal encrypts plaintext with AES-256-GCM. aad is authenticated but not stored;
// the same aad must be given to Open. Output: version(1) | nonce(12) | ciphertext+tag.
func Seal(key, plaintext, aad []byte) ([]byte, error) {
	gcm, err := newGCM(key)
	if err != nil {
		return nil, err
	}
	nonce, err := RandomBytes(gcm.NonceSize())
	if err != nil {
		return nil, err
	}
	out := make([]byte, 0, 1+len(nonce)+len(plaintext)+gcm.Overhead())
	out = append(out, sealVersion)
	out = append(out, nonce...)
	return gcm.Seal(out, nonce, plaintext, aad), nil
}

// Open reverses Seal. Any tampering, wrong key or wrong aad returns ErrDecrypt.
func Open(key, sealed, aad []byte) ([]byte, error) {
	gcm, err := newGCM(key)
	if err != nil {
		return nil, err
	}
	ns := gcm.NonceSize()
	if len(sealed) < 1+ns+gcm.Overhead() || sealed[0] != sealVersion {
		return nil, ErrDecrypt
	}
	pt, err := gcm.Open(nil, sealed[1:1+ns], sealed[1+ns:], aad)
	if err != nil {
		return nil, ErrDecrypt
	}
	return pt, nil
}

// Equal compares two byte slices in constant time.
func Equal(a, b []byte) bool { return subtle.ConstantTimeCompare(a, b) == 1 }

// Wipe overwrites b with zeros. Best effort: Go may have copied the data elsewhere.
func Wipe(b []byte) {
	for i := range b {
		b[i] = 0
	}
}
