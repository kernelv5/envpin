package redact

import (
	"bytes"
	"errors"
	"math/rand"
	"strings"
	"sync"
	"testing"
)

func stream(t testing.TB, r *Redactor, chunks ...string) string {
	t.Helper()
	var buf bytes.Buffer
	w := r.Writer(&buf)
	for _, c := range chunks {
		n, err := w.Write([]byte(c))
		if err != nil || n != len(c) {
			t.Fatalf("Write(%q) = %d, %v; want %d, nil", c, n, err, len(c))
		}
	}
	if err := w.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	return buf.String()
}

func TestString(t *testing.T) {
	tests := []struct {
		name    string
		secrets []Secret
		in      string
		want    string
	}{
		{"no secrets", nil, "hello", "hello"},
		{"single", []Secret{{"TOKEN", "s3cr3t-value"}}, "x s3cr3t-value y", "x [REDACTED:TOKEN] y"},
		{"repeated", []Secret{{"A", "abcd1234"}}, "abcd1234 abcd1234abcd1234", "[REDACTED:A] [REDACTED:A][REDACTED:A]"},
		{"too short ignored", []Secret{{"A", "abc"}}, "abc abc", "abc abc"},
		{"exactly min length", []Secret{{"A", "abcd"}}, "xabcdx", "x[REDACTED:A]x"},
		{"empty value ignored", []Secret{{"A", ""}}, "anything", "anything"},
		{"longest wins prefix", []Secret{{"SHORT", "abcd"}, {"LONG", "abcdefgh"}}, "abcdefgh abcd", "[REDACTED:LONG] [REDACTED:SHORT]"},
		{"longest wins substring same position", []Secret{{"B", "secretkey"}, {"A", "secret"}}, "secretkey", "[REDACTED:B]"},
		{"overlap leftmost wins", []Secret{{"A", "abcdef"}, {"B", "defghi"}}, "abcdefghi", "[REDACTED:A]ghi"},
		{"overlap other order", []Secret{{"A", "abcdef"}, {"B", "defghi"}}, "defghi", "[REDACTED:B]"},
		{"substring inside longer not at same position", []Secret{{"A", "wxyz1234"}, {"B", "1234"}}, "wxyz1234 1234", "[REDACTED:A] [REDACTED:B]"},
		{"duplicate value first key sorted", []Secret{{"ZED", "samevalue"}, {"ALPHA", "samevalue"}}, "samevalue", "[REDACTED:ALPHA]"},
		{"unicode", []Secret{{"U", "pässwörd✓日本"}}, "a pässwörd✓日本 b", "a [REDACTED:U] b"},
		{"newline value", []Secret{{"PEM", "-----BEGIN\nabc\n-----END"}}, "k\n-----BEGIN\nabc\n-----END\n", "k\n[REDACTED:PEM]\n"},
		{"regex metachar", []Secret{{"R", "a.*b+(c)[d]$^"}}, "x a.*b+(c)[d]$^ y aXXb", "x [REDACTED:R] y aXXb"},
		{"partial not completed", []Secret{{"A", "abcdefgh"}}, "abcdefg", "abcdefg"},
		{"partial then real", []Secret{{"A", "abcdefgh"}}, "abcdeabcdefgh", "abcde[REDACTED:A]"},
		{"self overlapping value", []Secret{{"A", "aaaa"}}, "aaaaaaa", "[REDACTED:A]aaa"},
		{"shorter match inside held partial", []Secret{{"A", "abcd"}, {"B", "cdefgh"}}, "abcdef", "[REDACTED:A]ef"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r := New(tc.secrets)
			if got := r.String(tc.in); got != tc.want {
				t.Errorf("String = %q, want %q", got, tc.want)
			}
			if got := stream(t, r, tc.in); got != tc.want {
				t.Errorf("single-write stream = %q, want %q", got, tc.want)
			}
			// Every two-way split.
			for i := 0; i <= len(tc.in); i++ {
				if got := stream(t, r, tc.in[:i], tc.in[i:]); got != tc.want {
					t.Fatalf("split at %d: %q, want %q", i, got, tc.want)
				}
			}
			// Every three-way split.
			for i := 0; i <= len(tc.in); i++ {
				for j := i; j <= len(tc.in); j++ {
					if got := stream(t, r, tc.in[:i], tc.in[i:j], tc.in[j:]); got != tc.want {
						t.Fatalf("split at %d,%d: %q, want %q", i, j, got, tc.want)
					}
				}
			}
			// Byte at a time.
			parts := make([]string, len(tc.in))
			for i := 0; i < len(tc.in); i++ {
				parts[i] = tc.in[i : i+1]
			}
			if got := stream(t, r, parts...); got != tc.want {
				t.Errorf("byte-wise = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestEmpty(t *testing.T) {
	tests := []struct {
		name    string
		secrets []Secret
		want    bool
	}{
		{"nil", nil, true},
		{"none", []Secret{}, true},
		{"all short", []Secret{{"A", "abc"}, {"B", ""}}, true},
		{"one usable", []Secret{{"A", "abc"}, {"B", "abcd"}}, false},
	}
	for _, tc := range tests {
		if got := New(tc.secrets).Empty(); got != tc.want {
			t.Errorf("%s: Empty = %v, want %v", tc.name, got, tc.want)
		}
	}
	var nilR *Redactor
	if !nilR.Empty() || nilR.String("x") != "x" {
		t.Error("nil Redactor should be empty and pass through")
	}
}

func TestEmptyPassthroughWriter(t *testing.T) {
	var buf bytes.Buffer
	w := New(nil).Writer(&buf)
	w.Write([]byte("hello"))
	if buf.String() != "hello" {
		t.Errorf("want immediate passthrough, got %q", buf.String())
	}
	w.Close()
}

func TestNoDelay(t *testing.T) {
	r := New([]Secret{{"A", "supersecret"}})
	var buf bytes.Buffer
	w := r.Writer(&buf)
	w.Write([]byte("hello\n"))
	if got := buf.String(); got != "hello\n" {
		t.Fatalf("before Close downstream = %q, want %q", got, "hello\n")
	}
	// Only the possible partial tail is held back.
	w.Write([]byte("line two sup"))
	if got := buf.String(); got != "hello\nline two " {
		t.Fatalf("downstream = %q, want everything but the partial %q", got, "sup")
	}
	w.Write([]byte("ersecret!"))
	if got := buf.String(); got != "hello\nline two [REDACTED:A]!" {
		t.Fatalf("downstream = %q", got)
	}
	w.Close()
}

func TestPartialNeverCompletesFlushedOnClose(t *testing.T) {
	r := New([]Secret{{"A", "supersecret"}})
	var buf bytes.Buffer
	w := r.Writer(&buf)
	w.Write([]byte("abc supers"))
	if got := buf.String(); got != "abc " {
		t.Fatalf("before Close = %q", got)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if got := buf.String(); got != "abc supers" {
		t.Fatalf("after Close = %q", got)
	}
}

func TestUTF8SplitInsideRune(t *testing.T) {
	r := New([]Secret{{"U", "日本語パスワード"}})
	in := "pre 日本語パスワード post"
	want := "pre [REDACTED:U] post"
	for i := 0; i <= len(in); i++ {
		if got := stream(t, r, in[:i], in[i:]); got != want {
			t.Fatalf("split %d: %q", i, got)
		}
	}
}

type closeCheck struct {
	bytes.Buffer
	closed bool
}

func (c *closeCheck) Close() error { c.closed = true; return nil }

func TestCloseDoesNotCloseUnderlying(t *testing.T) {
	cc := &closeCheck{}
	w := New([]Secret{{"A", "abcdef"}}).Writer(cc)
	w.Write([]byte("abc"))
	w.Close()
	w.Close() // idempotent
	if cc.closed {
		t.Error("underlying writer closed")
	}
	if cc.String() != "abc" {
		t.Errorf("got %q", cc.String())
	}
	if _, err := w.Write([]byte("x")); err == nil {
		t.Error("write after close should fail")
	}
}

type failWriter struct{}

func (failWriter) Write([]byte) (int, error) { return 0, errors.New("boom") }

func TestDownstreamError(t *testing.T) {
	w := New([]Secret{{"A", "abcdef"}}).Writer(failWriter{})
	if _, err := w.Write([]byte("hello")); err == nil {
		t.Error("want downstream error")
	}
	if _, err := w.Write([]byte("hello")); err == nil {
		t.Error("want sticky error")
	}
}

type shortWriter struct{}

func (shortWriter) Write(p []byte) (int, error) { return len(p) - 1, nil }

func TestShortWrite(t *testing.T) {
	w := New([]Secret{{"A", "abcdef"}}).Writer(shortWriter{})
	if _, err := w.Write([]byte("hello")); err == nil {
		t.Error("want ErrShortWrite")
	}
}

func TestLargeValue(t *testing.T) {
	val := strings.Repeat("0123456789\n.*[", 75000) // ~1 MB
	r := New([]Secret{{"BIG", val}})
	in := "start " + val + " mid " + val + " end"
	want := "start [REDACTED:BIG] mid [REDACTED:BIG] end"
	if got := r.String(in); got != want {
		t.Fatalf("String mismatch (len %d)", len(got))
	}
	var chunks []string
	for i := 0; i < len(in); i += 4096 {
		end := i + 4096
		if end > len(in) {
			end = len(in)
		}
		chunks = append(chunks, in[i:end])
	}
	if got := stream(t, r, chunks...); got != want {
		t.Fatalf("stream mismatch (len %d)", len(got))
	}
}

// Property: for random inputs built from a small alphabet, streaming with
// random chunking equals String of the whole input, and no raw value remains.
func TestPropertyRandomChunking(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	secrets := []Secret{
		{"K1", "abab"}, {"K2", "ababc"}, {"K3", "bcbca"}, {"K4", "aaaaa"}, {"K5", "cab\nc"},
	}
	r := New(secrets)
	alphabet := "abc\n"
	for iter := 0; iter < 3000; iter++ {
		n := rng.Intn(60)
		b := make([]byte, n)
		for i := range b {
			b[i] = alphabet[rng.Intn(len(alphabet))]
		}
		in := string(b)
		want := r.String(in)
		var chunks []string
		for p := 0; p < len(in); {
			l := rng.Intn(7)
			if p+l > len(in) {
				l = len(in) - p
			}
			chunks = append(chunks, in[p:p+l])
			p += l
		}
		if got := stream(t, r, chunks...); got != want {
			t.Fatalf("input %q chunks %q: stream %q, String %q", in, chunks, got, want)
		}
		for _, s := range secrets {
			// A raw value can survive only if it straddles a replaced region.
			if strings.Contains(want, s.Value) && !strings.Contains(want, "[REDACTED") {
				t.Fatalf("value %q leaked in %q", s.Value, want)
			}
		}
	}
}

func TestConcurrentWriters(t *testing.T) {
	r := New([]Secret{{"A", "alpha-secret"}, {"B", "beta-secret"}})
	in := strings.Repeat("log alpha-secret and beta-secret done\n", 200)
	want := strings.Repeat("log [REDACTED:A] and [REDACTED:B] done\n", 200)
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			var buf bytes.Buffer
			w := r.Writer(&buf)
			step := g + 1
			for i := 0; i < len(in); i += step {
				end := i + step
				if end > len(in) {
					end = len(in)
				}
				w.Write([]byte(in[i:end]))
			}
			w.Close()
			if buf.String() != want {
				t.Errorf("goroutine %d: wrong output", g)
			}
			if r.String(in) != want {
				t.Errorf("goroutine %d: String wrong", g)
			}
		}(g)
	}
	wg.Wait()
}

func BenchmarkWriterNoMatch(b *testing.B) {
	r := New([]Secret{{"A", "supersecretvalue"}, {"B", "another-secret-1234"}})
	line := []byte(strings.Repeat("ordinary build output line with no secrets\n", 100))
	b.SetBytes(int64(len(line)))
	w := r.Writer(discard{})
	for i := 0; i < b.N; i++ {
		w.Write(line)
	}
	w.Close()
}

func BenchmarkWriterWithMatches(b *testing.B) {
	r := New([]Secret{{"A", "supersecretvalue"}})
	line := []byte(strings.Repeat("token=supersecretvalue ok\n", 100))
	b.SetBytes(int64(len(line)))
	w := r.Writer(discard{})
	for i := 0; i < b.N; i++ {
		w.Write(line)
	}
	w.Close()
}

type discard struct{}

func (discard) Write(p []byte) (int, error) { return len(p), nil }
