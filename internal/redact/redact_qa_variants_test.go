package redact

import (
	"bytes"
	"fmt"
	"math/rand"
	"strings"
	"testing"
	"time"
)

// QA tests for the encoding-variant support. They are independent of variants_*.go:
// the Windows oracle is a hard-coded table, not the code under test.

func qaStream(t *testing.T, r *Redactor, rng *rand.Rand, in []byte) string {
	t.Helper()
	rec := &recorder{}
	w := r.Writer(rec)
	for pos := 0; pos < len(in); {
		n := 1 + rng.Intn(9)
		if pos+n > len(in) {
			n = len(in) - pos
		}
		if c, err := w.Write(in[pos : pos+n]); err != nil || c != n {
			t.Fatalf("Write = %d,%v want %d", c, err, n)
		}
		pos += n
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return rec.buf.String()
}

// ASCII-only secrets must behave exactly as before, on every platform: New (with variants)
// and newWith(nil) produce identical output for the same input, whole and streamed.
func TestQAVariantsASCIIByteIdentical(t *testing.T) {
	alphas := []string{"ab", "abc", "ab\n", "abc.[]$%", "a"}
	for seed := int64(0); seed < 1500; seed++ {
		rng := rand.New(rand.NewSource(seed))
		alpha := alphas[rng.Intn(len(alphas))]
		var secrets []Secret
		for k := 0; k < 1+rng.Intn(6); k++ {
			secrets = append(secrets, Secret{Key: fmt.Sprintf("K%d", rng.Intn(5)), Value: randStr(rng, alpha, rng.Intn(9))})
		}
		in := randStr(rng, alpha, rng.Intn(150))
		// also some arbitrary high bytes in the input (like a binary / code-page output)
		if rng.Intn(3) == 0 {
			in += "\x84\x94\xe4\xf6\x00a\x00b\x00"
		}
		a, b := New(secrets), newWith(secrets, nil)
		if a.String(in) != b.String(in) {
			t.Fatalf("seed %d: String differs\nsecrets=%q in=%q\nnew=%q\nnil=%q", seed, secrets, in, a.String(in), b.String(in))
		}
		if got, want := qaStream(t, a, rand.New(rand.NewSource(seed)), []byte(in)), qaStream(t, b, rand.New(rand.NewSource(seed)), []byte(in)); got != want {
			t.Fatalf("seed %d: stream differs\nnew=%q\nnil=%q", seed, got, want)
		}
	}
}

// A genuinely non-ASCII value is still redacted in UTF-8 everywhere, whole and in every split.
func TestQAVariantsUTF8NonASCIIStillRedacted(t *testing.T) {
	v := "p\u00e4ssw\u00f6rd-\u65e5\u672c-\U0001F511-secret"
	r := New([]Secret{{"K", v}})
	in := "a " + v + " b " + v[:12] + " c"
	want := "a [REDACTED:K] b " + v[:12] + " c"
	if got := r.String(in); got != want {
		t.Fatalf("String = %q want %q", got, want)
	}
	for i := 0; i <= len(in); i++ {
		rec := &recorder{}
		w := r.Writer(rec)
		w.Write([]byte(in[:i]))
		w.Write([]byte(in[i:]))
		w.Close()
		if rec.buf.String() != want {
			t.Fatalf("split %d: %q want %q", i, rec.buf.String(), want)
		}
	}
}

// Realistic performance with variants enabled: 200 non-ASCII secrets, 10 MB of log-like output.
func TestQAVariantsPerf10MB200NonASCII(t *testing.T) {
	if raceOn {
		t.Skip("timing test skipped under -race")
	}
	rng := rand.New(rand.NewSource(7))
	pool := []rune("\u00e4\u00f6\u00fc\u00e9\u00e8\u00f1\u00e7\u00df\u00c4\u00d6\u00dc")
	var secrets []Secret
	for i := 0; i < 200; i++ {
		var sb strings.Builder
		sb.WriteString("sk-")
		for j := 0; j < 24+rng.Intn(40); j++ {
			if rng.Intn(4) == 0 {
				sb.WriteRune(pool[rng.Intn(len(pool))])
			} else {
				sb.WriteByte("abcdefghijklmnopqrstuvwxyz0123456789"[rng.Intn(36)])
			}
		}
		sb.WriteRune(pool[0])
		secrets = append(secrets, Secret{fmt.Sprintf("KEY_%03d", i), sb.String()})
	}
	t0 := time.Now()
	r := New(secrets)
	t.Logf("New with 200 non-ASCII secrets: %v", time.Since(t0))
	var sb strings.Builder
	for sb.Len() < 10<<20 {
		sb.WriteString("2026-11-25T10:00:00Z INFO request handled path=/api/v1/items status=200 ")
		sb.WriteString(randStr(rng, "abcdefghij klmnopqrstuvwxyz-0123456789", 40))
		if rng.Intn(50) == 0 {
			sb.WriteString(secrets[rng.Intn(200)].Value)
		}
		sb.WriteByte('\n')
	}
	data := []byte(sb.String())
	for _, chunk := range []int{32 << 10, 4096, 64} {
		el, _, mh := timeStream(r, data, chunk)
		t.Logf("200 non-ASCII secrets, %d bytes, chunk %d: %v (max held %d)", len(data), chunk, el, mh)
		if el > perfLimit {
			t.Errorf("chunk %d: %v > %v", chunk, el, perfLimit)
		}
	}
	// output that contains many NUL bytes (UTF-16LE text) must not be slow either
	u16 := make([]byte, 0, 4<<20)
	for len(u16) < 4<<20 {
		for _, c := range "log line with text 12345 \r\n" {
			u16 = append(u16, byte(c), 0)
		}
	}
	el, _, _ := timeStream(r, u16, 4096)
	t.Logf("4 MB UTF-16LE-looking output: %v", el)
	if el > perfLimit {
		t.Errorf("utf16 output: %v > %v", el, perfLimit)
	}
	if bytes.Contains(data, []byte("REDACTED")) {
		t.Fatal("input mutated")
	}
}
