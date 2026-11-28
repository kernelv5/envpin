// Package dotenv reads and writes .env files (SPEC 10).
//
// Parse accepts: blank lines, "# comments", an optional "export " prefix, KEY=value and
// KEY = value, unquoted values (trimmed, an inline " # comment" is dropped), single-quoted
// values (literal, may span lines), double-quoted values with the escapes \n \r \t \" \\ \$ \`
// (may span lines), CRLF line ends and a UTF-8 byte order mark. In a file whose lines all end in
// CRLF, a CRLF inside a quoted value is read as LF; in any other file it is kept. A key that appears twice
// keeps its last value.
//
// Errors name line numbers only. They never contain any part of a value.
//
// Write produces a deterministic file (sorted by key) that Parse reads back to the same
// keys and values and that bash and zsh can source (set -a; . file) without running anything:
// values are bare, single-quoted (literal) or, when they hold a quote or a line break,
// double-quoted with \ " $ and ` escaped.
package dotenv

import (
	"fmt"
	"sort"
	"strings"
)

// Entry is one variable. Line is the 1-based line of the (last) definition; Write ignores it.
type Entry struct {
	Key   string
	Value string
	Line  int
}

// Problem is one thing wrong with the input, located by line only.
type Problem struct {
	Line int
	Msg  string
}

// ParseError lists what is wrong with a file. Its message has line numbers and fixed
// descriptions only, never values.
type ParseError struct {
	Problems []Problem
}

const maxListedProblems = 10

func (e *ParseError) Error() string {
	var parts []string
	for i, p := range e.Problems {
		if i == maxListedProblems {
			parts = append(parts, fmt.Sprintf("and %d more", len(e.Problems)-maxListedProblems))
			break
		}
		parts = append(parts, fmt.Sprintf("line %d: %s", p.Line, p.Msg))
	}
	return strings.Join(parts, "; ")
}

// ValidKey reports whether k is a valid variable name: [A-Za-z_][A-Za-z0-9_]*.
func ValidKey(k string) bool {
	if k == "" {
		return false
	}
	for i := 0; i < len(k); i++ {
		c := k[i]
		switch {
		case c == '_', c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z':
		case c >= '0' && c <= '9' && i > 0:
		default:
			return false
		}
	}
	return true
}

func isBlank(c byte) bool { return c == ' ' || c == '\t' }

// Parse reads a .env document. On error it returns a *ParseError and no entries.
func Parse(data []byte) ([]Entry, error) {
	s := string(data)
	s = strings.TrimPrefix(s, "\ufeff")
	var (
		entries []Entry
		quoted  []bool // parallel to entries: the value came from a quoted string
		index   = map[string]int{}
		probs   []Problem
		line    = 1
		pos     = 0
		crlf    int // top-level line ends written CRLF
		lf      int // top-level line ends written LF
	)
	problem := func(l int, msg string) { probs = append(probs, Problem{l, msg}) }

	for pos < len(s) {
		// Skip leading blanks.
		for pos < len(s) && isBlank(s[pos]) {
			pos++
		}
		if pos >= len(s) {
			break
		}
		switch s[pos] {
		case '\n':
			if pos > 0 && s[pos-1] == '\r' {
				crlf++
			} else {
				lf++
			}
			pos++
			line++
			continue
		case '\r':
			pos++
			continue
		case '#':
			for pos < len(s) && s[pos] != '\n' {
				pos++
			}
			continue
		}
		startLine := line

		// Optional "export" prefix: the word followed by blanks and then a name that is not "=".
		if strings.HasPrefix(s[pos:], "export") && pos+6 < len(s) && isBlank(s[pos+6]) {
			p := pos + 6
			for p < len(s) && isBlank(s[p]) {
				p++
			}
			if p < len(s) && s[p] != '=' && s[p] != '\n' && s[p] != '\r' {
				pos = p
			}
		}

		// Key: up to '=' on this line.
		keyStart := pos
		for pos < len(s) && s[pos] != '=' && s[pos] != '\n' {
			pos++
		}
		if pos >= len(s) || s[pos] != '=' {
			problem(startLine, "missing '=' after the variable name")
			continue // pos is at the end of the line or input
		}
		key := strings.TrimRight(s[keyStart:pos], " \t\r")
		pos++ // '='

		val, next, nl, isQuoted, perr := parseValue(s, pos)
		if perr != "" {
			problem(startLine, perr)
			if perr == errUnterminated {
				break // the rest of the file is inside the quote
			}
			pos = next
			line += nl
			continue
		}
		pos = next
		line += nl
		if !ValidKey(key) {
			problem(startLine, "invalid variable name (use letters, digits and _, not starting with a digit)")
			continue
		}
		e := Entry{Key: key, Value: val, Line: startLine}
		if i, dup := index[key]; dup {
			entries[i], quoted[i] = e, isQuoted
		} else {
			index[key] = len(entries)
			entries = append(entries, e)
			quoted = append(quoted, isQuoted)
		}
	}
	if len(probs) > 0 {
		return nil, &ParseError{Problems: probs}
	}
	// A file written on Windows has CRLF everywhere: a line break inside a quoted value is
	// then a line break, not part of the value. Any other file keeps its CRs.
	if crlf > 0 && lf == 0 {
		for i := range entries {
			if quoted[i] {
				entries[i].Value = strings.ReplaceAll(entries[i].Value, "\r\n", "\n")
			}
		}
	}
	return entries, nil
}

const (
	errUnterminated = "unterminated quote"
	errAfterQuote   = "unexpected text after the closing quote"
)

// parseValue reads the value that starts at s[pos:] (just after '='). It returns the value,
// the position after the line (or after the closing quote's line), the number of newlines
// consumed, whether the value was quoted, and a problem description ("" when fine).
func parseValue(s string, pos int) (val string, next, newlines int, quoted bool, problem string) {
	// Find the first non-blank to see whether the value is quoted.
	p := pos
	for p < len(s) && isBlank(s[p]) {
		p++
	}
	if p < len(s) && (s[p] == '\'' || s[p] == '"') {
		quote := s[p]
		var v string
		var end int
		var nl int
		var ok bool
		if quote == '\'' {
			v, end, nl, ok = readSingle(s, p+1)
		} else {
			v, end, nl, ok = readDouble(s, p+1)
		}
		if !ok {
			return "", len(s), 0, true, errUnterminated
		}
		// Only blanks and an optional comment may follow the closing quote.
		q := end
		for q < len(s) && isBlank(s[q]) {
			q++
		}
		bad := false
		if q < len(s) && s[q] != '\n' && s[q] != '\r' {
			if s[q] != '#' || q == end {
				bad = true
			}
		}
		for q < len(s) && s[q] != '\n' {
			q++
		}
		if bad {
			return "", q, nl, true, errAfterQuote
		}
		return v, q, nl, true, ""
	}

	// Unquoted: to the end of the line.
	e := pos
	for e < len(s) && s[e] != '\n' {
		e++
	}
	raw := s[pos:e]
	for i := 1; i < len(raw); i++ {
		if raw[i] == '#' && isBlank(raw[i-1]) {
			raw = raw[:i]
			break
		}
	}
	return strings.Trim(raw, " \t\r"), e, 0, false, ""
}

// readSingle reads a literal single-quoted value starting after the opening quote.
func readSingle(s string, pos int) (v string, end, newlines int, ok bool) {
	i := strings.IndexByte(s[pos:], '\'')
	if i < 0 {
		return "", 0, 0, false
	}
	raw := s[pos : pos+i]
	return raw, pos + i + 1, strings.Count(raw, "\n"), true
}

// readDouble reads a double-quoted value with escapes, starting after the opening quote.
func readDouble(s string, pos int) (v string, end, newlines int, ok bool) {
	var b strings.Builder
	for i := pos; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '"':
			return b.String(), i + 1, newlines, true
		case c == '\\' && i+1 < len(s):
			i++
			switch s[i] {
			case 'n':
				b.WriteByte('\n')
			case 'r':
				b.WriteByte('\r')
			case 't':
				b.WriteByte('\t')
			case '"', '\\', '$', '`':
				b.WriteByte(s[i])
			case '\n':
				newlines++
				b.WriteString("\\\n")
			default: // unknown escape: keep it as written (e.g. a Windows path)
				b.WriteByte('\\')
				b.WriteByte(s[i])
			}
		case c == '\n':
			newlines++
			b.WriteByte('\n')
		default:
			b.WriteByte(c)
		}
	}
	return "", 0, 0, false
}

// safeValue reports whether v can be written without quotes.
func safeValue(v string) bool {
	if v == "" {
		return false
	}
	for i := 0; i < len(v); i++ {
		c := v[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		case strings.IndexByte("_./:@,+-", c) >= 0:
		default:
			return false
		}
	}
	return true
}

// quoteEscaper escapes what a shell would still interpret inside double quotes. Line breaks
// and tabs stay as they are: a shell keeps them, and "\n" would be read by bash as a backslash.
var quoteEscaper = strings.NewReplacer(`\`, `\\`, `"`, `\"`, `$`, `\$`, "`", "\\`")

// Quote returns v as it is written in a .env file, so that Parse reads it back exactly and
// bash and zsh (set -a; . file) assign exactly v without running anything:
//
//   - only safe characters (letters, digits and _ . / : @ , + -): bare;
//   - no ' and no line break (CR or LF): single-quoted, which is literal everywhere;
//   - otherwise double-quoted with \ " $ and ` escaped and line breaks written as they are.
func Quote(v string) string {
	switch {
	case safeValue(v):
		return v
	case !strings.ContainsAny(v, "'\r\n"):
		return "'" + v + "'"
	}
	return `"` + quoteEscaper.Replace(v) + `"`
}

// Write renders entries as KEY=value lines sorted by key (stable for equal keys). Keys must
// already be valid; Line is ignored. The result ends with a newline unless entries is empty.
func Write(entries []Entry) []byte {
	sorted := make([]Entry, len(entries))
	copy(sorted, entries)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].Key < sorted[j].Key })
	var b strings.Builder
	for _, e := range sorted {
		b.WriteString(e.Key)
		b.WriteByte('=')
		b.WriteString(Quote(e.Value))
		b.WriteByte('\n')
	}
	return []byte(b.String())
}
