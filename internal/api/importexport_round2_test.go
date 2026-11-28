package api

import (
	"encoding/binary"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"
	"unicode/utf16"

	"github.com/kernelv5/envpin/internal/store"
	"github.com/kernelv5/envpin/internal/wire"
)

func utf16Body(s string, bigEndian, bom bool) string {
	var out []byte
	order := binary.AppendByteOrder(binary.LittleEndian)
	if bigEndian {
		order = binary.BigEndian
	}
	if bom {
		out = order.AppendUint16(out, 0xFEFF)
	}
	for _, u := range utf16.Encode([]rune(s)) {
		out = order.AppendUint16(out, u)
	}
	return string(out)
}

func TestImportEmptyValuesAreSkippedWithWarnings(t *testing.T) {
	const secretish = "empty-test-value-QQQ777"
	tests := []struct {
		name string
		body string
		want []string // imported
		warn []string
	}{
		{"env", "GOOD=" + secretish + "\nEMPTY=\nQUOTED=\"\"\nSINGLE=''\nLAST=x2\n", []string{"GOOD", "LAST"}, []string{"EMPTY: empty value, skipped", "QUOTED: empty value, skipped", "SINGLE: empty value, skipped"}},
		{"flat json", `{"GOOD":"` + secretish + `","EMPTY":""}`, []string{"GOOD"}, []string{"EMPTY: empty value, skipped"}},
		{"items json", `[{"key":"GOOD","value":"` + secretish + `"},{"key":"NOVAL"},{"key":"EMPTY","value":""}]`, []string{"GOOD"}, []string{"EMPTY: empty value, skipped", "NOVAL: empty value, skipped"}},
		{"only empties", "A=\nB=\n", []string{}, []string{"A: empty value, skipped", "B: empty value, skipped"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			e := newImpEnv(t)
			e.secrets = append(e.secrets, secretish)
			w := e.importAs("rw", "scratch", "", tc.body)
			wantStatus(t, w, 200)
			res := decode[wire.ImportResult](t, w)
			if !reflect.DeepEqual(res.Imported, tc.want) || !reflect.DeepEqual(res.Warnings, tc.warn) {
				t.Fatalf("result %+v", res)
			}
			if strings.Contains(w.Body.String(), secretish) {
				t.Fatalf("response echoes a value: %s", w.Body.String())
			}
			for _, k := range []string{"EMPTY", "QUOTED", "SINGLE", "NOVAL", "A", "B"} {
				if _, ok := e.wsItems("scratch")[k]; ok {
					t.Errorf("%s was stored", k)
				}
			}
			evs := e.auditEvents(store.AuditFilter{Action: "import", Limit: 5})
			if len(evs) != 1 || !strings.Contains(evs[0].Detail, fmt.Sprintf("warnings=%d", len(tc.warn))) {
				t.Fatalf("audit %+v", evs)
			}
			e.assertNoValuesInAudit()
		})
	}
	// an empty value does not hide other problems of the same entry
	e := newImpEnv(t)
	w := e.importAs("rw", "scratch", "", `[{"key":"1bad","value":""}]`)
	wantError(t, w, 400, "bad_request")
}

func TestImportUTF16(t *testing.T) {
	const src = "# comment\r\nUTF_A=value-é-世界-🔐\r\nexport UTF_B = 'second value'\r\n"
	for _, tc := range []struct {
		name string
		body string
	}{
		{"LE with BOM (PowerShell 5.1)", utf16Body(src, false, true)},
		{"BE with BOM", utf16Body(src, true, true)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newImpEnv(t)
			w := e.importAs("rw", "scratch", "", tc.body)
			wantStatus(t, w, 200)
			got := e.wsItems("scratch")
			if got["UTF_A"].Value != "value-é-世界-🔐" || got["UTF_B"].Value != "second value" || len(got) != 2 {
				t.Fatalf("items = %+v", got)
			}
		})
	}
	t.Run("json LE", func(t *testing.T) {
		e := newImpEnv(t)
		w := e.importAs("rw", "scratch", "", utf16Body(`{"J_A":"jé世"}`, false, true))
		wantStatus(t, w, 200)
		if v := e.wsItems("scratch")["J_A"].Value; v != "jé世" {
			t.Fatalf("J_A = %q", v)
		}
	})
	t.Run("explicit format", func(t *testing.T) {
		e := newImpEnv(t)
		wantStatus(t, e.importAs("rw", "scratch", "?format=env", utf16Body("X_A=1\n", false, true)), 200)
	})
	t.Run("odd length", func(t *testing.T) {
		e := newImpEnv(t)
		wantError(t, e.importAs("rw", "scratch", "", utf16Body("A=1\n", false, true)+"x"), 400, "bad_request")
	})
	t.Run("only a BOM", func(t *testing.T) {
		e := newImpEnv(t)
		w := e.importAs("rw", "scratch", "", "\xff\xfe")
		wantStatus(t, w, 200)
	})
}

func TestImportOverwriteNeverChangesType(t *testing.T) {
	e := newImpEnv(t)
	e.put("scratch", store.Item{Key: "FOO", Type: store.TypeNote, Value: "note body stays", Sensitive: true})
	e.put("scratch", store.Item{Key: "BAR", Type: store.TypeSecret, Value: "secret-bar-1", Sensitive: true})
	e.secrets = append(e.secrets, "new-foo-value", "new-bar-note")

	w := e.importAs("rw", "scratch", "?overwrite=true", "FOO=new-foo-value\nOTHER=fresh-1\n")
	wantStatus(t, w, 200)
	res := decode[wire.ImportResult](t, w)
	if !reflect.DeepEqual(res.Skipped, []string{"FOO"}) || !reflect.DeepEqual(res.Imported, []string{"OTHER"}) ||
		!reflect.DeepEqual(res.Warnings, []string{"FOO exists as a note; not overwritten"}) {
		t.Fatalf("result %+v", res)
	}
	foo := e.wsItems("scratch")["FOO"]
	if foo.Type != store.TypeNote || foo.Value != "note body stays" || foo.Version != 1 {
		t.Fatalf("FOO = %+v", foo)
	}

	// the other direction: a note import over an existing secret
	w = e.importAs("rw", "scratch", "?overwrite=true", `[{"key":"BAR","type":"note","value":"new-bar-note"}]`)
	wantStatus(t, w, 200)
	res = decode[wire.ImportResult](t, w)
	if !reflect.DeepEqual(res.Skipped, []string{"BAR"}) || !reflect.DeepEqual(res.Warnings, []string{"BAR exists as a secret; not overwritten"}) {
		t.Fatalf("result %+v", res)
	}
	if bar := e.wsItems("scratch")["BAR"]; bar.Type != store.TypeSecret || bar.Value != "secret-bar-1" {
		t.Fatalf("BAR = %+v", bar)
	}
	// without --overwrite it is a plain skip, no warning needed
	w = e.importAs("rw", "scratch", "", "FOO=again\n")
	if res = decode[wire.ImportResult](t, w); len(res.Warnings) != 0 || !reflect.DeepEqual(res.Skipped, []string{"FOO"}) {
		t.Fatalf("result %+v", res)
	}
	e.assertNoValuesInAudit()
}

func TestImportOverwriteUnchanged(t *testing.T) {
	e := newImpEnv(t)
	exp := time.Date(2031, 1, 2, 3, 4, 5, 0, time.UTC)
	e.put("scratch", store.Item{Key: "SAME", Value: "same-value-1", Sensitive: false, Tags: []string{"b", "a"}, Description: "d", ExpiresAt: &exp})
	e.put("scratch", store.Item{Key: "DIFF", Value: "diff-value-1", Sensitive: true})
	e.put("scratch", store.Item{Key: "A note", Type: store.TypeNote, Value: "body", Sensitive: true, Tags: []string{"n"}})

	// flat/.env: same value keeps all metadata, so nothing changes; a new value is an update
	w := e.importAs("rw", "scratch", "?overwrite=true", "SAME=same-value-1\nDIFF=diff-value-2\n")
	wantStatus(t, w, 200)
	res := decode[wire.ImportResult](t, w)
	if !reflect.DeepEqual(res.Unchanged, []string{"SAME"}) || !reflect.DeepEqual(res.Updated, []string{"DIFF"}) || len(res.Imported) != 0 || len(res.Skipped) != 0 {
		t.Fatalf("result %+v", res)
	}
	got := e.wsItems("scratch")
	if got["SAME"].Version != 1 || got["DIFF"].Version != 2 {
		t.Fatalf("versions SAME=%d DIFF=%d", got["SAME"].Version, got["DIFF"].Version)
	}

	// an added tag is a change, even with the same value
	w = e.importAs("rw", "scratch", "?overwrite=true&tag=extra", "SAME=same-value-1\n")
	res = decode[wire.ImportResult](t, w)
	if !reflect.DeepEqual(res.Updated, []string{"SAME"}) || len(res.Unchanged) != 0 {
		t.Fatalf("result %+v", res)
	}
	// ... but a tag it already has is not (any order)
	w = e.importAs("rw", "scratch", "?overwrite=true&tag=a&tag=extra", "SAME=same-value-1\n")
	if res = decode[wire.ImportResult](t, w); !reflect.DeepEqual(res.Unchanged, []string{"SAME"}) {
		t.Fatalf("result %+v", res)
	}

	// item format: identical metadata -> unchanged; any difference -> updated
	body := func(desc string, sens bool) string {
		return fmt.Sprintf(`[{"key":"A note","type":"note","value":"body","sensitive":%t,"tags":["n"],"description":%q}]`, sens, desc)
	}
	w = e.importAs("rw", "scratch", "?overwrite=true", body("", true))
	if res = decode[wire.ImportResult](t, w); !reflect.DeepEqual(res.Unchanged, []string{"A note"}) {
		t.Fatalf("result %+v", res)
	}
	w = e.importAs("rw", "scratch", "?overwrite=true", body("now with a description", true))
	if res = decode[wire.ImportResult](t, w); !reflect.DeepEqual(res.Updated, []string{"A note"}) {
		t.Fatalf("result %+v", res)
	}
	if n := e.wsItems("scratch")["A note"]; n.Version != 2 || n.Description != "now with a description" {
		t.Fatalf("note = %+v", n)
	}
	// unchanged is empty (and absent from the JSON) when there is none
	w = e.importAs("rw", "scratch", "", "BRAND_NEW=x1\n")
	if strings.Contains(w.Body.String(), "unchanged") || strings.Contains(w.Body.String(), "warnings") {
		t.Fatalf("body = %s", w.Body.String())
	}
	e.assertNoValuesInAudit()
}

func TestImportLargeIsOneTransaction(t *testing.T) {
	e := newImpEnv(t)
	var b strings.Builder
	const n = 3000
	for i := 0; i < n; i++ {
		fmt.Fprintf(&b, "BULK_%04d=value-%d\n", i, i)
	}
	start := time.Now()
	w := e.importAs("rw", "scratch", "", b.String())
	wantStatus(t, w, 200)
	if d := time.Since(start); d > 20*time.Second {
		t.Fatalf("importing %d items took %s", n, d)
	}
	if res := decode[wire.ImportResult](t, w); len(res.Imported) != n {
		t.Fatalf("imported %d", len(res.Imported))
	}
	// overwrite of the same file changes nothing and writes nothing
	w = e.importAs("rw", "scratch", "?overwrite=true", b.String())
	if res := decode[wire.ImportResult](t, w); len(res.Unchanged) != n || len(res.Updated) != 0 {
		t.Fatalf("unchanged %d updated %d", len(res.Unchanged), len(res.Updated))
	}
}

func TestExportHeaderIsASCII(t *testing.T) {
	e := newImpEnv(t)
	for _, q := range []string{"", "?tag=nothing"} {
		w := e.as("rw", "GET", impBase+"dev/export"+q, nil)
		wantStatus(t, w, 200)
		for _, line := range strings.Split(w.Body.String(), "\n") {
			if !strings.HasPrefix(line, "#") {
				continue
			}
			for _, r := range line {
				if r > 0x7e {
					t.Fatalf("non-ASCII %q in header line %q", r, line)
				}
			}
		}
	}
}
