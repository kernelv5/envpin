package crypto

import (
	"encoding/base64"
	"runtime"
	"strings"
	"testing"

	"golang.org/x/crypto/argon2"
)

// T26 QA: PHC hashes still verify, wrong passwords fail, hostile tags rejected cheaply.
func TestT26QAVerifyPassword(t *testing.T) {
	enc, err := HashPassword("s3cr3t-pw")
	if err != nil {
		t.Fatal(err)
	}
	if !VerifyPassword("s3cr3t-pw", enc) || VerifyPassword("wrong", enc) || VerifyPassword("", enc) {
		t.Fatal("round trip / wrong password")
	}
	// Independently built legacy-style PHC hash (RFC 9106 shape, 32-byte tag, small params).
	salt := []byte("0123456789abcdef")
	tag := argon2.IDKey([]byte("legacy"), salt, 2, 64, 1, 32)
	b := base64.RawStdEncoding
	leg := "$argon2id$v=19$m=64,t=2,p=1$" + b.EncodeToString(salt) + "$" + b.EncodeToString(tag)
	if !VerifyPassword("legacy", leg) || VerifyPassword("legacyX", leg) {
		t.Fatal("legacy hash")
	}
	// Tags of various lengths (16, 64, max) must still verify when correctly computed.
	for _, n := range []uint32{16, 64, 1 << 16} {
		tg := argon2.IDKey([]byte("p"), salt, 1, 64, 1, n)
		e := "$argon2id$v=19$m=64,t=1,p=1$" + b.EncodeToString(salt) + "$" + b.EncodeToString(tg)
		if !VerifyPassword("p", e) {
			t.Errorf("tag len %d rejected", n)
		}
	}
	// Absurd tags: 65537 B, 1 MiB, 16 MiB, plus bad base64. No panic, rejected, little allocation.
	for _, n := range []int{1<<16 + 1, 1 << 20, 16 << 20} {
		e := "$argon2id$v=19$m=64,t=1,p=1$" + b.EncodeToString(salt) + "$" + b.EncodeToString(make([]byte, n))
		var m0, m1 runtime.MemStats
		runtime.ReadMemStats(&m0)
		ok := VerifyPassword("p", e)
		runtime.ReadMemStats(&m1)
		if ok {
			t.Errorf("tag %d accepted", n)
		}
		// decoding the tag itself costs ~n bytes; hashing must NOT allocate a n-byte (or 1GiB) output on top
		if d := m1.TotalAlloc - m0.TotalAlloc; d > uint64(3*n)+1<<20 {
			t.Errorf("tag %d: allocated %d", n, d)
		}
	}
	for _, e := range []string{"", "$", strings.Repeat("$", 5), "$argon2id$v=19$m=64,t=1,p=1$AAAA$!!!"} {
		if VerifyPassword("p", e) {
			t.Errorf("accepted %q", e)
		}
	}
}
