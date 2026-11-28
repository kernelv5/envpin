//go:build windows

package redact

import (
	"bytes"
	"testing"
	"unicode/utf16"
)

const latin = latinSecret

func utf16le(s string) []byte {
	var b []byte
	for _, w := range utf16.Encode([]rune(s)) {
		b = append(b, byte(w), byte(w>>8))
	}
	return b
}

func fixed(cps ...uint32) *Redactor {
	return newWith([]Secret{{Key: "SEC_LAT", Value: latin}}, func(v string) [][]byte { return variantsFor(v, cps) })
}

func TestEncodeCodePageKnownBytes(t *testing.T) {
	wide := utf16.Encode([]rune(latin))
	cases := []struct {
		cp   uint32
		want string
		ok   bool
	}{
		{850, "p\x84ssw\x94rd-latin-secret", true},
		{437, "p\x84ssw\x94rd-latin-secret", true},
		{1252, "p\xe4ssw\xf6rd-latin-secret", true},
		{28591, "p\xe4ssw\xf6rd-latin-secret", true},
		{65001, "", false}, // UTF-8: already matched
		{0, "", false},
	}
	for _, tc := range cases {
		got, ok := encodeCodePage(tc.cp, wide)
		if ok != tc.ok || string(got) != tc.want {
			t.Errorf("cp %d: got %q ok=%v, want %q ok=%v", tc.cp, got, ok, tc.want, tc.ok)
		}
	}
}

func TestEncodeCodePageLossyIsSkipped(t *testing.T) {
	// U+0101 has no CP850/CP1252 mapping; Windows would best-fit it to "a" or use "?".
	for _, v := range []string{"p\u0101ssword-secret", "\u5bc6\u7801\u5bc6\u7801\u5bc6\u7801"} {
		wide := utf16.Encode([]rune(v))
		for _, cp := range []uint32{850, 1252} {
			if b, ok := encodeCodePage(cp, wide); ok {
				t.Errorf("cp %d %q: lossy conversion accepted: %q", cp, v, b)
			}
		}
	}
	// ... but a code page that has the characters is fine.
	if b, ok := encodeCodePage(936, utf16.Encode([]rune("\u5bc6\u7801\u5bc6\u7801\u5bc6\u7801"))); !ok || len(b) != 12 {
		t.Errorf("cp 936: %q ok=%v", b, ok)
	}
}

func TestVariantsRedacted(t *testing.T) {
	cp850 := []byte("p\x84ssw\x94rd-latin-secret")
	cp1252 := []byte("p\xe4ssw\xf6rd-latin-secret")
	r := fixed(850, 1252)
	for name, enc := range map[string][]byte{
		"cp850": cp850, "cp1252": cp1252, "utf16le": utf16le(latin), "utf8": []byte(latin),
	} {
		in := append(append([]byte("pw="), enc...), "\n"...)
		if got := r.String(string(in)); got != "pw=[REDACTED:SEC_LAT]\n" {
			t.Errorf("%s: got %q", name, got)
		}
	}
}

func TestVariantsStreamingSplit(t *testing.T) {
	r := fixed(850, 1252)
	for name, enc := range map[string][]byte{
		"cp850": []byte("p\x84ssw\x94rd-latin-secret"), "cp1252": []byte("p\xe4ssw\xf6rd-latin-secret"),
		"utf16le": utf16le(latin), "utf8": []byte(latin),
	} {
		in := append([]byte("a "), enc...) // value at the very end, no newline
		for cut := 1; cut < len(in); cut++ {
			if got := stream(t, r, string(in[:cut]), string(in[cut:])); got != "a [REDACTED:SEC_LAT]" {
				t.Fatalf("%s cut %d: got %q", name, cut, got)
			}
		}
		// byte at a time
		chunks := make([]string, len(in))
		for i := range in {
			chunks[i] = string(in[i : i+1])
		}
		if got := stream(t, r, chunks...); got != "a [REDACTED:SEC_LAT]" {
			t.Errorf("%s bytewise: got %q", name, got)
		}
	}
}

func TestNewUsesActiveCodePages(t *testing.T) {
	r := New([]Secret{{Key: "SEC_LAT", Value: latin}})
	if got := r.String(string(utf16le(latin))); got != "[REDACTED:SEC_LAT]" {
		t.Errorf("utf16le: %q", got)
	}
	n := 0
	for _, cp := range activeCodePages() {
		if b, ok := encodeCodePage(cp, utf16.Encode([]rune(latin))); ok {
			n++
			if got := r.String("<" + string(b) + ">"); got != "<[REDACTED:SEC_LAT]>" {
				t.Errorf("cp %d: got %q", cp, got)
			}
		}
	}
	if n == 0 {
		t.Error("no active code page could encode the test value")
	}
}

func TestVariantsDoNotAffectASCII(t *testing.T) {
	if v := variantsFor("ascii", []uint32{850}); len(encodingVariants("ascii-only-secret")) != 0 || len(v) == 0 {
		t.Error("encodingVariants must skip ASCII values")
	}
	r := fixed(850, 1252)
	if got := r.String("pass-ascii p\x84ss"); got != "pass-ascii p\x84ss" {
		t.Errorf("unrelated output changed: %q", got)
	}
	if bytes.Contains([]byte(r.String("x")), []byte("REDACTED")) {
		t.Error("spurious redaction")
	}
}

func TestShortVariantIgnored(t *testing.T) {
	// "\u00e4\u00f6" is 4 bytes in UTF-8 but 2 in CP850: the CP850 variant is below MinLength.
	r := newWith([]Secret{{Key: "K", Value: "\u00e4\u00f6"}}, func(v string) [][]byte { return variantsFor(v, []uint32{850}) })
	if got := r.String("\x84\x94"); got != "\x84\x94" {
		t.Errorf("2-byte variant redacted: %q", got)
	}
	if got := r.String("\u00e4\u00f6"); got != "[REDACTED:K]" {
		t.Errorf("utf8: %q", got)
	}
}
