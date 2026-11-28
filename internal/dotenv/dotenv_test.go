package dotenv

import (
	"errors"
	"math/rand"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"
)

func asMap(es []Entry) map[string]string {
	m := map[string]string{}
	for _, e := range es {
		m[e.Key] = e.Value
	}
	return m
}

func TestParse(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want map[string]string
	}{
		{"empty", "", map[string]string{}},
		{"only comments and blanks", "# hi\n\n   \n\t# more\n", map[string]string{}},
		{"simple", "A=1\nB=two\n", map[string]string{"A": "1", "B": "two"}},
		{"no trailing newline", "A=1", map[string]string{"A": "1"}},
		{"export prefix", "export A=1\nexport   B=2\nexport\tC=3\n", map[string]string{"A": "1", "B": "2", "C": "3"}},
		{"export is a key", "export=1\nexport = 2\n", map[string]string{"export": "2"}},
		{"exported_var key", "exported=1\n", map[string]string{"exported": "1"}},
		{"spaces around =", "A = 1\n  B =\tx y \n", map[string]string{"A": "1", "B": "x y"}},
		{"empty value", "A=\nB=   \nC=\"\"\nD=''\n", map[string]string{"A": "", "B": "", "C": "", "D": ""}},
		{"inline comment", "A=1 # note\nB=2\t#note\nC=3 #\n", map[string]string{"A": "1", "B": "2", "C": "3"}},
		{"hash without space stays", "A=ab#cd\nB=#start\nC=a#b #c\n", map[string]string{"A": "ab#cd", "B": "#start", "C": "a#b"}},
		{"hash after = and space is a comment", "A= # nothing\n", map[string]string{"A": ""}},
		{"url with = and &", "U=https://h/p?a=1&b=2\n", map[string]string{"U": "https://h/p?a=1&b=2"}},
		{"single quoted literal", `A='a b # not comment $HOME \n "x"'` + "\n", map[string]string{"A": `a b # not comment $HOME \n "x"`}},
		{"single quoted multiline", "A='l1\nl2'\nB=2\n", map[string]string{"A": "l1\nl2", "B": "2"}},
		{"double quoted escapes", `A="a\nb\tc\rd\"e\\f\$g"` + "\n", map[string]string{"A": "a\nb\tc\rd\"e\\f$g"}},
		{"double quoted keeps hash and spaces", `A="  x # y  "` + "\n", map[string]string{"A": "  x # y  "}},
		{"double quoted unknown escape kept", `A="C:\temp\x"` + "\n", map[string]string{"A": "C:\temp\\x"}},
		{"double quoted backtick escape", "A=\"x\\`cmd\\`y\"\n", map[string]string{"A": "x`cmd`y"}},
		{"LF file keeps CRLF inside quotes", "A=\"a\r\nb\"\nB='c\r\nd'\nC=1\n", map[string]string{"A": "a\r\nb", "B": "c\r\nd", "C": "1"}},
		{"mixed endings keep CRLF inside quotes", "A=\"a\r\nb\"\r\nB=1\n", map[string]string{"A": "a\r\nb", "B": "1"}},
		{"comment line decides LF style", "# c\nA=\"a\r\nb\"\r\n", map[string]string{"A": "a\r\nb"}},
		{"double quoted multiline", "A=\"-----BEGIN-----\nabc\n-----END-----\"\nB=1\n", map[string]string{"A": "-----BEGIN-----\nabc\n-----END-----", "B": "1"}},
		{"json blob", `J='{"a":[1,2],"b":"x y"}'` + "\n", map[string]string{"J": `{"a":[1,2],"b":"x y"}`}},
		{"comment after quote", "A=\"x\" # c\nB='y'\t# c2\n", map[string]string{"A": "x", "B": "y"}},
		{"CRLF", "A=1\r\nB=\"x\r\ny\"\r\n# c\r\nC='p\r\nq'\r\n", map[string]string{"A": "1", "B": "x\ny", "C": "p\nq"}},
		{"BOM", "\ufeffA=1\n", map[string]string{"A": "1"}},
		{"duplicate last wins", "A=1\nB=2\nA=3\n", map[string]string{"A": "3", "B": "2"}},
		{"indented", "   A=1\n\tB=2\n", map[string]string{"A": "1", "B": "2"}},
		{"unicode", "A=héllo 世界 🔐\n", map[string]string{"A": "héllo 世界 🔐"}},
		{"apostrophe inside unquoted", "A=it's\n", map[string]string{"A": "it's"}},
		{"underscore key", "_A_1=x\n", map[string]string{"_A_1": "x"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			es, err := Parse([]byte(tc.in))
			if err != nil {
				t.Fatalf("Parse: %v", err)
			}
			if got := asMap(es); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestParseLines(t *testing.T) {
	in := "# c\n\nA=1\nB='x\ny'\nC=3\nA=4\n"
	es, err := Parse([]byte(in))
	if err != nil {
		t.Fatal(err)
	}
	// duplicates keep the first position and the last definition's line
	want := []Entry{{"A", "4", 7}, {"B", "x\ny", 4}, {"C", "3", 6}}
	if !reflect.DeepEqual(es, want) {
		t.Fatalf("got %+v, want %+v", es, want)
	}
}

func TestParseErrors(t *testing.T) {
	const secret = "SUPERSECRETVALUE"
	tests := []struct {
		name string
		in   string
		want []string // substrings of the message
	}{
		{"invalid key", "A=1\n1BAD=" + secret + "\n", []string{"line 2", "invalid variable name"}},
		{"key with space", "MY KEY=" + secret + "\n", []string{"line 1", "invalid variable name"}},
		{"key with dash", "\n\nA-B=" + secret + "\n", []string{"line 3"}},
		{"no equals", "A=1\nJUSTWORD\n", []string{"line 2", "missing '='"}},
		{"empty key", "=" + secret + "\n", []string{"line 1"}},
		{"unterminated double", "A=1\nB=\"" + secret + "\nmore\n", []string{"line 2", "unterminated"}},
		{"unterminated single", "A='" + secret + "\n", []string{"line 1", "unterminated"}},
		{"text after quote", "A=\"x\"" + secret + "\n", []string{"line 1", "after the closing quote"}},
		{"several", "1X=a\nok=b\n2Y=c\n", []string{"line 1", "line 3"}},
		{"bad key after multiline", "A='l1\nl2'\n9=" + secret + "\n", []string{"line 3"}},
		{"bad key with multiline value", "9K='" + secret + "\n" + secret + "'\nB=1\nC D=1\n", []string{"line 1", "line 4"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			es, err := Parse([]byte(tc.in))
			if err == nil {
				t.Fatalf("expected an error, got %v", es)
			}
			var pe *ParseError
			if !errors.As(err, &pe) {
				t.Fatalf("error type %T", err)
			}
			if es != nil {
				t.Fatalf("entries returned with an error")
			}
			for _, w := range tc.want {
				if !strings.Contains(err.Error(), w) {
					t.Errorf("error %q lacks %q", err, w)
				}
			}
			if strings.Contains(err.Error(), secret) {
				t.Errorf("error leaks the value: %q", err)
			}
		})
	}
}

func TestParseErrorListIsCapped(t *testing.T) {
	var b strings.Builder
	for i := 0; i < 30; i++ {
		b.WriteString("1bad=x\n")
	}
	_, err := Parse([]byte(b.String()))
	if err == nil || !strings.Contains(err.Error(), "and 20 more") {
		t.Fatalf("err = %v", err)
	}
}

func TestWrite(t *testing.T) {
	got := string(Write([]Entry{
		{Key: "B", Value: "two words"},
		{Key: "A", Value: "plain-value_1.2/x:y@z,+"},
		{Key: "C", Value: ""},
		{Key: "D", Value: "a\"b\\c$d\ne\rf\tg"},
		{Key: "E", Value: "https://h/p?a=1&b=2"},
		{Key: "F", Value: "#hash"},
		{Key: "G", Value: "it's"},
		{Key: "H", Value: "x`cmd` $(y)"},
		{Key: "I", Value: "it's `c` $(y)"},
	}))
	want := "A=plain-value_1.2/x:y@z,+\nB='two words'\nC=''\nD=\"a\\\"b\\\\c\\$d\ne\rf\tg\"\nE='https://h/p?a=1&b=2'\nF='#hash'\nG=\"it's\"\nH='x`cmd` $(y)'\nI=\"it's \\`c\\` \\$(y)\"\n"
	if got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
	if string(Write(nil)) != "" {
		t.Fatal("Write(nil) should be empty")
	}
}

func TestWriteDeterministic(t *testing.T) {
	a := Write([]Entry{{Key: "Z", Value: "1"}, {Key: "A", Value: "2"}, {Key: "M", Value: "3"}})
	b := Write([]Entry{{Key: "M", Value: "3"}, {Key: "Z", Value: "1"}, {Key: "A", Value: "2"}})
	if string(a) != string(b) || string(a) != "A=2\nM=3\nZ=1\n" {
		t.Fatalf("%q vs %q", a, b)
	}
}

func TestValidKey(t *testing.T) {
	for k, want := range map[string]bool{"A": true, "_": true, "a1_B": true, "": false, "1a": false, "a-b": false, "a b": false, "é": false, "a.b": false} {
		if ValidKey(k) != want {
			t.Errorf("ValidKey(%q) = %v", k, !want)
		}
	}
}

func randValue(r *rand.Rand) string {
	pools := [][]rune{
		[]rune(`abcXYZ019_./:@,+- `),
		[]rune("\"'\\$#=&?%{}[]`~!^*()<>|;\n\r\t"),
		[]rune("éüñ世界🔐\u2028\u00a0\ufeff\u202e"),
		{0x01, 0x07, 0x1b, 0x7f, 0x85},
	}
	n := r.Intn(40)
	rs := make([]rune, 0, n)
	for i := 0; i < n; i++ {
		switch r.Intn(5) {
		case 0:
			rs = append(rs, rune(1+r.Intn(0xD7FF))) // never NUL
		default:
			p := pools[r.Intn(len(pools))]
			rs = append(rs, p[r.Intn(len(p))])
		}
	}
	return string(rs)
}

func TestRoundTripProperty(t *testing.T) {
	r := rand.New(rand.NewSource(20261125))
	fixed := []string{"", " ", "  lead", "trail  ", "#", "a #b", "'", "\"", "\\", "\\n", "$HOME", "line1\nline2", "a\r\nb", "\r", "-----BEGIN KEY-----\nabc\n-----END KEY-----\n", "x\\", "\\\\", "=", "a=b", "\ufeffx", "export FOO=1", "# c", "\n", "\n\n"}
	for i := 0; i < 3000; i++ {
		var vals []string
		if i < len(fixed) {
			vals = []string{fixed[i]}
		}
		for len(vals) < 1+r.Intn(5) {
			vals = append(vals, randValue(r))
		}
		var in []Entry
		keys := []string{"A", "B_1", "_c", "KEY", "Z9"}
		for j, v := range vals {
			in = append(in, Entry{Key: keys[j], Value: v})
		}
		out, err := Parse(Write(in))
		if err != nil {
			t.Fatalf("Parse(Write(%q)): %v\n%q", vals, err, Write(in))
		}
		if len(out) != len(in) {
			t.Fatalf("got %d entries, want %d: %q", len(out), len(in), Write(in))
		}
		if !reflect.DeepEqual(asMap(out), asMap(in)) {
			t.Fatalf("round trip differs:\nin  %q\nout %q\nfile %q", asMap(in), asMap(out), Write(in))
		}
	}
}

func TestRoundTripInvalidUTF8Bytes(t *testing.T) {
	v := "a\xffb\xc3"
	if utf8.ValidString(v) {
		t.Fatal("test value must be invalid UTF-8")
	}
	out, err := Parse(Write([]Entry{{Key: "K", Value: v}}))
	if err != nil || len(out) != 1 || out[0].Value != v {
		t.Fatalf("%v %+v", err, out)
	}
}

func FuzzParse(f *testing.F) {
	for _, s := range []string{"A=1", "export A='x\ny'", "A=\"\\n\"", "#c\nB = 2 # x", "A='"} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		es, err := Parse(data)
		if err != nil {
			return
		}
		// Whatever parses must survive a write/parse cycle.
		out, err := Parse(Write(es))
		if err != nil || !reflect.DeepEqual(asMap(out), asMap(es)) {
			t.Fatalf("round trip of %q failed: %v", data, err)
		}
	})
}
