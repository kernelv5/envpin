package redact

import "testing"

// Written with \u escapes so the source encoding cannot change what is tested.
const (
	latinSecret = "p\u00e4ssw\u00f6rd-latin-secret" // a-umlaut, o-umlaut
	cjkSecret   = "\u5bc6\u7801\u5bc6\u7801-secret" // non-Latin
)

// ASCII values never get variants, on any platform: the output is unchanged by the
// encoding-variant support.
func TestASCIIValuesHaveNoVariants(t *testing.T) {
	for _, v := range []string{"plain-ascii-secret", "p@ss w0rd!?", "abcd"} {
		if got := encodingVariants(v); len(got) != 0 {
			t.Errorf("encodingVariants(%q) = %q, want none", v, got)
		}
	}
	r := New([]Secret{{Key: "K", Value: "plain-ascii-secret"}})
	if got := r.String("a plain-ascii-secret b"); got != "a [REDACTED:K] b" {
		t.Errorf("got %q", got)
	}
}

// The UTF-8 form of a non-ASCII value is always redacted, on every platform.
func TestNonASCIIUTF8StillRedacted(t *testing.T) {
	for _, v := range []string{latinSecret, cjkSecret} {
		if isASCIIString(v) {
			t.Fatalf("test value %q is pure ASCII: the test would prove nothing", v)
		}
		r := New([]Secret{{Key: "K", Value: v}})
		if got := r.String("x " + v + " y"); got != "x [REDACTED:K] y" {
			t.Errorf("%q: got %q", v, got)
		}
		cut := len(v) / 2 // may fall inside a multi-byte rune
		if got := stream(t, r, "x "+v[:cut], v[cut:]); got != "x [REDACTED:K]" {
			t.Errorf("%q streamed: got %q", v, got)
		}
		if got := r.String(v[:len(v)-3]); got != v[:len(v)-3] {
			t.Errorf("%q: a prefix must not be redacted: %q", v, got)
		}
	}
}

func isASCIIString(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}
