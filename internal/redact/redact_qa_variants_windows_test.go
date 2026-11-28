//go:build windows

package redact

import (
	"bytes"
	"fmt"
	"math/rand"
	"strings"
	"testing"
	"unicode/utf16"
)

// Independent oracle: byte values of these characters in CP437 and CP850 (identical for the
// set), CP1252 and Latin-1 (byte == code point).
var qaChars = map[rune]byte{
	'\u00e4': 0x84, '\u00f6': 0x94, '\u00fc': 0x81, '\u00e9': 0x82, '\u00e8': 0x8a, '\u00ea': 0x88, '\u00eb': 0x89,
	'\u00e1': 0xa0, '\u00ed': 0xa1, '\u00f3': 0xa2, '\u00fa': 0xa3, '\u00f1': 0xa4, '\u00e7': 0x87, '\u00e0': 0x85,
	'\u00e2': 0x83, '\u00f9': 0x97, '\u00fb': 0x96, '\u00ff': 0x98, '\u00df': 0xe1, '\u00c4': 0x8e, '\u00d6': 0x99, '\u00dc': 0x9a,
}

func qaEncode(s string, oem bool) []byte {
	var b []byte
	for _, r := range s {
		switch {
		case r < 0x80:
			b = append(b, byte(r))
		case oem:
			b = append(b, qaChars[r])
		default:
			b = append(b, byte(r)) // cp1252 / latin-1
		}
	}
	return b
}

func qaU16(s string) []byte {
	var b []byte
	for _, w := range utf16.Encode([]rune(s)) {
		b = append(b, byte(w), byte(w>>8))
	}
	return b
}

func qaRandValue(rng *rand.Rand) string {
	var keys []rune
	for r := range qaChars {
		keys = append(keys, r)
	}
	// stable order for reproducibility
	for i := range keys {
		for j := i + 1; j < len(keys); j++ {
			if keys[j] < keys[i] {
				keys[i], keys[j] = keys[j], keys[i]
			}
		}
	}
	var sb strings.Builder
	n := 6 + rng.Intn(14)
	hasNon := false
	for i := 0; i < n; i++ {
		if rng.Intn(3) == 0 {
			sb.WriteRune(keys[rng.Intn(len(keys))])
			hasNon = true
		} else {
			sb.WriteByte("abcdefghijklmnopqrstuvwxyz0123456789-_!"[rng.Intn(39)])
		}
	}
	if !hasNon {
		sb.WriteRune(keys[rng.Intn(len(keys))])
	}
	return sb.String()
}

// Random non-ASCII secrets printed in CP437/CP850/CP1252/UTF-8/UTF-16LE are redacted, whole and
// when split at random places, and surrounding text is untouched.
func TestQAVariantsRandomEncodings(t *testing.T) {
	for seed := int64(0); seed < 400; seed++ {
		rng := rand.New(rand.NewSource(seed))
		var secrets []Secret
		for k := 0; k < 1+rng.Intn(4); k++ {
			secrets = append(secrets, Secret{Key: fmt.Sprintf("K%d", k), Value: qaRandValue(rng)})
		}
		r := newWith(secrets, func(v string) [][]byte { return variantsFor(v, []uint32{437, 850, 1252}) })
		for _, s := range secrets {
			encs := map[string][]byte{
				"utf8": []byte(s.Value), "cp437": qaEncode(s.Value, true), "cp850": qaEncode(s.Value, true),
				"cp1252": qaEncode(s.Value, false), "utf16le": qaU16(s.Value),
			}
			for name, enc := range encs {
				in := append(append([]byte("pre: "), enc...), " :post\r\n"...)
				want := "pre: [REDACTED:" + s.Key + "] :post\r\n"
				if got := r.String(string(in)); got != want {
					t.Fatalf("seed %d %s %q: String got %q want %q", seed, name, s.Value, got, want)
				}
				if got := qaStream(t, r, rng, in); got != want {
					t.Fatalf("seed %d %s %q: stream got %q want %q", seed, name, s.Value, got, want)
				}
				// value at the very end of output without newline (flush at Close)
				in2 := append([]byte("x "), enc...)
				if got := qaStream(t, r, rng, in2); got != "x [REDACTED:"+s.Key+"]" {
					t.Fatalf("seed %d %s: tail got %q", seed, name, got)
				}
			}
		}
	}
}

// New() itself (active code pages of this machine, no injected list): UTF-16LE and the OEM code page.
func TestQANewCoversUTF16AndOEM(t *testing.T) {
	v := "p\u00e4ssw\u00f6rd-qa-secret"
	r := New([]Secret{{"K", v}})
	if got := r.String("<" + string(qaU16(v)) + ">"); got != "<[REDACTED:K]>" {
		t.Errorf("utf16le: %q", got)
	}
	oem := procGetOEMCP
	cp, _, _ := oem.Call()
	if cp == 437 || cp == 850 {
		if got := r.String("<" + string(qaEncode(v, true)) + ">"); got != "<[REDACTED:K]>" {
			t.Errorf("OEM %d: %q", cp, got)
		}
	} else {
		t.Logf("OEM code page is %d; table oracle covers only 437/850", cp)
	}
}

// ASCII output and ASCII secrets: a Windows redactor with an extra non-ASCII secret redacts the
// ASCII secret exactly as before and does not touch look-alike bytes.
func TestQANonASCIIDoesNotDisturbASCII(t *testing.T) {
	sec := []Secret{{"A", "ascii-secret-1"}, {"B", "p\u00e4ssw\u00f6rd-qa"}}
	r := New(sec)
	only := newWith(sec[:1], nil)
	in := "x ascii-secret-1 y \x84\x94 p\x84ssw \x00a\x00 z"
	if r.String(in) != only.String(in) {
		t.Errorf("got %q want %q", r.String(in), only.String(in))
	}
	if bytes.Contains([]byte(r.String("p\x84ssw\x94rd-q")), []byte("REDACTED")) {
		t.Error("partial variant redacted")
	}
}
