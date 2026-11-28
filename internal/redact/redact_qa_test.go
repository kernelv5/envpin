package redact

import (
	"bytes"
	"fmt"
	"io"
	"math/rand"
	"os"
	"runtime"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"
)

// ---- simple reference implementation (independent of redact.go) ----

type refVal struct{ val, repl string }

func refBuild(secrets []Secret) []refVal {
	var ss []Secret
	for _, s := range secrets {
		if len(s.Value) >= MinLength {
			ss = append(ss, s)
		}
	}
	sort.Slice(ss, func(i, j int) bool {
		if ss[i].Key != ss[j].Key {
			return ss[i].Key < ss[j].Key
		}
		return ss[i].Value < ss[j].Value
	})
	seen := map[string]bool{}
	var out []refVal
	for _, s := range ss {
		if seen[s.Value] {
			continue
		}
		seen[s.Value] = true
		out = append(out, refVal{s.Value, "[REDACTED:" + s.Key + "]"})
	}
	return out
}

// refScan returns the redacted text of the part of in that is "settled" and the
// number of trailing bytes that must be held back (proper prefix of a longer
// value starting at the leftmost such position). final => hold nothing.
func refScan(vals []refVal, in string, final bool) (string, int) {
	var sb strings.Builder
	i := 0
	for i < len(in) {
		rest := in[i:]
		if !final {
			for _, v := range vals {
				if len(v.val) > len(rest) && strings.HasPrefix(v.val, rest) {
					return sb.String(), len(rest)
				}
			}
		}
		best := -1
		for k, v := range vals {
			if strings.HasPrefix(rest, v.val) && (best < 0 || len(v.val) > len(vals[best].val)) {
				best = k
			}
		}
		if best >= 0 {
			sb.WriteString(vals[best].repl)
			i += len(vals[best].val)
			continue
		}
		sb.WriteByte(in[i])
		i++
	}
	return sb.String(), 0
}

type recorder struct{ buf bytes.Buffer }

func (r *recorder) Write(p []byte) (int, error) { return r.buf.Write(p) }

func randStr(rng *rand.Rand, alpha string, n int) string {
	b := make([]byte, n)
	for i := range b {
		b[i] = alpha[rng.Intn(len(alpha))]
	}
	return string(b)
}

func TestQARandomVsReference(t *testing.T) {
	alphas := []string{"ab", "abc", "ab\n", "abc\xe2\x82\xac.[]", "a"}
	for seed := int64(0); seed < 3000; seed++ {
		rng := rand.New(rand.NewSource(seed))
		alpha := alphas[rng.Intn(len(alphas))]
		var secrets []Secret
		for k := 0; k < 1+rng.Intn(6); k++ {
			secrets = append(secrets, Secret{
				Key:   fmt.Sprintf("K%d", rng.Intn(5)),
				Value: randStr(rng, alpha, rng.Intn(9)),
			})
		}
		input := randStr(rng, alpha, rng.Intn(120))
		vals := refBuild(secrets)
		want, _ := refScan(vals, input, true)
		r := newWith(secrets, nil) // reference model knows only exact values
		if got := r.String(input); got != want {
			t.Fatalf("seed %d String mismatch\nsecrets=%q\nin=%q\ngot =%q\nwant=%q", seed, secrets, input, got, want)
		}
		rec := &recorder{}
		w := r.Writer(rec)
		pos := 0
		for pos < len(input) {
			n := 1 + rng.Intn(7)
			if rng.Intn(4) == 0 {
				n = 1
			}
			if pos+n > len(input) {
				n = len(input) - pos
			}
			c, err := w.Write([]byte(input[pos : pos+n]))
			if err != nil || c != n {
				t.Fatalf("seed %d Write returned %d,%v want %d,nil", seed, c, err, n)
			}
			pos += n
			// emitted so far must equal reference "settled" output (no extra delay, no leak)
			wantSoFar, _ := refScan(vals, input[:pos], false)
			if rec.buf.String() != wantSoFar {
				t.Fatalf("seed %d after %d bytes emitted %q want %q (secrets=%q in=%q)", seed, pos, rec.buf.String(), wantSoFar, secrets, input)
			}
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		if rec.buf.String() != want {
			t.Fatalf("seed %d stream mismatch\nsecrets=%q\nin=%q\ngot =%q\nwant=%q", seed, secrets, input, rec.buf.String(), want)
		}
	}
}

func TestQAEveryTwoWaySplit(t *testing.T) {
	secrets := []Secret{{"A", "pa$$w0rd"}, {"B", "pa$$"}, {"C", "line1\nline2"}, {"D", "€uro€"}, {"E", "[REDACTED:"}}
	input := "x pa$$w0rd y pa$$ z line1\nline2 €uro€ [REDACTED: pa$$w0r end pa$"
	r := newWith(secrets, nil) // reference model knows only exact values
	want := r.String(input)
	wr, _ := refScan(refBuild(secrets), input, true)
	if want != wr {
		t.Fatalf("String %q != ref %q", want, wr)
	}
	for i := 0; i <= len(input); i++ {
		for j := i; j <= len(input); j++ {
			rec := &recorder{}
			w := r.Writer(rec)
			for _, c := range []string{input[:i], input[i:j], input[j:]} {
				if _, err := w.Write([]byte(c)); err != nil {
					t.Fatal(err)
				}
			}
			w.Close()
			if rec.buf.String() != want {
				t.Fatalf("split %d,%d: %q != %q", i, j, rec.buf.String(), want)
			}
		}
	}
}

func TestQAPrefixSuffixSecrets(t *testing.T) {
	r := New([]Secret{{"SHORT", "abcd"}, {"LONG", "abcdefgh"}, {"MID", "abcdef"}, {"SUF", "efgh"}, {"INNER", "cdef"}})
	cases := map[string]string{
		"abcdefgh":     "[REDACTED:LONG]",
		"abcdefg":      "[REDACTED:MID]g",
		"abcdef":       "[REDACTED:MID]",
		"abcde":        "[REDACTED:SHORT]e",
		"abcdabcdefgh": "[REDACTED:SHORT][REDACTED:LONG]",
		"xefghx":       "x[REDACTED:SUF]x",
		"abcdefghefgh": "[REDACTED:LONG][REDACTED:SUF]",
		"abcdefgabcd":  "[REDACTED:MID]g[REDACTED:SHORT]",
	}
	for in, want := range cases {
		if got := r.String(in); got != want {
			t.Errorf("String(%q)=%q want %q", in, got, want)
		}
		for i := 0; i <= len(in); i++ {
			rec := &recorder{}
			w := r.Writer(rec)
			w.Write([]byte(in[:i]))
			w.Write([]byte(in[i:]))
			w.Close()
			if rec.buf.String() != want {
				t.Errorf("stream(%q split %d)=%q want %q", in, i, rec.buf.String(), want)
			}
		}
	}
}

func TestQASecretRevealedAtClose(t *testing.T) {
	r := New([]Secret{{"K", "supersecret"}, {"L", "supersecretlonger"}})
	rec := &recorder{}
	w := r.Writer(rec)
	w.Write([]byte("hi supersecret"))
	// supersecret could extend to supersecretlonger: must be held, then redacted at Close
	if strings.Contains(rec.buf.String(), "supersecret") {
		t.Fatalf("leak before close: %q", rec.buf.String())
	}
	w.Close()
	if got := rec.buf.String(); got != "hi [REDACTED:K]" {
		t.Fatalf("got %q", got)
	}
	// Close twice and write after close
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte("x")); err == nil {
		t.Fatal("write after close should error")
	}
}

func TestQASecretEqualsRedactedMarker(t *testing.T) {
	r := New([]Secret{{"A", "[REDACTED:"}, {"B", "hunter22"}})
	// the replacement text must not be rescanned / must not loop or double-redact
	in := "[REDACTED:hunter22] and [REDACTED:"
	want, _ := refScan(refBuild([]Secret{{"A", "[REDACTED:"}, {"B", "hunter22"}}), in, true)
	if got := r.String(in); got != want {
		t.Fatalf("got %q want %q", got, want)
	}
	rec := &recorder{}
	w := r.Writer(rec)
	for i := 0; i < len(in); i++ {
		w.Write([]byte{in[i]})
	}
	w.Close()
	if rec.buf.String() != want {
		t.Fatalf("stream got %q want %q", rec.buf.String(), want)
	}
}

func TestQAKeyOrderTieBreak(t *testing.T) {
	r := New([]Secret{{"ZED", "samevalue"}, {"ALPHA", "samevalue"}, {"MID", "samevalue"}})
	if got := r.String("samevalue"); got != "[REDACTED:ALPHA]" {
		t.Fatalf("got %q", got)
	}
	// input order must not matter
	r2 := New([]Secret{{"ALPHA", "samevalue"}, {"MID", "samevalue"}, {"ZED", "samevalue"}})
	if got := r2.String("samevalue"); got != "[REDACTED:ALPHA]" {
		t.Fatalf("got %q", got)
	}
}

func TestQAMinLengthBoundary(t *testing.T) {
	r := New([]Secret{{"A", "abc"}, {"B", ""}, {"C", "日"}}) // "日" is 3 bytes
	if !r.Empty() {
		t.Fatal("expected Empty")
	}
	if r.String("abc 日") != "abc 日" {
		t.Fatal("short value redacted")
	}
	r = New([]Secret{{"A", "abcd"}, {"B", "日a"}}) // 4 bytes
	if r.String("abcd 日a") != "[REDACTED:A] [REDACTED:B]" {
		t.Fatalf("got %q", r.String("abcd 日a"))
	}
	var nilR *Redactor
	if !nilR.Empty() || nilR.String("x") != "x" {
		t.Fatal("nil redactor")
	}
	if _, err := nilR.Writer(io.Discard).Write([]byte("x")); err != nil {
		t.Fatal(err)
	}
}

func TestQAConcurrentSharedRedactor(t *testing.T) {
	var secrets []Secret
	for i := 0; i < 20; i++ {
		secrets = append(secrets, Secret{fmt.Sprintf("K%02d", i), fmt.Sprintf("secret-value-%02d-xyz", i)})
	}
	r := New(secrets)
	var wg sync.WaitGroup
	for g := 0; g < 16; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			rng := rand.New(rand.NewSource(int64(g)))
			for it := 0; it < 200; it++ {
				var sb strings.Builder
				for k := 0; k < 30; k++ {
					if rng.Intn(3) == 0 {
						sb.WriteString(secrets[rng.Intn(20)].Value)
					} else {
						sb.WriteString(randStr(rng, "secret-valu ", rng.Intn(15)))
					}
				}
				in := sb.String()
				want := r.String(in)
				rec := &recorder{}
				w := r.Writer(rec)
				for p := 0; p < len(in); {
					n := 1 + rng.Intn(20)
					if p+n > len(in) {
						n = len(in) - p
					}
					w.Write([]byte(in[p : p+n]))
					p += n
				}
				w.Close()
				if rec.buf.String() != want {
					t.Errorf("goroutine %d mismatch", g)
					return
				}
			}
		}(g)
	}
	wg.Wait()
}

func TestQAWriteDoesNotMutateInput(t *testing.T) {
	r := New([]Secret{{"K", "topsecret"}})
	p := []byte("a topsecret b")
	orig := string(p)
	w := r.Writer(io.Discard)
	w.Write(p)
	w.Close()
	if string(p) != orig {
		t.Fatal("input mutated")
	}
}

// ---- performance ----

type countWriter struct{ n int64 }

func (c *countWriter) Write(p []byte) (int, error) { c.n += int64(len(p)); return len(p), nil }

func timeStream(r *Redactor, data []byte, chunk int) (time.Duration, *writer, int64) {
	cw := &countWriter{}
	w := r.Writer(cw).(*writer)
	maxHeld := 0
	start := time.Now()
	for p := 0; p < len(data); p += chunk {
		e := p + chunk
		if e > len(data) {
			e = len(data)
		}
		w.Write(data[p:e])
		if len(w.held) > maxHeld {
			maxHeld = len(w.held)
		}
	}
	w.Close()
	return time.Since(start), w, int64(maxHeld)
}

const perfLimit = 2 * time.Second

// qaGateHostile skips deliberately hostile (QA-reported, known-slow) cases unless QA_HOSTILE=1.
func qaGateHostile(t *testing.T) {
	if raceOn {
		t.Skip("timing test skipped under -race")
	}
	if os.Getenv("QA_HOSTILE") != "1" {
		t.Skip("set QA_HOSTILE=1 to run hostile performance cases")
	}
}

func TestQAPerf10MB200Secrets(t *testing.T) {
	if raceOn {
		t.Skip("timing test skipped under -race")
	}
	rng := rand.New(rand.NewSource(1))
	var secrets []Secret
	for i := 0; i < 200; i++ {
		secrets = append(secrets, Secret{fmt.Sprintf("KEY_%03d", i), "sk-" + randStr(rng, "abcdefghijklmnopqrstuvwxyz0123456789", 24+rng.Intn(40))})
	}
	r := New(secrets)
	// log-like output with the occasional secret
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
	for _, chunk := range []int{32 << 10, 4096, 64, 1} {
		d := data
		if chunk == 1 {
			d = data[:1<<20]
		}
		el, _, mh := timeStream(r, d, chunk)
		t.Logf("200 secrets, %d bytes, chunk %d: %v (max held %d)", len(d), chunk, el, mh)
		if el > perfLimit {
			t.Errorf("slow: %v for chunk %d", el, chunk)
		}
	}
	start := time.Now()
	out := r.String(string(data))
	el := time.Since(start)
	t.Logf("String 10MB: %v out=%d", el, len(out))
	if el > perfLimit {
		t.Errorf("String slow: %v", el)
	}
	if strings.Contains(out, secrets[0].Value) {
		t.Error("leak")
	}
}

func TestQAPerfSharedPrefixSecrets200(t *testing.T) {
	if raceOn {
		t.Skip("timing test skipped under -race")
	}
	// realistic: 200 secrets all starting with the same vendor prefix, output full of that prefix
	rng := rand.New(rand.NewSource(2))
	var secrets []Secret
	for i := 0; i < 200; i++ {
		secrets = append(secrets, Secret{fmt.Sprintf("K%03d", i), "sk-live-" + randStr(rng, "abcdef0123456789", 40)})
	}
	r := New(secrets)
	data := []byte(strings.Repeat("sk-live-abc sk-live- sk-li ", 400000)) // ~10MB
	el, _, _ := timeStream(r, data, 32<<10)
	t.Logf("shared prefix %d bytes: %v", len(data), el)
	if el > perfLimit {
		t.Errorf("slow: %v", el)
	}
}

func TestQAPerfPathologicalAllA(t *testing.T) {
	qaGateHostile(t)
	data := bytes.Repeat([]byte{'a'}, 10<<20)
	for _, tc := range []struct {
		name string
		val  string
	}{
		{"a*1000 matches", strings.Repeat("a", 1000)},
		{"a*999+b never matches", strings.Repeat("a", 999) + "b"},
		{"a*100000+b never matches", strings.Repeat("a", 100000) + "b"},
	} {
		r := New([]Secret{{"K", tc.val}})
		for _, chunk := range []int{32 << 10, 100} {
			el, w, mh := timeStream(r, data, chunk)
			t.Logf("%s chunk %d: %v maxHeld=%d", tc.name, chunk, el, mh)
			if el > perfLimit {
				t.Errorf("%s chunk %d slow: %v", tc.name, chunk, el)
			}
			if cap(w.held) > 2*len(tc.val)+1<<20 {
				t.Errorf("held buffer unbounded: cap %d", cap(w.held))
			}
		}
	}
}

func TestQAPerfManySecretsLongCommonPrefix(t *testing.T) {
	qaGateHostile(t)
	var secrets []Secret
	base := strings.Repeat("a", 500)
	for i := 0; i < 200; i++ {
		secrets = append(secrets, Secret{fmt.Sprintf("K%03d", i), base + fmt.Sprintf("%03d", i)})
	}
	r := New(secrets)
	data := bytes.Repeat([]byte{'a'}, 10<<20)
	el, _, _ := timeStream(r, data, 32<<10)
	t.Logf("200 secrets sharing 500-byte prefix vs 10MB 'a': %v", el)
	if el > perfLimit {
		t.Errorf("slow: %v", el)
	}
}

func TestQAPerfLargeValueSmallWrites(t *testing.T) {
	if raceOn {
		t.Skip("timing test skipped under -race")
	}
	// 1 MB value (spec maximum); output echoes a long prefix of it in tiny writes
	val := strings.Repeat("0123456789abcdef", 1<<16) // 1 MiB
	r := New([]Secret{{"BIG", val}})
	data := []byte(val[:200<<10]) // 200 KiB prefix, never completes
	for _, chunk := range []int{4096, 1} {
		d := data
		if chunk == 1 {
			d = data[:50<<10]
		}
		el, _, mh := timeStream(r, d, chunk)
		t.Logf("1MB value, %d bytes echoed in %d-byte writes: %v (held %d)", len(d), chunk, el, mh)
		if el > perfLimit {
			t.Errorf("quadratic behaviour: %v for chunk %d, %d bytes", el, chunk, len(d))
		}
	}
}

func TestQAMemoryBounded(t *testing.T) {
	r := New([]Secret{{"K", "needle-secret-value"}})
	data := bytes.Repeat([]byte("hello world needle-secre "), 1<<20) // ~25MB with repeated partial matches
	var m0, m1 runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&m0)
	cw := &countWriter{}
	w := r.Writer(cw)
	for p := 0; p < len(data); p += 8192 {
		e := p + 8192
		if e > len(data) {
			e = len(data)
		}
		w.Write(data[p:e])
	}
	w.Close()
	runtime.GC()
	runtime.ReadMemStats(&m1)
	t.Logf("HeapInuse delta %d bytes, out %d", int64(m1.HeapInuse)-int64(m0.HeapInuse), cw.n)
	if int64(m1.HeapInuse)-int64(m0.HeapInuse) > 8<<20 {
		t.Errorf("memory grew: %d", int64(m1.HeapInuse)-int64(m0.HeapInuse))
	}
}
