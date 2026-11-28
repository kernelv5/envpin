package crypto

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"strings"

	"golang.org/x/crypto/argon2"
)

// KDFParams are Argon2id cost parameters.
type KDFParams struct {
	Time      uint32
	MemoryKiB uint32
	Threads   uint8
}

// DefaultKDF follows RFC 9106's second recommended option (64 MiB, t=3, p=4).
var DefaultKDF = KDFParams{Time: 3, MemoryKiB: 64 * 1024, Threads: 4}

const saltSize = 16

// Upper bounds protect against hostile blobs/hashes (e.g. a crafted backup file)
// demanding absurd resources. They leave ample room above DefaultKDF.
const (
	maxTime    = 16
	maxTagLen  = 1 << 16     // longest stored hash tag VerifyPassword accepts
	maxMemKiB  = 1024 * 1024 // 1 GiB
	maxThreads = 16
)

func (p KDFParams) valid() bool {
	return p.Time >= 1 && p.Time <= maxTime &&
		p.Threads >= 1 && p.Threads <= maxThreads &&
		p.MemoryKiB >= 8*uint32(p.Threads) && p.MemoryKiB <= maxMemKiB
}

// Validate rejects parameters that are zero (argon2 would panic) or demand
// unreasonable resources (they may come from a file an attacker can edit).
func (p KDFParams) Validate() error {
	if !p.valid() {
		return fmt.Errorf("invalid Argon2id parameters (time 1-%d, threads 1-%d, memory up to %d KiB)", maxTime, maxThreads, maxMemKiB)
	}
	return nil
}

// NewSalt returns a random 16-byte salt.
func NewSalt() ([]byte, error) { return RandomBytes(saltSize) }

// DeriveKey derives a 256-bit key from a passphrase with Argon2id.
func DeriveKey(pass, salt []byte, p KDFParams) []byte {
	return argon2.IDKey(pass, salt, p.Time, p.MemoryKiB, p.Threads, KeySize)
}

// HashPassword returns a PHC-format Argon2id hash:
// $argon2id$v=19$m=65536,t=3,p=4$<salt b64>$<hash b64>
func HashPassword(pw string) (string, error) {
	if pw == "" {
		return "", errors.New("password must not be empty")
	}
	salt, err := NewSalt()
	if err != nil {
		return "", err
	}
	p := DefaultKDF
	h := DeriveKey([]byte(pw), salt, p)
	enc := base64.RawStdEncoding
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version, p.MemoryKiB, p.Time, p.Threads, enc.EncodeToString(salt), enc.EncodeToString(h)), nil
}

// VerifyPassword checks pw against a hash from HashPassword in constant time.
// Malformed hashes simply fail.
func VerifyPassword(pw, encoded string) bool {
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 || parts[1] != "argon2id" || parts[2] != fmt.Sprintf("v=%d", argon2.Version) {
		return false
	}
	var p KDFParams
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &p.MemoryKiB, &p.Time, &p.Threads); err != nil || !p.valid() {
		return false
	}
	enc := base64.RawStdEncoding
	salt, err := enc.DecodeString(parts[4])
	if err != nil || len(salt) < 8 {
		return false
	}
	want, err := enc.DecodeString(parts[5])
	// The stored tag is 32 bytes; the cap only keeps the length conversion provably in range.
	n := len(want)
	if err != nil || n == 0 || n > maxTagLen {
		return false
	}
	got := argon2.IDKey([]byte(pw), salt, p.Time, p.MemoryKiB, p.Threads, uint32(n))
	return Equal(got, want)
}

// Passphrase blob layout (all integers big-endian):
//
//	magic "ETPB" | version(1) | time(4) | memoryKiB(4) | threads(1) | salt(16) | Seal(...)
//
// The header is used as AAD so it cannot be altered.
var blobMagic = []byte("ETPB")

const blobVersion byte = 1
const blobHeaderLen = 4 + 1 + 4 + 4 + 1 + saltSize

// SealWithPassphrase encrypts plaintext under a key derived from pass (Argon2id + AES-256-GCM).
// The result is self-describing and safe to store anywhere.
func SealWithPassphrase(pass, plaintext []byte) ([]byte, error) {
	if len(pass) == 0 {
		return nil, errors.New("passphrase must not be empty")
	}
	salt, err := NewSalt()
	if err != nil {
		return nil, err
	}
	p := DefaultKDF
	hdr := make([]byte, 0, blobHeaderLen)
	hdr = append(hdr, blobMagic...)
	hdr = append(hdr, blobVersion)
	hdr = binary.BigEndian.AppendUint32(hdr, p.Time)
	hdr = binary.BigEndian.AppendUint32(hdr, p.MemoryKiB)
	hdr = append(hdr, p.Threads)
	hdr = append(hdr, salt...)
	key := DeriveKey(pass, salt, p)
	defer Wipe(key)
	ct, err := Seal(key, plaintext, hdr)
	if err != nil {
		return nil, err
	}
	return append(hdr, ct...), nil
}

// ErrNotPassphraseBlob means the data was not produced by SealWithPassphrase.
var ErrNotPassphraseBlob = errors.New("not an envpin encrypted file")

// IsPassphraseBlob reports whether b starts with the passphrase blob header.
func IsPassphraseBlob(b []byte) bool {
	return len(b) > blobHeaderLen && bytes.Equal(b[:4], blobMagic) && b[4] == blobVersion
}

// OpenWithPassphrase decrypts a blob from SealWithPassphrase. A wrong passphrase returns ErrDecrypt.
func OpenWithPassphrase(pass, blob []byte) ([]byte, error) {
	if !IsPassphraseBlob(blob) {
		return nil, ErrNotPassphraseBlob
	}
	hdr := blob[:blobHeaderLen]
	p := KDFParams{
		Time:      binary.BigEndian.Uint32(hdr[5:9]),
		MemoryKiB: binary.BigEndian.Uint32(hdr[9:13]),
		Threads:   hdr[13],
	}
	if !p.valid() {
		return nil, ErrDecrypt
	}
	salt := hdr[14:blobHeaderLen]
	key := DeriveKey(pass, salt, p)
	defer Wipe(key)
	return Open(key, blob[blobHeaderLen:], hdr)
}
