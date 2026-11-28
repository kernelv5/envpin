package mask

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestQABoundaries(t *testing.T) {
	for n := 0; n <= 40; n++ {
		v := strings.Repeat("a", n)
		got := Value(v)
		var want string
		if n < 12 {
			want = "********"
		} else {
			want = "aaaa********"
		}
		if got != want {
			t.Errorf("len %d: got %q want %q", n, got, want)
		}
	}
}

func TestQAUnicodeAndInvalid(t *testing.T) {
	// 12 runes, many bytes: first 4 *characters*, valid UTF-8 out
	v := strings.Repeat("日", 12)
	if got := Value(v); got != "日日日日********" {
		t.Errorf("got %q", got)
	}
	// 11 runes but > 12 bytes: fully masked
	v = strings.Repeat("🎉", 11)
	if len(v) < 12 {
		t.Fatal("setup")
	}
	if got := Value(v); got != "********" {
		t.Errorf("11 emoji got %q", got)
	}
	// invalid UTF-8 must not panic or emit invalid UTF-8
	for _, v := range []string{"\xff\xfe\xfd\xfc\xfb\xfa\xf9\xf8\xf7\xf6\xf5\xf4\xf3", "ab\xffcdefghijklm"} {
		got := Value(v)
		if !utf8.ValidString(got) || !strings.HasSuffix(got, "********") {
			t.Errorf("invalid utf8 handling: %q", got)
		}
	}
	// Output never reveals more than 4 leading characters of the input
	secret := "abcdefghijklmnopqrstuvwxyz"
	got := Value(secret)
	if strings.Contains(got, "abcde") || got != "abcd********" {
		t.Errorf("got %q", got)
	}
	// newline / NUL values
	if got := Value("ab\ncd\x00efghijkl"); got != "ab\nc********" {
		t.Errorf("control chars: %q", got)
	}
	// combining characters count as separate code points (documented behaviour: first 4 characters)
	_ = Value("e\u0301e\u0301e\u0301e\u0301e\u0301e\u0301")
}

func TestQADisplay(t *testing.T) {
	secret := "supersecretvalue"
	cases := []struct {
		sens, off bool
		want      string
	}{
		{true, false, "supe********"},
		{true, true, secret},
		{false, false, secret},
		{false, true, secret},
	}
	for _, c := range cases {
		if got := Display(secret, c.sens, c.off); got != c.want {
			t.Errorf("sens=%v off=%v: %q", c.sens, c.off, got)
		}
	}
	// short non-sensitive value is shown as-is, short sensitive fully masked
	if Display("abc", false, false) != "abc" || Display("abc", true, false) != "********" {
		t.Error("short values")
	}
	if Display("", true, false) != "********" || Display("", false, false) != "" {
		t.Error("empty values")
	}
	// a sensitive 4..11 char value never leaks any prefix
	for n := 1; n < 12; n++ {
		if got := Display(strings.Repeat("x", n), true, false); strings.Contains(got, "x") {
			t.Errorf("len %d leaked: %q", n, got)
		}
	}
}
