package dotenv

import (
	"fmt"
	"strings"
	"testing"
)

// QA probe table: input -> expected map ("ERR" = must be a parse error). Values never leak into errors.
func TestQAParseTable(t *testing.T) {
	cases := []struct {
		name, in string
		want     map[string]string // nil = expect error
	}{
		{"export tab", "export\tA=1\n", map[string]string{"A": "1"}},
		{"export only", "export\n", nil},
		{"export key only", "export A\n", nil},
		{"key named export", "export=1\n", map[string]string{"export": "1"}},
		{"exportA", "exportA=1\n", map[string]string{"exportA": "1"}},
		{"export spaced eq", "export A = 1\n", map[string]string{"A": "1"}},
		{"quoted key", "\"A\"=1\n", nil},
		{"space in key", "A B=1\n", nil},
		{"empty key", "=x\n", nil},
		{"hash then eq", "# A=1\nB=2\n", map[string]string{"B": "2"}},
		{"indented comment", "   # A=1\nB=2\n", map[string]string{"B": "2"}},
		{"trailing backslash", "A=foo\\\nB=2\n", map[string]string{"A": "foo\\", "B": "2"}},
		{"quote then comment", "A=\"x\" # c\n", map[string]string{"A": "x"}},
		{"quote then text", "A='x'y\n", nil},
		{"sq with dq inside", "A='say \"hi\"'\n", map[string]string{"A": `say "hi"`}},
		{"dq with sq inside", "A=\"it's\"\n", map[string]string{"A": "it's"}},
		{"unquoted apostrophe", "A=it's fine\n", map[string]string{"A": "it's fine"}},
		{"unquoted dq inside", "A=ab\"cd\n", map[string]string{"A": `ab"cd`}},
		{"eq in unquoted", "A=x=y==\n", map[string]string{"A": "x=y=="}},
		{"hash no space", "A=x#y\n", map[string]string{"A": "x#y"}},
		{"hash tab", "A=x\t#y\n", map[string]string{"A": "x"}},
		{"value starts with hash (same as bash)", "A=#nothing\n", map[string]string{"A": "#nothing"}}, {"blank then hash", "A= #comment\n", map[string]string{"A": ""}},
		{"no trailing newline", "A=1", map[string]string{"A": "1"}},
		{"no trailing newline quoted", "A=\"1\"", map[string]string{"A": "1"}},
		{"crlf quoted multi", "A=\"l1\r\nl2\"\r\nB=2\r\n", map[string]string{"A": "l1\nl2", "B": "2"}},
		{"bom crlf", "\xef\xbb\xbfA=1\r\n", map[string]string{"A": "1"}},
		{"bom + comment", "\xef\xbb\xbf# hi\nA=1\n", map[string]string{"A": "1"}},
		{"nested double bom", "\xef\xbb\xbf\xef\xbb\xbfA=1\n", nil},
		{"unterminated sq", "A='abc\nB=2\n", nil},
		{"unterminated dq at eof", "A=\"abc", nil},
		{"dq escape at eof", "A=\"abc\\", nil},
		{"escaped quote only", "A=\"\\\"\"\n", map[string]string{"A": `"`}},
		{"esc backslash then quote", "A=\"\\\\\"\n", map[string]string{"A": `\`}},
		{"unicode key", "Ã„B=1\n", nil},
		{"unicode value", "A=æ—¥æœ¬èªž\n", map[string]string{"A": "æ—¥æœ¬èªž"}},
		{"nul value", "A=a\x00b\n", map[string]string{"A": "a\x00b"}},
		{"digit key", "1A=1\n", nil},
		{"long line", "A=" + strings.Repeat("x", 1<<20) + "\n", map[string]string{"A": strings.Repeat("x", 1<<20)}},
		{"only comments", "# a\n# b\n", map[string]string{}},
		{"only blank", "\n\n  \n", map[string]string{}},
		{"dq trailing spaces", "A=\"x\"   \n", map[string]string{"A": "x"}},
		{"sq multi-line crlf", "A='a\r\nb'\r\n", map[string]string{"A": "a\nb"}},
		{"var ref not expanded", "A=1\nB=${A}$A\n", map[string]string{"A": "1", "B": "${A}$A"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			es, err := Parse([]byte(c.in))
			if c.want == nil {
				if err == nil {
					t.Fatalf("expected error, got %v", es)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			got := map[string]string{}
			for _, e := range es {
				got[e.Key] = e.Value
			}
			if fmt.Sprint(got) != fmt.Sprint(c.want) {
				if len(c.name) > 0 && c.name != "long line" {
					t.Fatalf("got %q want %q", got, c.want)
				}
				t.Fatalf("mismatch")
			}
		})
	}
}

// Errors must never contain value text.
func TestQAErrorsNeverEchoValues(t *testing.T) {
	ins := []string{
		"A=\"TOPSECRET unterminated\nB=1\n",
		"1BAD=TOPSECRET\n",
		"TOPSECRETnoequals\n",
		"A=\"x\"TOPSECRET\n",
		"A='x'TOPSECRET\n",
		"A B=TOPSECRET\n",
		"\"TOPSECRET\"=1\n",
		"export TOPSECRET\n",
	}
	for _, in := range ins {
		_, err := Parse([]byte(in))
		if err == nil {
			t.Fatalf("expected error for %q", in)
		}
		if strings.Contains(err.Error(), "TOPSECRET") {
			t.Fatalf("error leaks input for %q: %v", in, err)
		}
	}
}

// Write -> Parse round trip for hostile values.
func TestQAWriteRoundTripHostile(t *testing.T) {
	vals := []string{
		"", " ", "  lead", "trail  ", "a b", "a\"b", "a'b", "a\\b", "a\\\\b", "a$b", "${X}", "`cmd`", "$(cmd)",
		"line1\nline2", "line1\r\nline2", "\r", "\t", "tab\there", "#hash", "a #b", "x=y", "-----BEGIN\nabc\n-----END\n",
		"æ—¥æœ¬èªžðŸ”", "\\n", "\\\n", "a\\", "'", "\"", "\\\"", "e\u0301", "\u2028", "\x01\x1b[31m",
		strings.Repeat("A", 100000), "export X=1", "# not a comment", "A=1\nB=2",
	}
	var es []Entry
	for i, v := range vals {
		es = append(es, Entry{Key: fmt.Sprintf("K%d", i), Value: v})
	}
	out := Write(es)
	back, err := Parse(out)
	if err != nil {
		t.Fatalf("parse of written file: %v", err)
	}
	if len(back) != len(es) {
		t.Fatalf("len %d != %d", len(back), len(es))
	}
	m := map[string]string{}
	for _, e := range back {
		m[e.Key] = e.Value
	}
	for i, v := range vals {
		// a lone CR inside value can't survive?
		if got := m[fmt.Sprintf("K%d", i)]; got != v {
			t.Errorf("value %d %q round-tripped to %q", i, v, got)
		}
	}
}

// Exhaustive-ish: every 1..3 combination of nasty atoms survives Write -> Parse, and a file
// converted to CRLF (git autocrlf) still reads back the same for values that only hold LF.
func TestQAWriteParseAtomCombos(t *testing.T) {
	atoms := []string{"'", "\"", "\\", "$", "`", "\n", "\r", "\r\n", " ", "#", "$(x)", "a", "!", "~", "*", ";", "&", "\t",
		"\u00e9", "=", "\\n", "\\$", "\\`", "\\\"", "\\\\", "\\\n", "${X}", "-", "\u2028"}
	var vals []string
	vals = append(vals, atoms...)
	for _, a := range atoms {
		for _, b := range atoms {
			vals = append(vals, a+b)
			for _, c := range atoms {
				vals = append(vals, a+b+c)
			}
		}
	}
	var es []Entry
	for i, v := range vals {
		es = append(es, Entry{Key: fmt.Sprintf("K%d", i), Value: v})
	}
	out := Write(es)
	check := func(label string, data []byte, wantLFOnly bool) {
		back, err := Parse(data)
		if err != nil {
			t.Fatalf("%s: parse: %v", label, err)
		}
		if len(back) != len(es) {
			t.Fatalf("%s: %d entries, want %d", label, len(back), len(es))
		}
		bad := 0
		m := map[string]string{}
		for _, e := range back {
			m[e.Key] = e.Value
		}
		for i, v := range vals {
			if wantLFOnly && strings.Contains(v, "\r") {
				continue
			}
			if got := m[fmt.Sprintf("K%d", i)]; got != v {
				bad++
				if bad < 5 {
					t.Errorf("%s: %q -> %q", label, v, got)
				}
			}
		}
		if bad > 0 {
			t.Fatalf("%s: %d values changed", label, bad)
		}
	}
	check("plain", out, false)
	check("crlf-converted", []byte(strings.ReplaceAll(string(out), "\n", "\r\n")), true)
}
