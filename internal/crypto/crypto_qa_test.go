package crypto

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kernelv5/envpin/internal/secfile"
)

// ---- Seal / Open ----

func TestQASealOpenEveryByteFlip(t *testing.T) {
	k := mustKey(t)
	aad := []byte("aad")
	ct, err := Seal(k, []byte("hello world"), aad)
	if err != nil {
		t.Fatal(err)
	}
	for i := range ct {
		c := append([]byte{}, ct...)
		c[i] ^= 0x80
		if _, err := Open(k, c, aad); err != ErrDecrypt {
			t.Errorf("flip at byte %d not rejected: %v", i, err)
		}
	}
	// every truncation / extension must fail, never panic
	for n := 0; n < len(ct); n++ {
		if _, err := Open(k, ct[:n], aad); err != ErrDecrypt {
			t.Errorf("truncate %d: %v", n, err)
		}
	}
	if _, err := Open(k, append(append([]byte{}, ct...), 0), aad); err != ErrDecrypt {
		t.Error("extension accepted")
	}
}

func TestQASealEdgeInputs(t *testing.T) {
	k := mustKey(t)
	for _, pt := range [][]byte{nil, {}, {0}, bytes.Repeat([]byte{'x'}, 1<<20+1)} {
		ct, err := Seal(k, pt, nil)
		if err != nil {
			t.Fatal(err)
		}
		got, err := Open(k, ct, []byte{}) // nil vs empty AAD should be equivalent
		if err != nil || !bytes.Equal(got, pt) {
			t.Errorf("len %d: %v", len(pt), err)
		}
	}
	for _, kl := range []int{0, 1, 16, 24, 31, 33, 64} {
		if _, err := Seal(make([]byte, kl), []byte("x"), nil); err == nil {
			t.Errorf("key len %d accepted by Seal", kl)
		}
		if _, err := Open(make([]byte, kl), make([]byte, 100), nil); err == nil || err == ErrDecrypt && kl == 32 {
			t.Errorf("key len %d accepted by Open: %v", kl, err)
		}
	}
	// version byte other than 1
	ct, _ := Seal(k, []byte("x"), nil)
	ct[0] = 2
	if _, err := Open(k, ct, nil); err != ErrDecrypt {
		t.Error("bad version accepted")
	}
}

func TestQAErrDecryptCarriesNoDetail(t *testing.T) {
	k := mustKey(t)
	ct, _ := Seal(k, []byte("TOPSECRETVALUE"), []byte("a"))
	_, err := Open(k, ct, []byte("b"))
	if err == nil || strings.Contains(err.Error(), "TOPSECRET") || err.Error() != "decryption failed" {
		t.Errorf("unexpected error text %v", err)
	}
}

func TestQANonceUniqueness(t *testing.T) {
	k := mustKey(t)
	seen := map[string]bool{}
	for i := 0; i < 20000; i++ {
		ct, _ := Seal(k, []byte("x"), nil)
		n := string(ct[1:13])
		if seen[n] {
			t.Fatalf("nonce repeated after %d seals", i)
		}
		seen[n] = true
	}
}

// ---- Argon2 / password hashing ----

func TestQAVerifyPasswordHostileHashes(t *testing.T) {
	good, _ := HashPassword("pw")
	parts := strings.Split(good, "$")
	cases := []string{
		"", "$", "$$$$$", "$argon2id$v=19$m=8,t=1,p=1$$",
		"$argon2id$v=19$m=0,t=0,p=0$AAAAAAAAAAAA$AAAA",
		"$argon2id$v=19$m=8,t=1,p=0$AAAAAAAAAAAA$AAAA",
		"$argon2id$v=19$m=-1,t=1,p=1$AAAAAAAAAAAA$AAAA",
		"$argon2id$v=19$m=8,t=-1,p=1$AAAAAAAAAAAA$AAAA",
		"$argon2id$v=19$m=8,t=1,p=256$AAAAAAAAAAAA$AAAA",
		"$argon2id$v=19$m=4294967295,t=4294967295,p=255$AAAAAAAAAAAA$AAAA",
		"$argon2id$v=19$m=99999999999999999999,t=1,p=1$AAAAAAAAAAAA$AAAA",
		"$argon2i$v=19$" + parts[3] + "$" + parts[4] + "$" + parts[5],
		"$argon2id$v=16$" + parts[3] + "$" + parts[4] + "$" + parts[5],
		"$argon2id$v=19$" + parts[3] + "$!!!!$" + parts[5],
		"$argon2id$v=19$" + parts[3] + "$" + parts[4] + "$!!!!",
		"$argon2id$v=19$" + parts[3] + "$" + parts[4] + "$",
		good + "$extra",
		strings.ToUpper(good),
	}
	for _, c := range cases {
		func() {
			defer func() {
				if r := recover(); r != nil {
					t.Errorf("panic for %q: %v", c, r)
				}
			}()
			if VerifyPassword("pw", c) {
				t.Errorf("accepted hostile/malformed hash %q", c)
			}
		}()
	}
	if !VerifyPassword("pw", good) {
		t.Fatal("sanity")
	}
	// unicode + very long password
	long := strings.Repeat("é日", 10000)
	h, err := HashPassword(long)
	if err != nil || !VerifyPassword(long, h) || VerifyPassword(long+"x", h) {
		t.Errorf("long unicode pw: %v", err)
	}
}

func TestQAHashPasswordUniqueSalts(t *testing.T) {
	a, _ := HashPassword("same")
	b, _ := HashPassword("same")
	if a == b {
		t.Error("identical hashes for identical passwords: salt reuse")
	}
}

// Hostile blob headers must not be able to demand absurd resources.
func TestQAHostileKDFParamsBounded(t *testing.T) {
	// A 1 GiB / t=64 / 255-lane request from an attacker-supplied backup header.
	hostile := KDFParams{Time: 64, MemoryKiB: 4 * 1024 * 1024, Threads: 255}
	if hostile.valid() {
		t.Errorf("KDF params %+v are accepted by valid(): a crafted backup/hash can force a 4 GiB allocation x 64 passes", hostile)
	}
}

func TestQABlobHeaderFuzz(t *testing.T) {
	pass := []byte("p")
	valid, _ := SealWithPassphrase(pass, []byte("data"))
	// malformed headers that must fail quickly and never panic
	mk := func(tm, mem uint32, th byte, tail int) []byte {
		b := append([]byte{}, blobMagic...)
		b = append(b, blobVersion)
		b = binary.BigEndian.AppendUint32(b, tm)
		b = binary.BigEndian.AppendUint32(b, mem)
		b = append(b, th)
		b = append(b, make([]byte, saltSize)...)
		return append(b, make([]byte, tail)...)
	}
	for _, b := range [][]byte{
		mk(0, 0, 0, 40), mk(1, 8, 0, 40), mk(0, 8, 1, 40), mk(1, 0, 1, 40),
		mk(math.MaxUint32, math.MaxUint32, 255, 40), mk(1, 7, 1, 40),
		mk(1, 8, 2, 40), // memory < 8*threads
		mk(65, 8, 1, 40), mk(1, 4*1024*1024+1, 1, 40),
		valid[:blobHeaderLen], valid[:blobHeaderLen+1], valid[:blobHeaderLen+10], valid[:5], nil, {}, []byte("ETPB"),
	} {
		start := time.Now()
		func() {
			defer func() {
				if r := recover(); r != nil {
					t.Errorf("panic: %v", r)
				}
			}()
			if _, err := OpenWithPassphrase(pass, b); err == nil {
				t.Error("garbage accepted")
			}
		}()
		if time.Since(start) > 5*time.Second {
			t.Errorf("slow rejection %v", time.Since(start))
		}
	}
	// every single-byte change of a real blob must fail (header is AAD)
	for i := 0; i < len(valid); i++ {
		if i >= 5 && i < 9 { // time cost bytes: skip huge-t cases, still must fail
			continue
		}
		if i >= 9 && i < 13 { // memory bytes
			continue
		}
		c := append([]byte{}, valid...)
		c[i] ^= 1
		if _, err := OpenWithPassphrase(pass, c); err == nil {
			t.Errorf("flip at %d accepted", i)
		}
	}
}

func TestQAPassphraseBlobFresh(t *testing.T) {
	a, _ := SealWithPassphrase([]byte("pp"), []byte("same"))
	b, _ := SealWithPassphrase([]byte("pp"), []byte("same"))
	if bytes.Equal(a, b) {
		t.Error("blob deterministic: salt/nonce reuse")
	}
	if bytes.Equal(a[14:30], b[14:30]) {
		t.Error("salt reused")
	}
	// blob contains no plaintext, no passphrase, in any encoding
	secret := []byte("PLAINTEXT-MARKER-12345")
	blob, _ := SealWithPassphrase([]byte("hunter2hunter2"), secret)
	for _, needle := range [][]byte{secret, []byte("hunter2hunter2"), []byte(hex.EncodeToString(secret)), []byte(base64.StdEncoding.EncodeToString(secret))} {
		if bytes.Contains(blob, needle) {
			t.Errorf("blob leaks %q", needle)
		}
	}
	// empty plaintext round trips
	e, err := SealWithPassphrase([]byte("pp"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := OpenWithPassphrase([]byte("pp"), e); err != nil || len(got) != 0 {
		t.Errorf("empty plaintext: %v", err)
	}
	// a Seal() output must not be accepted as a passphrase blob
	k := mustKey(t)
	s, _ := Seal(k, []byte("x"), nil)
	if _, err := OpenWithPassphrase([]byte("x"), s); err == nil {
		t.Error("plain seal accepted as blob")
	}
}

// ---- Password generator ----

func TestQAGeneratePasswordBounds(t *testing.T) {
	for _, l := range []int{math.MinInt, -1, 0, 7, 129, 1000, math.MaxInt} {
		if _, err := GeneratePassword(l, true, true, true); err == nil {
			t.Errorf("length %d accepted", l)
		}
	}
	for _, l := range []int{8, 9, 127, 128} {
		for _, c := range [][3]bool{{true, false, false}, {false, true, false}, {false, false, true}, {true, true, false}, {true, false, true}, {false, true, true}, {true, true, true}} {
			p, err := GeneratePassword(l, c[0], c[1], c[2])
			if err != nil || len(p) != l {
				t.Fatalf("len %d %v: %v %q", l, c, err, p)
			}
			hasL, hasD, hasS := strings.ContainsAny(p, Letters), strings.ContainsAny(p, Digits), strings.ContainsAny(p, Symbols)
			if hasL != c[0] || hasD != c[1] || hasS != c[2] {
				t.Fatalf("classes %v produced %q (L=%v D=%v S=%v)", c, p, hasL, hasD, hasS)
			}
			for _, r := range p {
				if r > 126 || r < 33 {
					t.Fatalf("non-printable char in %q", p)
				}
			}
		}
	}
}

func TestQAGeneratePasswordDistribution(t *testing.T) {
	// 3 classes, min length: all must be present on every call, and the character
	// frequency over the full alphabet should look uniform (chi-square, loose bound).
	alpha := Letters + Digits + Symbols
	counts := map[byte]int{}
	total := 0
	for i := 0; i < 20000; i++ {
		p, err := GeneratePassword(8, true, true, true)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.ContainsAny(p, Letters) || !strings.ContainsAny(p, Digits) || !strings.ContainsAny(p, Symbols) {
			t.Fatalf("missing class: %q", p)
		}
		for j := 0; j < len(p); j++ {
			counts[p[j]]++
			total++
		}
	}
	// Within each class the characters must be uniform (the per-class guarantee skews class
	// totals, but never the characters inside a class).
	for _, cls := range []string{Letters, Digits, Symbols} {
		var tot float64
		for i := 0; i < len(cls); i++ {
			tot += float64(counts[cls[i]])
		}
		exp := tot / float64(len(cls))
		chi := 0.0
		for i := 0; i < len(cls); i++ {
			x := float64(counts[cls[i]]) - exp
			chi += x * x / exp
		}
		// df = len-1; generous bound ~ df + 6*sqrt(2df) + 20
		df := float64(len(cls) - 1)
		if chi > df+6*math.Sqrt(2*df)+20 {
			t.Errorf("class %q biased: chi2=%.1f df=%.0f", cls[:3], chi, df)
		}
	}
	_ = total
	_ = alpha
	// single class: strict chi-square over digits
	dc := map[byte]int{}
	n := 0
	for i := 0; i < 20000; i++ {
		p, _ := GeneratePassword(32, false, true, false)
		for j := 0; j < len(p); j++ {
			dc[p[j]]++
			n++
		}
	}
	e := float64(n) / 10
	chi := 0.0
	for d := byte('0'); d <= '9'; d++ {
		x := float64(dc[d]) - e
		chi += x * x / e
	}
	if chi > 40 { // df=9, p<<0.001
		t.Errorf("digit distribution biased: chi2=%.1f", chi)
	}
}

func TestQAGeneratePasswordNoSymbolsInShellDanger(t *testing.T) {
	// Informational: confirm the symbol set contains no quote/backtick/backslash/space.
	if strings.ContainsAny(Symbols, "'\"`\\ \n") {
		t.Errorf("symbol set contains quoting-hostile chars: %q", Symbols)
	}
}

// ---- Key file ----

func TestQAKeyFileFormats(t *testing.T) {
	dir := t.TempDir()
	k := mustKey(t)
	good := map[string][]byte{
		"raw":            k,
		"hex":            []byte(hex.EncodeToString(k)),
		"hex-lf":         []byte(hex.EncodeToString(k) + "\n"),
		"hex-crlf":       []byte(hex.EncodeToString(k) + "\r\n"),
		"hex-upper":      []byte(strings.ToUpper(hex.EncodeToString(k))),
		"hex-leading-ws": []byte("  " + hex.EncodeToString(k) + " \n\n"),
		"b64std":         []byte(base64.StdEncoding.EncodeToString(k)),
		"b64std-lf":      []byte(base64.StdEncoding.EncodeToString(k) + "\n"),
		"b64raw":         []byte(base64.RawStdEncoding.EncodeToString(k)),
		"b64url":         []byte(base64.URLEncoding.EncodeToString(k)),
		"b64urlraw":      []byte(base64.RawURLEncoding.EncodeToString(k)),
	}
	for name, data := range good {
		p := filepath.Join(dir, name)
		os.WriteFile(p, data, 0o600)
		got, err := ReadKeyFile(p)
		if err != nil || !bytes.Equal(got, k) {
			t.Errorf("%s: err=%v equal=%v", name, err, bytes.Equal(got, k))
		}
	}
	bad := map[string][]byte{
		"empty":       {},
		"ws":          []byte(" \n"),
		"31":          k[:31],
		"33":          append(append([]byte{}, k...), 1),
		"hex63":       []byte(hex.EncodeToString(k)[:63]),
		"hex65":       []byte(hex.EncodeToString(k) + "0"),
		"hex-nonhex":  []byte(strings.Repeat("zz", 32)),
		"b64-16bytes": []byte(base64.StdEncoding.EncodeToString(k[:16])),
		"b64-48bytes": []byte(base64.StdEncoding.EncodeToString(append(append([]byte{}, k...), k[:16]...))),
		"text":        []byte("hello"),
		"huge":        bytes.Repeat([]byte("A"), 5<<20),
	}
	for name, data := range bad {
		p := filepath.Join(dir, "bad-"+name)
		os.WriteFile(p, data, 0o600)
		if got, err := ReadKeyFile(p); err == nil {
			t.Errorf("%s accepted as key (%d bytes)", name, len(got))
		}
	}
	if _, err := ReadKeyFile(filepath.Join(dir, "missing")); err == nil {
		t.Error("missing file ok")
	}
	if _, err := ReadKeyFile(dir); err == nil {
		t.Error("directory ok")
	}
}

func TestQAKeyFileErrorsDoNotLeakKey(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "k")
	secret := strings.Repeat("ab", 31) // 62 hex chars: invalid, must not be echoed
	os.WriteFile(p, []byte(secret), 0o600)
	_, err := ReadKeyFile(p)
	if err == nil || strings.Contains(err.Error(), secret) || strings.Contains(err.Error(), "abab") {
		t.Errorf("error echoes key material: %v", err)
	}
}

func TestQAKeyFileCreatedOnce(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "a", "b", "master.key")
	k1, created, err := LoadOrCreateKeyFile(p)
	if err != nil || !created {
		t.Fatal(err)
	}
	raw1, _ := os.ReadFile(p)
	k2, created, err := LoadOrCreateKeyFile(p)
	if err != nil || created || !bytes.Equal(k1, k2) {
		t.Fatal("not reused")
	}
	raw2, _ := os.ReadFile(p)
	if !bytes.Equal(raw1, raw2) {
		t.Error("key file rewritten on reuse")
	}
	// no key material duplicated in temp files
	ents, _ := os.ReadDir(filepath.Dir(p))
	if len(ents) != 1 {
		t.Errorf("stray files: %v", ents)
	}
	// two different paths -> two different keys (no shared default)
	k3, _, _ := LoadOrCreateKeyFile(filepath.Join(dir, "other.key"))
	if bytes.Equal(k1, k3) {
		t.Error("two key files share the same key")
	}
	// parent dir is private
	if ok, err := secfile.IsPrivate(filepath.Dir(p)); err != nil || !ok {
		t.Errorf("parent dir not private: %v %v", ok, err)
	}
	// existing corrupt file: error, never silently regenerated/overwritten
	bad := filepath.Join(dir, "corrupt.key")
	os.WriteFile(bad, []byte("garbage"), 0o600)
	if _, created, err := LoadOrCreateKeyFile(bad); err == nil || created {
		t.Error("corrupt key file silently accepted/replaced")
	}
	if b, _ := os.ReadFile(bad); string(b) != "garbage" {
		t.Error("corrupt key file was overwritten")
	}
	// zero-length existing file
	z := filepath.Join(dir, "zero.key")
	os.WriteFile(z, nil, 0o600)
	if _, created, err := LoadOrCreateKeyFile(z); err == nil || created {
		t.Error("empty key file accepted/replaced")
	}
}

// Concurrent first-run: every caller must end up with the key that is on disk.
func TestQAKeyFileConcurrentCreate(t *testing.T) {
	for round := 0; round < 20; round++ {
		p := filepath.Join(t.TempDir(), "master.key")
		const n = 8
		keys := make([][]byte, n)
		errs := make([]error, n)
		var wg sync.WaitGroup
		start := make(chan struct{})
		for i := 0; i < n; i++ {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				<-start
				keys[i], _, errs[i] = LoadOrCreateKeyFile(p)
			}(i)
		}
		close(start)
		wg.Wait()
		onDisk, err := ReadKeyFile(p)
		if err != nil {
			t.Fatal(err)
		}
		for i := 0; i < n; i++ {
			if errs[i] != nil {
				t.Errorf("round %d caller %d: %v", round, i, errs[i])
				continue
			}
			if !bytes.Equal(keys[i], onDisk) {
				t.Errorf("round %d: caller %d got a key different from the one on disk (data encrypted with it becomes unrecoverable)", round, i)
				return
			}
		}
	}
}

func TestQAKeyFilePermissions(t *testing.T) {
	p := filepath.Join(t.TempDir(), "d", "master.key")
	if _, _, err := LoadOrCreateKeyFile(p); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS == "windows" {
		out, err := exec.Command("icacls", p).CombinedOutput()
		if err != nil {
			t.Fatalf("icacls: %v %s", err, out)
		}
		s := string(out)
		t.Logf("icacls file:\n%s", s)
		who, _ := exec.Command("whoami").Output()
		me := strings.TrimSpace(string(who))
		lines := 0
		for _, l := range strings.Split(s, "\n") {
			l = strings.TrimSpace(l)
			if l == "" || strings.HasPrefix(l, "Successfully") {
				continue
			}
			l = strings.TrimPrefix(l, p)
			l = strings.TrimSpace(l)
			lines++
			if !strings.HasPrefix(strings.ToLower(l), strings.ToLower(me)) {
				t.Errorf("unexpected ACE: %q", l)
			}
			if strings.Contains(l, "(I)") {
				t.Errorf("inherited ACE present: %q", l)
			}
		}
		if lines != 1 {
			t.Errorf("want exactly 1 ACE, got %d", lines)
		}
		return
	}
	fi, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Errorf("key file mode %v", fi.Mode().Perm())
	}
	di, _ := os.Stat(filepath.Dir(p))
	if di.Mode().Perm() != 0o700 {
		t.Errorf("key dir mode %v", di.Mode().Perm())
	}
}

// Wipe / equal utilities
func TestQAWipeEqual(t *testing.T) {
	b := []byte("abc")
	Wipe(b)
	if !bytes.Equal(b, []byte{0, 0, 0}) {
		t.Error("not wiped")
	}
	Wipe(nil)
	if Equal([]byte("a"), []byte("ab")) || !Equal(nil, []byte{}) {
		t.Error("Equal semantic")
	}
}

// Opt-in measurement (QA_HEAVY=1): cost of opening a crafted blob header.
func TestQAHostileBlobCost(t *testing.T) {
	if os.Getenv("QA_HEAVY") == "" {
		t.Skip("set QA_HEAVY=1")
	}
	b := append([]byte{}, blobMagic...)
	b = append(b, blobVersion)
	b = binary.BigEndian.AppendUint32(b, 3)
	b = binary.BigEndian.AppendUint32(b, 1024*1024) // 1 GiB
	b = append(b, 4)
	b = append(b, make([]byte, saltSize+60)...)
	start := time.Now()
	_, err := OpenWithPassphrase([]byte("x"), b)
	t.Logf("1 GiB header: err=%v after %v", err, time.Since(start))
}

func TestQAKDFBoundsRound2(t *testing.T) {
	if err := DefaultKDF.Validate(); err != nil {
		t.Fatalf("DefaultKDF invalid: %v", err)
	}
	ok := []KDFParams{{1, 8, 1}, {16, 1024 * 1024, 16}, {3, 64 * 1024, 4}, {1, 128, 16}}
	bad := []KDFParams{
		{0, 64 * 1024, 4}, {17, 64 * 1024, 4}, {3, 64 * 1024, 0}, {3, 64 * 1024, 17}, {3, 64 * 1024, 255},
		{3, 1024*1024 + 1, 4}, {3, 4 * 1024 * 1024, 4}, {3, 0, 1}, {3, 7, 1}, {3, 127, 16}, {1<<32 - 1, 1<<32 - 1, 255},
	}
	for _, p := range ok {
		if err := p.Validate(); err != nil {
			t.Errorf("%+v rejected: %v", p, err)
		}
	}
	for _, p := range bad {
		if err := p.Validate(); err == nil {
			t.Errorf("%+v accepted", p)
		}
	}
	// Blob header / PHC string using the now-forbidden values fails fast, no allocation.
	b := append([]byte{}, blobMagic...)
	b = append(b, blobVersion)
	b = binary.BigEndian.AppendUint32(b, 3)
	b = binary.BigEndian.AppendUint32(b, 2*1024*1024)
	b = append(b, 4)
	b = append(b, make([]byte, saltSize+60)...)
	start := time.Now()
	if _, err := OpenWithPassphrase([]byte("x"), b); err == nil || time.Since(start) > time.Second {
		t.Errorf("2 GiB header: err=%v after %v", err, time.Since(start))
	}
	if VerifyPassword("x", "$argon2id$v=19$m=2097152,t=3,p=4$AAAAAAAAAAAAAAAA$AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA") {
		t.Error("2 GiB hash accepted")
	}
	// Existing-format artifacts still work.
	h, _ := HashPassword("pw")
	if !VerifyPassword("pw", h) {
		t.Error("hash from DefaultKDF no longer verifies")
	}
	blob, _ := SealWithPassphrase([]byte("pp"), []byte("d"))
	if got, err := OpenWithPassphrase([]byte("pp"), blob); err != nil || string(got) != "d" {
		t.Errorf("blob: %v", err)
	}
	// A blob written with the max allowed memory still opens (boundary, 1 GiB: skip unless QA_HEAVY).
}
