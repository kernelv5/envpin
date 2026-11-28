// Package redact replaces secret values found in command output with
// [REDACTED:KEY] before an AI agent sees them (SPEC section 8).
//
// Redaction is exact-match on values and best effort: it does not stop a
// deliberately encoded or transformed leak.
//
// On Windows a child may print non-ASCII text in a legacy code page or as
// UTF-16LE rather than UTF-8. For every value that is not pure ASCII, New also
// matches its encoding in the console output, OEM and ANSI code pages and in
// UTF-16LE (only when the conversion is lossless), all replaced by the same
// [REDACTED:KEY]. A child that switches code page after New is not covered.
//
// Values shorter than MinLength bytes are never redacted, because replacing
// very short strings (for example "1" or "ab") would mangle normal output.
// Callers should not rely on redaction for such values.
//
// Matching is leftmost-longest and non-overlapping: scanning left to right,
// the longest value that starts at the current position wins. The streaming
// Writer produces the same output as String on the concatenated input, no
// matter how the input is split across Write calls (including inside a
// multi-byte UTF-8 rune). It holds back only the shortest tail of the input
// that could still grow into a value, so ordinary output is not delayed.
//
// A Redactor is immutable after New and safe for concurrent use; each Writer
// must be used by one goroutine at a time. Values are never logged.
package redact

import (
	"bytes"
	"io"
	"sort"
)

// MinLength is the minimum length in bytes of a value that is redacted.
const MinLength = 4

// Secret is a key/value pair whose value must be hidden in output.
type Secret struct{ Key, Value string }

type entry struct {
	val  []byte
	repl []byte
}

// Redactor replaces secret values in text. Build one with New.
type Redactor struct {
	byFirst [256][]entry // candidates per first byte, longest first
	first   [256]bool
}

// New builds a Redactor. Values shorter than MinLength are ignored. If two
// secrets share a value, the first key in sorted order is used.
func New(secrets []Secret) *Redactor { return newWith(secrets, encodingVariants) }

// newWith is New with the variant generator injected (tests); nil means no variants.
func newWith(secrets []Secret, variants func(string) [][]byte) *Redactor {
	sorted := make([]Secret, 0, len(secrets))
	for _, s := range secrets {
		if len(s.Value) >= MinLength {
			sorted = append(sorted, s)
		}
	}
	sort.SliceStable(sorted, func(i, j int) bool {
		if sorted[i].Key != sorted[j].Key {
			return sorted[i].Key < sorted[j].Key
		}
		return sorted[i].Value < sorted[j].Value
	})
	r := &Redactor{}
	seen := make(map[string]struct{}, len(sorted))
	add := func(val []byte, key string) {
		if _, dup := seen[string(val)]; dup {
			return
		}
		seen[string(val)] = struct{}{}
		e := entry{val: val, repl: []byte("[REDACTED:" + key + "]")}
		b := val[0]
		r.byFirst[b] = append(r.byFirst[b], e)
		r.first[b] = true
	}
	for _, s := range sorted {
		add([]byte(s.Value), s.Key)
	}
	// Other encodings of non-ASCII values (Windows code pages, UTF-16LE). Added after
	// all plain values so a variant never shadows another secret's own value.
	for _, s := range sorted {
		if variants == nil {
			break
		}
		for _, v := range variants(s.Value) {
			if len(v) >= MinLength {
				add(v, s.Key)
			}
		}
	}
	for b := range r.byFirst {
		c := r.byFirst[b]
		sort.SliceStable(c, func(i, j int) bool { return len(c[i].val) > len(c[j].val) })
	}
	return r
}

// Empty reports whether there is nothing to redact.
func (r *Redactor) Empty() bool {
	if r == nil {
		return true
	}
	for _, f := range r.first {
		if f {
			return false
		}
	}
	return true
}

// String redacts a complete string.
func (r *Redactor) String(s string) string {
	if r.Empty() || s == "" {
		return s
	}
	out, _ := r.scan([]byte(s), true, nil)
	return string(out)
}

// scan appends the redacted form of buf[:consumed] to out and returns it with
// consumed. When final is false, a tail of buf that is a proper prefix of some
// value is left unconsumed (consumed < len(buf)); when final is true all of buf
// is consumed.
func (r *Redactor) scan(buf []byte, final bool, out []byte) ([]byte, int) {
	n := len(buf)
	lit := 0 // start of the pending literal run
	i := 0
	for i < n {
		if !r.first[buf[i]] {
			i++
			continue
		}
		rem := n - i
		var matched *entry
		partial := false
		cands := r.byFirst[buf[i]]
		for k := range cands {
			v := cands[k].val
			if len(v) > rem {
				if !final && bytes.Equal(v[:rem], buf[i:]) {
					partial = true
					break
				}
				continue
			}
			if bytes.HasPrefix(buf[i:], v) {
				matched = &cands[k]
				break
			}
		}
		if partial {
			out = append(out, buf[lit:i]...)
			return out, i
		}
		if matched != nil {
			out = append(out, buf[lit:i]...)
			out = append(out, matched.repl...)
			i += len(matched.val)
			lit = i
			continue
		}
		i++
	}
	out = append(out, buf[lit:n]...)
	return out, n
}

// Writer returns a streaming redacting writer in front of w. Close flushes any
// held-back bytes to w; it does not close w. Write always reports len(p) on
// success even though the bytes passed downstream differ.
func (r *Redactor) Writer(w io.Writer) io.WriteCloser {
	return &writer{r: r, w: w}
}

type writer struct {
	r      *Redactor
	w      io.Writer
	held   []byte // unconsumed tail: a proper prefix of some value
	out    []byte // reusable output buffer
	closed bool
	err    error
}

func (w *writer) Write(p []byte) (int, error) {
	if w.closed {
		return 0, io.ErrClosedPipe
	}
	if w.err != nil {
		return 0, w.err
	}
	if len(p) == 0 {
		return 0, nil
	}
	if w.r.Empty() {
		if err := w.emit(p); err != nil {
			return 0, err
		}
		return len(p), nil
	}
	in := p
	if len(w.held) > 0 {
		in = make([]byte, 0, len(w.held)+len(p))
		in = append(in, w.held...)
		in = append(in, p...)
	}
	out, consumed := w.r.scan(in, false, w.out[:0])
	w.out = out
	w.held = append(w.held[:0], in[consumed:]...)
	if err := w.emit(out); err != nil {
		return 0, err
	}
	return len(p), nil
}

// Close flushes held-back bytes (unchanged, unless they complete a value) to the
// underlying writer. It does not close it. Close is idempotent.
func (w *writer) Close() error {
	if w.closed {
		return nil
	}
	w.closed = true
	if len(w.held) == 0 || w.err != nil {
		return w.err
	}
	out, _ := w.r.scan(w.held, true, w.out[:0])
	w.held = nil
	w.out = nil
	return w.emit(out)
}

func (w *writer) emit(b []byte) error {
	if len(b) == 0 {
		return nil
	}
	n, err := w.w.Write(b)
	if err == nil && n < len(b) {
		err = io.ErrShortWrite
	}
	if err != nil {
		w.err = err
	}
	return err
}
