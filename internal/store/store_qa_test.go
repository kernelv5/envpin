package store

// QA adversarial tests for T02 (encrypted store). These only use the public
// behaviour plus raw bbolt access to simulate someone tampering with the file.

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	bolt "go.etcd.io/bbolt"

	"github.com/kernelv5/envpin/internal/crypto"
)

func qaStore(t *testing.T) (*Store, []byte, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "data", "envpin.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	kek, err := crypto.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Unlock(kek); err != nil {
		t.Fatal(err)
	}
	return s, kek, path
}

func qaPut(t *testing.T, s *Store, ws string, it Item) *Item {
	t.Helper()
	out, err := s.PutItem(ws, it, "qa")
	if err != nil {
		t.Fatalf("PutItem(%q): %v", it.Key, err)
	}
	return out
}

func qaSec(key, val string, tags ...string) Item {
	return Item{Key: key, Value: val, Type: TypeSecret, Sensitive: true, Tags: tags}
}

func qaRawItem(t *testing.T, s *Store, ws, key string) []byte {
	t.Helper()
	var out []byte
	err := s.db.View(func(tx *bolt.Tx) error {
		out = clone(tx.Bucket(bItems).Bucket([]byte(ws)).Get([]byte(key)))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func qaSetRawItem(t *testing.T, s *Store, ws, key string, raw []byte) {
	t.Helper()
	err := s.db.Update(func(tx *bolt.Tx) error {
		return tx.Bucket(bItems).Bucket([]byte(ws)).Put([]byte(key), raw)
	})
	if err != nil {
		t.Fatal(err)
	}
}

func qaRawHist(t *testing.T, s *Store, ws, key string, v int) []byte {
	t.Helper()
	var out []byte
	_ = s.db.View(func(tx *bolt.Tx) error {
		out = clone(tx.Bucket(bHistory).Get(histKey(ws, key, v)))
		return nil
	})
	return out
}

func qaSetRawHist(t *testing.T, s *Store, ws, key string, v int, raw []byte) {
	t.Helper()
	err := s.db.Update(func(tx *bolt.Tx) error {
		return tx.Bucket(bHistory).Put(histKey(ws, key, v), raw)
	})
	if err != nil {
		t.Fatal(err)
	}
}

func qaHistCount(t *testing.T, s *Store, ws, key string) int {
	t.Helper()
	n := 0
	_ = s.db.View(func(tx *bolt.Tx) error {
		p := histPrefix(ws, key)
		c := tx.Bucket(bHistory).Cursor()
		for k, _ := c.Seek(p); k != nil && hasPrefix(k, p); k, _ = c.Next() {
			n++
		}
		return nil
	})
	return n
}

// ---------------------------------------------------------------- tampering

// A whole record copied from one key to another (same workspace) must not be
// served as the other key.
func TestQASwapWholeRecordSameWorkspace(t *testing.T) {
	s, _, _ := qaStore(t)
	qaPut(t, s, "default", qaSec("DB_PASSWORD_DEV", "dev-secret"))
	qaPut(t, s, "default", qaSec("DB_PASSWORD_PROD", "prod-secret"))
	qaSetRawItem(t, s, "default", "DB_PASSWORD_PROD", qaRawItem(t, s, "default", "DB_PASSWORD_DEV"))
	it, err := s.GetItem("default", "DB_PASSWORD_PROD")
	if err == nil {
		t.Fatalf("GetItem(DB_PASSWORD_PROD) succeeded after record swap: key=%q value=%q (wrong secret served)", it.Key, it.Value)
	}
	items, err := s.QueryItems("default", Query{})
	if err == nil {
		for _, x := range items {
			t.Logf("QueryItems returned %q=%q", x.Key, x.Value)
		}
		t.Errorf("QueryItems accepted swapped record")
	}
}

func TestQASwapWholeRecordAcrossWorkspaces(t *testing.T) {
	s, _, _ := qaStore(t)
	if err := s.CreateWorkspace("prod"); err != nil {
		t.Fatal(err)
	}
	qaPut(t, s, "default", qaSec("TOKEN", "dev-token"))
	qaPut(t, s, "prod", qaSec("TOKEN", "prod-token"))
	qaSetRawItem(t, s, "prod", "TOKEN", qaRawItem(t, s, "default", "TOKEN"))
	if it, err := s.GetItem("prod", "TOKEN"); err == nil {
		t.Fatalf("record from other workspace served: %q", it.Value)
	}
}

func TestQASwapFieldsInsideRecord(t *testing.T) {
	s, _, _ := qaStore(t)
	qaPut(t, s, "default", Item{Key: "K", Value: "the-value", Type: TypeSecret, Description: "the-desc"})
	var r itemRec
	_ = json.Unmarshal(qaRawItem(t, s, "default", "K"), &r)
	r.Desc, r.Value = r.Value, r.Desc // swap value <-> description ciphertexts
	raw, _ := json.Marshal(r)
	qaSetRawItem(t, s, "default", "K", raw)
	if it, err := s.GetItem("default", "K"); err == nil {
		t.Fatalf("value/description ciphertext swap accepted: %+v", it)
	}
}

func TestQASwapHistoryAcrossKeys(t *testing.T) {
	s, _, _ := qaStore(t)
	qaPut(t, s, "default", qaSec("AAA", "a1"))
	qaPut(t, s, "default", qaSec("AAA", "a2"))
	qaPut(t, s, "default", qaSec("BBB", "b1"))
	qaPut(t, s, "default", qaSec("BBB", "b2"))
	qaSetRawHist(t, s, "default", "BBB", 1, qaRawHist(t, s, "default", "AAA", 1))
	vs, err := s.ItemVersions("default", "BBB")
	if err == nil {
		for _, v := range vs {
			t.Logf("BBB history shows key=%q v%d value=%q", v.Key, v.Version, v.Value)
		}
		t.Errorf("history record of AAA accepted as history of BBB")
	}
	if it, err := s.RollbackItem("default", "BBB", 1, "qa"); err == nil {
		t.Errorf("rollback of BBB to swapped history produced value %q (key=%q)", it.Value, it.Key)
		if a, err := s.GetItem("default", "AAA"); err == nil {
			t.Logf("AAA after rollback(BBB): v%d value=%q", a.Version, a.Value)
		}
	}
}

func TestQASwapHistoryBetweenVersions(t *testing.T) {
	s, _, _ := qaStore(t)
	for i := 1; i <= 4; i++ {
		qaPut(t, s, "default", qaSec("K", fmt.Sprintf("val-%d", i)))
	}
	// history now has v1..v3. Put v3's record under v1's location.
	qaSetRawHist(t, s, "default", "K", 1, qaRawHist(t, s, "default", "K", 3))
	vs, err := s.ItemVersions("default", "K")
	if err == nil {
		seen := map[int]int{}
		for _, v := range vs {
			seen[v.Version]++
		}
		for v, n := range seen {
			if n > 1 {
				t.Errorf("version %d listed %d times after history swap (silent corruption)", v, n)
			}
		}
	}
	// Value-only ciphertext swap between versions must fail.
	var r1, r3 itemRec
	_ = json.Unmarshal(qaRawHist(t, s, "default", "K", 2), &r1)
	_ = json.Unmarshal(qaRawHist(t, s, "default", "K", 3), &r3)
	r1.Value = r3.Value
	raw, _ := json.Marshal(r1)
	qaSetRawHist(t, s, "default", "K", 2, raw)
	if _, err := s.RollbackItem("default", "K", 2, "qa"); err == nil {
		t.Errorf("rollback accepted ciphertext moved between versions")
	}
}

func TestQAAuditSwapRejected(t *testing.T) {
	s, _, _ := qaStore(t)
	_ = s.AppendAudit(AuditEvent{ID: "0000000000000001aaaa", Time: time.Unix(1, 0), Action: "read", Detail: "one"})
	_ = s.AppendAudit(AuditEvent{ID: "0000000000000002bbbb", Time: time.Unix(2, 0), Action: "write", Detail: "two"})
	_ = s.db.Update(func(tx *bolt.Tx) error {
		b := tx.Bucket(bAudit)
		v := clone(b.Get([]byte("0000000000000001aaaa")))
		return b.Put([]byte("0000000000000002bbbb"), v)
	})
	if ev, err := s.QueryAudit(AuditFilter{}); err == nil {
		t.Fatalf("swapped audit ciphertext accepted: %+v", ev)
	}
}

func TestQACorruptRecordsDoNotPanic(t *testing.T) {
	s, _, _ := qaStore(t)
	qaPut(t, s, "default", qaSec("K", "v"))
	for _, junk := range [][]byte{nil, []byte(""), []byte("{"), []byte("null"), []byte(`{"value":"AAAA","desc":"AAAA"}`), []byte(`{"key":"K","value":"","desc":""}`)} {
		qaSetRawItem(t, s, "default", "K", junk)
		_, _ = s.GetItem("default", "K")
		_, _ = s.QueryItems("default", Query{Search: "x"})
		_, _ = s.ItemVersions("default", "K")
		_, _ = s.RollbackItem("default", "K", 1, "x")
		_, _ = s.Dump()
	}
}

// ---------------------------------------------------------------- clear text

func TestQAClearTextAfterLifecycle(t *testing.T) {
	s, kek, path := qaStore(t)
	markers := map[string]string{}
	mk := func(name string) string {
		m := "QAMARK" + strings.ToUpper(name) + "-9d2f7a41c8"
		markers[name] = m
		return m
	}
	if err := s.CreateWorkspace("scratch"); err != nil {
		t.Fatal(err)
	}
	// updates
	for i := 0; i < 13; i++ {
		qaPut(t, s, "default", Item{Key: "UPD", Value: mk(fmt.Sprintf("upd%d", i)), Type: TypeSecret, Description: mk(fmt.Sprintf("updd%d", i))})
	}
	// rollback to retained version
	if _, err := s.RollbackItem("default", "UPD", 10, "qa"); err != nil {
		t.Fatal(err)
	}
	// delete
	qaPut(t, s, "default", Item{Key: "DEL", Value: mk("del"), Type: TypeSecret, Description: mk("deldesc")})
	if err := s.DeleteItem("default", "DEL"); err != nil {
		t.Fatal(err)
	}
	// force-deleted workspace
	qaPut(t, s, "scratch", Item{Key: "WSV", Value: mk("wsval"), Type: TypeSecret, Description: mk("wsdesc")})
	if err := s.DeleteWorkspace("scratch", true); err != nil {
		t.Fatal(err)
	}
	// notes, unicode, multi-line
	qaPut(t, s, "default", Item{Key: "Notiz ünï", Value: "# h\n" + mk("note") + "\n```go\nx\n```", Type: TypeNote, Description: mk("notedesc")})
	// audit
	if err := s.AppendAudit(AuditEvent{User: "u", Action: "write", Detail: mk("auditdetail"), Key: "UPD"}); err != nil {
		t.Fatal(err)
	}
	// rekey (should not expose anything)
	nk, _ := crypto.NewKey()
	if err := s.Rekey(nk, map[string][]byte{"salt": []byte("saltsalt")}); err != nil {
		t.Fatal(err)
	}
	// restore over itself
	d, err := s.Dump()
	if err != nil {
		t.Fatal(err)
	}
	if err := s.ReplaceAll(d); err != nil {
		t.Fatal(err)
	}
	_ = kek
	_ = s.db.Sync()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for name, m := range markers {
		for form, b := range markerForms(m) {
			if bytes.Contains(raw, b) {
				t.Errorf("clear text (%s) of marker %s found in data file", form, name)
			}
		}
	}
	// Also the key we put is clear; scanner sanity.
	if !bytes.Contains(raw, []byte("UPD")) {
		t.Fatal("scanner sanity failed")
	}
	// Raw KEK / DEK must not be there either.
	if bytes.Contains(raw, nk) {
		t.Error("master key found in data file")
	}
	s.mu.RLock()
	dek := clone(s.dek)
	s.mu.RUnlock()
	if bytes.Contains(raw, dek) {
		t.Error("data key found in clear in data file")
	}
}

func TestQAHistoryAndDeleteLeaveNoRecords(t *testing.T) {
	s, _, _ := qaStore(t)
	for i := 0; i < 5; i++ {
		qaPut(t, s, "default", qaSec("A", "v"+fmt.Sprint(i)))
		qaPut(t, s, "default", qaSec("AB", "w"+fmt.Sprint(i)))
	}
	if err := s.DeleteItem("default", "A"); err != nil {
		t.Fatal(err)
	}
	if n := qaHistCount(t, s, "default", "A"); n != 0 {
		t.Errorf("history of deleted item still has %d rows", n)
	}
	if n := qaHistCount(t, s, "default", "AB"); n != 4 {
		t.Errorf("deleting A must not touch AB history: have %d, want 4", n)
	}
	// re-create starts at version 1 with no old history
	it := qaPut(t, s, "default", qaSec("A", "again"))
	if it.Version != 1 {
		t.Errorf("version after delete+recreate = %d, want 1", it.Version)
	}
	vs, err := s.ItemVersions("default", "A")
	if err != nil || len(vs) != 1 {
		t.Errorf("versions after recreate: %d %v", len(vs), err)
	}
}

// ---------------------------------------------------------------- workspaces

func TestQAWorkspaceRules(t *testing.T) {
	s, _, _ := qaStore(t)
	ws, err := s.ListWorkspaces()
	if err != nil || len(ws) != 1 || ws[0].Name != "default" {
		t.Fatalf("fresh store workspaces = %+v %v", ws, err)
	}
	for _, force := range []bool{false, true} {
		if err := s.DeleteWorkspace("default", force); err == nil || !errors.Is(err, ErrInvalid) {
			t.Errorf("DeleteWorkspace(default, force=%v) = %v, want ErrInvalid", force, err)
		}
	}
	if ok, _ := s.WorkspaceExists("default"); !ok {
		t.Fatal("default vanished")
	}
	good := []string{"a", "a-b", "0", "-", "--", strings.Repeat("a", 64), "9-9"}
	bad := []string{"", "A", "Prod", "a_b", "a b", "a.b", "a/b", "é", strings.Repeat("a", 65), "a\n", "a\x00", " a", "a ", "../x", "ａ", "a\u200b"}
	for _, n := range good {
		if err := s.CreateWorkspace(n); err != nil {
			t.Errorf("CreateWorkspace(%q): %v", n, err)
		}
	}
	for _, n := range bad {
		if err := s.CreateWorkspace(n); !errors.Is(err, ErrInvalid) {
			t.Errorf("CreateWorkspace(%q) = %v, want ErrInvalid", n, err)
		}
	}
	if err := s.CreateWorkspace("a"); !errors.Is(err, ErrExists) {
		t.Errorf("duplicate = %v, want ErrExists", err)
	}
	// non-empty needs force; prefix workspaces untouched
	qaPut(t, s, "a", qaSec("K", "v1"))
	qaPut(t, s, "a", qaSec("K", "v2"))
	qaPut(t, s, "a-b", qaSec("K", "other1"))
	qaPut(t, s, "a-b", qaSec("K", "other2"))
	if err := s.DeleteWorkspace("a", false); !errors.Is(err, ErrNotEmpty) {
		t.Errorf("non-empty delete = %v, want ErrNotEmpty", err)
	}
	if it, err := s.GetItem("a", "K"); err != nil || it.Value != "v2" {
		t.Errorf("item lost after refused delete: %v %v", it, err)
	}
	if err := s.DeleteWorkspace("a", true); err != nil {
		t.Fatal(err)
	}
	if n := qaHistCount(t, s, "a-b", "K"); n != 1 {
		t.Errorf("deleting workspace a damaged a-b history: %d", n)
	}
	if n := qaHistCount(t, s, "a", "K"); n != 0 {
		t.Errorf("history of deleted workspace remains: %d", n)
	}
	if err := s.CreateWorkspace("a"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetItem("a", "K"); !errors.Is(err, ErrNotFound) {
		t.Errorf("recreated workspace resurrected data: %v", err)
	}
	if err := s.DeleteWorkspace("nope", false); !errors.Is(err, ErrNotFound) {
		t.Errorf("delete missing = %v", err)
	}
	// empty workspace deletes without force
	if err := s.DeleteWorkspace("0", false); err != nil {
		t.Errorf("delete empty: %v", err)
	}
	// ItemCount
	list, _ := s.ListWorkspaces()
	for _, w := range list {
		if w.Name == "a-b" && w.ItemCount != 1 {
			t.Errorf("ItemCount a-b = %d", w.ItemCount)
		}
	}
	for i := 1; i < len(list); i++ {
		if list[i-1].Name >= list[i].Name {
			t.Errorf("not sorted: %v", list)
		}
	}
	// deleted workspace: item ops return ErrNotFound
	if _, err := s.PutItem("0", qaSec("K", "v"), "x"); !errors.Is(err, ErrNotFound) {
		t.Errorf("put into missing workspace = %v", err)
	}
	if _, err := s.QueryItems("0", Query{}); !errors.Is(err, ErrNotFound) {
		t.Errorf("query missing workspace = %v", err)
	}
}

// ---------------------------------------------------------------- validation

func TestQALimits(t *testing.T) {
	s, _, _ := qaStore(t)
	// value size
	big := strings.Repeat("x", MaxValueBytes)
	if _, err := s.PutItem("default", qaSec("BIG", big), "qa"); err != nil {
		t.Errorf("value exactly 1 MiB rejected: %v", err)
	} else if it, err := s.GetItem("default", "BIG"); err != nil || it.Value != big {
		t.Errorf("1 MiB value round trip failed: %v", err)
	}
	if _, err := s.PutItem("default", qaSec("BIG", big+"x"), "qa"); !errors.Is(err, ErrInvalid) {
		t.Errorf("1 MiB + 1 byte = %v, want ErrInvalid", err)
	}
	// failed put must not bump version
	if it, _ := s.GetItem("default", "BIG"); it == nil || it.Version != 1 {
		t.Errorf("failed put changed item: %+v", it)
	}
	// multi-byte value over the limit in bytes though under in chars
	if _, err := s.PutItem("default", qaSec("MB", strings.Repeat("é", MaxValueBytes/2+1)), "qa"); !errors.Is(err, ErrInvalid) {
		t.Errorf("multibyte over limit = %v", err)
	}
	// empty value
	if _, err := s.PutItem("default", qaSec("E", ""), "qa"); !errors.Is(err, ErrInvalid) {
		t.Errorf("empty value = %v", err)
	}
	// description
	d500 := strings.Repeat("d", 500)
	if _, err := s.PutItem("default", Item{Key: "D", Value: "v", Type: TypeSecret, Description: d500}, "qa"); err != nil {
		t.Errorf("500-char description rejected: %v", err)
	}
	if _, err := s.PutItem("default", Item{Key: "D", Value: "v", Type: TypeSecret, Description: d500 + "d"}, "qa"); !errors.Is(err, ErrInvalid) {
		t.Errorf("501-char description = %v", err)
	}
	if _, err := s.PutItem("default", Item{Key: "D", Value: "v", Type: TypeSecret, Description: strings.Repeat("日", 500)}, "qa"); err != nil {
		t.Errorf("500 multibyte chars rejected: %v", err)
	}
	if _, err := s.PutItem("default", Item{Key: "D", Value: "v", Type: TypeSecret, Description: strings.Repeat("日", 501)}, "qa"); !errors.Is(err, ErrInvalid) {
		t.Errorf("501 multibyte chars = %v", err)
	}
	// tags
	var t20, t21 []string
	for i := 0; i < 21; i++ {
		tag := fmt.Sprintf("t%d", i)
		if i < 20 {
			t20 = append(t20, tag)
		}
		t21 = append(t21, tag)
	}
	if _, err := s.PutItem("default", Item{Key: "T", Value: "v", Type: TypeSecret, Tags: t20}, "qa"); err != nil {
		t.Errorf("20 tags rejected: %v", err)
	}
	if _, err := s.PutItem("default", Item{Key: "T", Value: "v", Type: TypeSecret, Tags: t21}, "qa"); !errors.Is(err, ErrInvalid) {
		t.Errorf("21 tags = %v", err)
	}
	for _, tg := range []string{"A", "Prod", "a b", "a.b", "a/b", "", "é", "a,b", "tag\n", "-", "_", "0-9_a"} {
		_, err := s.PutItem("default", Item{Key: "TG", Value: "v", Type: TypeSecret, Tags: []string{tg}}, "qa")
		wantOK := tg == "-" || tg == "_" || tg == "0-9_a"
		if wantOK && err != nil {
			t.Errorf("tag %q rejected: %v", tg, err)
		}
		if !wantOK && !errors.Is(err, ErrInvalid) {
			t.Errorf("tag %q = %v, want ErrInvalid", tg, err)
		}
	}
	// secret keys
	goodK := []string{"A", "_", "_1", "a_b9", "DB_PASSWORD", strings.Repeat("A", 256)}
	badK := []string{"", "1A", "A-B", "A B", "A.B", "é", "A\n", "A=B", "$X", "A/B", "A\x00", "ＡＢ", " A", "A "}
	for _, k := range goodK {
		if _, err := s.PutItem("default", qaSec(k, "v"), "qa"); err != nil {
			t.Errorf("secret key %q rejected: %v", k, err)
		}
	}
	for _, k := range badK {
		if _, err := s.PutItem("default", qaSec(k, "v"), "qa"); !errors.Is(err, ErrInvalid) {
			t.Errorf("secret key %q = %v, want ErrInvalid", k, err)
		}
	}
	// type
	for _, ty := range []string{"", "SECRET", "Note", "file"} {
		if _, err := s.PutItem("default", Item{Key: "X", Value: "v", Type: ty}, "qa"); !errors.Is(err, ErrInvalid) {
			t.Errorf("type %q = %v", ty, err)
		}
	}
	// notes with unicode titles
	for _, k := range []string{"Meeting notes", "日本語のメモ", "emoji 🔐 note", "a|b", "quote\"s'", "a\\b", "x" + strings.Repeat("y", 199)} {
		it, err := s.PutItem("default", Item{Key: k, Value: "# body", Type: TypeNote}, "qa")
		if err != nil {
			t.Errorf("note title %q rejected: %v", k, err)
			continue
		}
		got, err := s.GetItem("default", k)
		if err != nil || got.Key != k || got.Value != "# body" || it.Version != 1 {
			t.Errorf("note %q round trip: %+v %v", k, got, err)
		}
	}
	if _, err := s.PutItem("default", Item{Key: strings.Repeat("y", 201), Value: "b", Type: TypeNote}, "qa"); !errors.Is(err, ErrInvalid) {
		t.Errorf("201 char note title = %v", err)
	}
	if _, err := s.PutItem("default", Item{Key: strings.Repeat("日", 200), Value: "b", Type: TypeNote}, "qa"); err != nil {
		t.Errorf("200 CJK char title rejected: %v", err)
	}
	for _, k := range []string{"", "a\x00b", "a\nb", "\xff\xfe", "a\tb"} {
		if _, err := s.PutItem("default", Item{Key: k, Value: "b", Type: TypeNote}, "qa"); !errors.Is(err, ErrInvalid) {
			t.Errorf("note title %q = %v", k, err)
		}
	}
}

func TestQAHostileValuesRoundTrip(t *testing.T) {
	s, _, _ := qaStore(t)
	vals := []string{
		"it's \"quoted\" `back` $HOME $(rm -rf /) ${X} \\ \\n %s %d",
		"line1\nline2\r\nline3\n",
		"\n",
		" ",
		"日本語 🔐 émoji ünï",
		"\x00nul\x00",
		"\xff\xfe invalid utf8",
		"<script>alert(1)</script>",
		"=-+@cmd|' /C calc'!A0",
		"{\"json\":true}",
		strings.Repeat("a\n", 10000),
	}
	// Lead change: secrets may not contain NUL (no environment can hold it); notes may.
	if _, err := s.PutItem("default", Item{Key: "NUL_SECRET", Value: "a\x00b", Type: TypeSecret}, "qa"); !errors.Is(err, ErrInvalid) {
		t.Errorf("NUL in secret value: got %v, want ErrInvalid", err)
	}
	for i, v := range vals {
		key := fmt.Sprintf("V%d", i)
		typ := TypeSecret
		if strings.ContainsRune(v, 0) {
			typ = TypeNote
		}
		qaPut(t, s, "default", Item{Key: key, Value: v, Type: typ, Description: v[:min(len(v), 40)]})
		got, err := s.GetItem("default", key)
		if err != nil || got.Value != v {
			t.Errorf("value %q round trip: got %+v err %v", v, got, err)
		}
	}
	// Dump -> ReplaceAll preserves hostile values byte-for-byte
	d, err := s.Dump()
	if err != nil {
		t.Fatal(err)
	}
	dst, _, _ := qaStore(t)
	// invalid UTF-8 in Dump is only a problem when JSON-encoded; use struct copy
	if err := dst.ReplaceAll(d); err != nil {
		t.Fatal(err)
	}
	for i, v := range vals {
		got, err := dst.GetItem("default", fmt.Sprintf("V%d", i))
		if err != nil || got.Value != v {
			t.Errorf("restore value %d mismatch: %v", i, err)
		}
	}
}

func TestQAFieldsAndMetadata(t *testing.T) {
	s, _, _ := qaStore(t)
	exp := time.Date(2030, 1, 2, 3, 4, 5, 123456789, time.FixedZone("x", 3600*5))
	in := Item{Key: "K", Value: "v", Type: TypeSecret, Sensitive: false, Tags: []string{"b", "a", "b"}, Description: "d", ExpiresAt: &exp,
		Version: 99, CreatedAt: time.Unix(5, 0), UpdatedAt: time.Unix(6, 0), UpdatedBy: "spoof"}
	out, err := s.PutItem("default", in, "alice")
	if err != nil {
		t.Fatal(err)
	}
	if out.Version != 1 || out.UpdatedBy != "alice" || out.CreatedAt.Year() < 2020 {
		t.Errorf("caller-supplied version/time/by honoured: %+v", out)
	}
	got, _ := s.GetItem("default", "K")
	if got.Sensitive {
		t.Errorf("sensitive=false lost")
	}
	if !reflect.DeepEqual(got.Tags, []string{"b", "a"}) {
		t.Errorf("tags = %v", got.Tags)
	}
	if got.ExpiresAt == nil || !got.ExpiresAt.Equal(exp) {
		t.Errorf("expires_at = %v want %v", got.ExpiresAt, exp)
	}
	if !got.Expired(exp.Add(time.Second)) || got.Expired(exp.Add(-time.Second)) {
		t.Errorf("Expired() wrong")
	}
	time.Sleep(5 * time.Millisecond)
	u, _ := s.PutItem("default", Item{Key: "K", Value: "v2", Type: TypeSecret, Sensitive: true}, "bob")
	if u.Version != 2 || !u.CreatedAt.Equal(got.CreatedAt) || !u.UpdatedAt.After(got.UpdatedAt) || u.UpdatedBy != "bob" {
		t.Errorf("update metadata: %+v vs %+v", u, got)
	}
	g2, _ := s.GetItem("default", "K")
	if g2.ExpiresAt != nil || g2.Description != "" || len(g2.Tags) != 0 {
		t.Errorf("update must replace optional fields: %+v", g2)
	}
	// returned slices are copies
	g2.Tags = append(g2.Tags, "zzz")
	g3, _ := s.GetItem("default", "K")
	if len(g3.Tags) != 0 {
		t.Errorf("returned tags alias store data")
	}
	// case-sensitive keys are distinct
	qaPut(t, s, "default", qaSec("key", "lower"))
	qaPut(t, s, "default", qaSec("KEY", "upper"))
	a, _ := s.GetItem("default", "key")
	b, _ := s.GetItem("default", "KEY")
	if a.Value != "lower" || b.Value != "upper" {
		t.Errorf("case sensitivity broken")
	}
	// missing
	if _, err := s.GetItem("default", "NOPE"); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing item = %v", err)
	}
	if err := s.DeleteItem("default", "NOPE"); !errors.Is(err, ErrNotFound) {
		t.Errorf("delete missing = %v", err)
	}
	if _, err := s.GetItem("nows", "K"); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing ws = %v", err)
	}
}

// ---------------------------------------------------------------- versions

func TestQAVersionsPruneRollbackDeep(t *testing.T) {
	s, _, _ := qaStore(t)
	for i := 1; i <= 15; i++ {
		it := qaPut(t, s, "default", qaSec("K", fmt.Sprintf("val-%d", i)))
		if it.Version != i {
			t.Fatalf("version %d, want %d", it.Version, i)
		}
	}
	vs, err := s.ItemVersions("default", "K")
	if err != nil || len(vs) != 10 {
		t.Fatalf("versions = %d %v", len(vs), err)
	}
	for i, v := range vs {
		if v.Version != 15-i || v.Value != fmt.Sprintf("val-%d", 15-i) {
			t.Errorf("vs[%d] = v%d %q", i, v.Version, v.Value)
		}
	}
	if n := qaHistCount(t, s, "default", "K"); n != 9 {
		t.Errorf("history rows = %d, want 9 (old versions must be really removed)", n)
	}
	for _, v := range []int{0, -1, 1, 5, 16, 1000} {
		if _, err := s.RollbackItem("default", "K", v, "qa"); !errors.Is(err, ErrNotFound) {
			t.Errorf("rollback to v%d = %v, want ErrNotFound", v, err)
		}
	}
	cur, _ := s.GetItem("default", "K")
	if cur.Version != 15 {
		t.Errorf("failed rollbacks changed the item: v%d", cur.Version)
	}
	// oldest retained = 6
	r, err := s.RollbackItem("default", "K", 6, "carol")
	if err != nil || r.Version != 16 || r.Value != "val-6" || r.UpdatedBy != "carol" {
		t.Fatalf("rollback to v6: %+v %v", r, err)
	}
	vs, _ = s.ItemVersions("default", "K")
	if len(vs) != 10 || vs[0].Version != 16 || vs[9].Version != 7 {
		t.Errorf("window after rollback wrong: first v%d last v%d len %d", vs[0].Version, vs[len(vs)-1].Version, len(vs))
	}
	// v6 now pruned
	if _, err := s.RollbackItem("default", "K", 6, "x"); !errors.Is(err, ErrNotFound) {
		t.Errorf("v6 should be pruned: %v", err)
	}
	// rollback to current version still makes a new one
	r, err = s.RollbackItem("default", "K", 16, "x")
	if err != nil || r.Version != 17 || r.Value != "val-6" {
		t.Errorf("rollback to current: %+v %v", r, err)
	}
	// rollback keeps all content fields
	exp := time.Now().Add(time.Hour).UTC()
	qaPut(t, s, "default", Item{Key: "F", Value: "one", Type: TypeSecret, Sensitive: false, Tags: []string{"t1", "t2"}, Description: "d1", ExpiresAt: &exp})
	qaPut(t, s, "default", Item{Key: "F", Value: "two", Type: TypeSecret, Sensitive: true})
	rf, err := s.RollbackItem("default", "F", 1, "x")
	if err != nil {
		t.Fatal(err)
	}
	if rf.Sensitive || rf.Description != "d1" || !reflect.DeepEqual(rf.Tags, []string{"t1", "t2"}) || rf.ExpiresAt == nil || rf.Value != "one" {
		t.Errorf("rollback lost fields: %+v", rf)
	}
	// rollback of missing item/workspace
	if _, err := s.RollbackItem("default", "MISSING", 1, "x"); !errors.Is(err, ErrNotFound) {
		t.Errorf("rollback missing item = %v", err)
	}
	if _, err := s.RollbackItem("nows", "K", 1, "x"); !errors.Is(err, ErrNotFound) {
		t.Errorf("rollback missing ws = %v", err)
	}
}

func TestQAConcurrentWriters(t *testing.T) {
	s, _, _ := qaStore(t)
	const writers, per = 12, 8
	var wg sync.WaitGroup
	errc := make(chan error, writers*per*3)
	for w := 0; w < writers; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for i := 0; i < per; i++ {
				if _, err := s.PutItem("default", qaSec("SHARED", fmt.Sprintf("w%d-%d", w, i)), "qa"); err != nil {
					errc <- err
				}
				if _, err := s.PutItem("default", qaSec(fmt.Sprintf("OWN_%d", w), fmt.Sprint(i)), "qa"); err != nil {
					errc <- err
				}
				if _, err := s.GetItem("default", "SHARED"); err != nil {
					errc <- err
				}
				if _, err := s.QueryItems("default", Query{Search: "own"}); err != nil {
					errc <- err
				}
				_ = s.AppendAudit(AuditEvent{Action: "write", Key: "SHARED"})
				if i%3 == 0 {
					_, _ = s.RollbackItem("default", "SHARED", 1, "qa") // mostly ErrNotFound; must not corrupt
				}
			}
		}(w)
	}
	wg.Wait()
	close(errc)
	for err := range errc {
		t.Errorf("concurrent op failed: %v", err)
	}
	vs, err := s.ItemVersions("default", "SHARED")
	if err != nil || len(vs) != 10 {
		t.Fatalf("versions %d %v", len(vs), err)
	}
	for i := 1; i < len(vs); i++ {
		if vs[i-1].Version != vs[i].Version+1 {
			t.Errorf("version gap/duplicate: %d then %d", vs[i-1].Version, vs[i].Version)
		}
	}
	if vs[0].Version < writers*per {
		t.Errorf("lost updates: final version %d < %d", vs[0].Version, writers*per)
	}
	for w := 0; w < writers; w++ {
		it, err := s.GetItem("default", fmt.Sprintf("OWN_%d", w))
		if err != nil || it.Version != per || it.Value != fmt.Sprint(per-1) {
			t.Errorf("OWN_%d: %+v %v", w, it, err)
		}
	}
	a, _ := s.QueryAudit(AuditFilter{Limit: 5000})
	if len(a) != writers*per {
		t.Errorf("audit events = %d, want %d", len(a), writers*per)
	}
}

// ---------------------------------------------------------------- query

func TestQAQuerySemantics(t *testing.T) {
	s, _, _ := qaStore(t)
	qaPut(t, s, "default", Item{Key: "API_KEY", Value: "NEEDLEVALUE-1", Type: TypeSecret, Tags: []string{"backend", "prod"}, Description: "Main Payments gateway"})
	qaPut(t, s, "default", Item{Key: "DB_PASS", Value: "pw", Type: TypeSecret, Tags: []string{"backend", "frontend", "visible"}, Description: "pg"})
	qaPut(t, s, "default", Item{Key: "Runbook", Value: "NEEDLEVALUE-2 steps", Type: TypeNote, Tags: []string{"backend"}, Description: "how to rotate"})
	qaPut(t, s, "default", Item{Key: "LOG_LEVEL", Value: "debug", Type: TypeSecret, Sensitive: false})
	keys := func(q Query) string {
		items, err := s.QueryItems("default", q)
		if err != nil {
			t.Fatalf("query %+v: %v", q, err)
		}
		var ks []string
		for _, i := range items {
			ks = append(ks, i.Key)
		}
		return strings.Join(ks, ",")
	}
	cases := []struct {
		q    Query
		want string
	}{
		{Query{}, "API_KEY,DB_PASS,LOG_LEVEL,Runbook"},
		{Query{Tags: []string{"backend"}}, "API_KEY,DB_PASS,Runbook"},
		{Query{Tags: []string{"backend", "frontend", "visible"}}, "DB_PASS"},
		{Query{Tags: []string{"backend", "prod"}}, "API_KEY"},
		{Query{Tags: []string{"backend", "nonexistent"}}, ""},
		{Query{Tags: []string{"BACKEND"}}, ""},
		{Query{Type: "note"}, "Runbook"},
		{Query{Type: "secret"}, "API_KEY,DB_PASS,LOG_LEVEL"},
		{Query{Type: "note", Tags: []string{"backend"}}, "Runbook"},
		{Query{Type: "note", Tags: []string{"prod"}}, ""},
		{Query{Type: "bogus"}, ""},
		{Query{Search: "NEEDLEVALUE"}, ""},
		{Query{Search: "needlevalue-1"}, ""},
		{Query{Search: "api"}, "API_KEY"},
		{Query{Search: "Api_K"}, "API_KEY"},
		{Query{Search: "payments"}, "API_KEY"},
		{Query{Search: "ROTATE"}, "Runbook"},
		{Query{Search: "visible"}, "DB_PASS"},
		{Query{Search: "end"}, "API_KEY,DB_PASS,Runbook"}, // tag "backend" (and "frontend")
		{Query{Search: "debug"}, ""},
		{Query{Search: "pw"}, ""},
		{Query{Search: "pg"}, "DB_PASS"},
		{Query{Search: "backend", Type: "note"}, "Runbook"},
		{Query{Search: "%"}, ""},
		{Query{Search: ".*"}, ""},
	}
	for _, c := range cases {
		if got := keys(c.q); got != c.want {
			t.Errorf("query %+v = %q, want %q", c.q, got, c.want)
		}
	}
}

// ---------------------------------------------------------------- keys & lock

func TestQALockedOperations(t *testing.T) {
	path := filepath.Join(t.TempDir(), "envpin.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	check := func(name string, err error) {
		t.Helper()
		if !errors.Is(err, ErrLocked) {
			t.Errorf("%s before Unlock = %v, want ErrLocked", name, err)
		}
	}
	_, err = s.GetItem("default", "K")
	check("GetItem", err)
	_, err = s.QueryItems("default", Query{})
	check("QueryItems", err)
	_, err = s.PutItem("default", qaSec("K", "v"), "x")
	check("PutItem", err)
	check("DeleteItem", s.DeleteItem("default", "K"))
	_, err = s.ItemVersions("default", "K")
	check("ItemVersions", err)
	_, err = s.RollbackItem("default", "K", 1, "x")
	check("RollbackItem", err)
	check("AppendAudit", s.AppendAudit(AuditEvent{Action: "x"}))
	_, err = s.QueryAudit(AuditFilter{})
	check("QueryAudit", err)
	_, err = s.PruneAudit(time.Now())
	check("PruneAudit", err)
	_, err = s.Dump()
	check("Dump", err)
	check("ReplaceAll", s.ReplaceAll(&Dump{Format: 1}))
	check("Rekey", s.Rekey(make([]byte, 32), nil))
	// ItemCount-style reads still fine; failing PutItem must not create data
	if ws, err := s.ListWorkspaces(); err != nil || ws[0].ItemCount != 0 {
		t.Errorf("workspaces: %+v %v", ws, err)
	}
	if ok, _ := s.IsInitialized(); ok {
		t.Errorf("IsInitialized true before Unlock")
	}
}

func TestQAUnlockKeyHandling(t *testing.T) {
	path := filepath.Join(t.TempDir(), "envpin.db")
	s, _ := Open(path)
	for _, k := range [][]byte{nil, {}, make([]byte, 16), make([]byte, 31), make([]byte, 33), make([]byte, 64)} {
		if err := s.Unlock(k); !errors.Is(err, ErrInvalid) {
			t.Errorf("Unlock(len %d) = %v, want ErrInvalid", len(k), err)
		}
	}
	if ok, _ := s.IsInitialized(); ok {
		t.Fatal("bad Unlock initialised the store")
	}
	kek, _ := crypto.NewKey()
	if err := s.Unlock(kek); err != nil {
		t.Fatal(err)
	}
	qaPut(t, s, "default", qaSec("K", "v"))
	s.Close()
	s.Close() // double close must not panic
	if _, err := s.GetItem("default", "K"); err == nil {
		t.Errorf("GetItem after Close succeeded")
	}

	s2, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()
	wrong, _ := crypto.NewKey()
	if err := s2.Unlock(wrong); !errors.Is(err, ErrBadMasterKey) {
		t.Fatalf("wrong key = %v, want ErrBadMasterKey", err)
	}
	if _, err := s2.GetItem("default", "K"); !errors.Is(err, ErrLocked) {
		t.Errorf("after failed unlock GetItem = %v, want ErrLocked", err)
	}
	if err := s2.Rekey(wrong, nil); !errors.Is(err, ErrLocked) {
		t.Errorf("Rekey while locked = %v", err)
	}
	// all-zero key is a valid 32-byte key but wrong
	if err := s2.Unlock(make([]byte, 32)); !errors.Is(err, ErrBadMasterKey) {
		t.Errorf("zero key = %v", err)
	}
	// a flipped bit in the right key must not work
	bad := clone(kek)
	bad[0] ^= 1
	if err := s2.Unlock(bad); !errors.Is(err, ErrBadMasterKey) {
		t.Errorf("flipped key = %v", err)
	}
	if err := s2.Unlock(kek); err != nil {
		t.Fatal(err)
	}
	if it, err := s2.GetItem("default", "K"); err != nil || it.Value != "v" {
		t.Errorf("right key: %v %v", it, err)
	}
}

func TestQARekeyOnlyRewrapsDataKey(t *testing.T) {
	s, kek, path := qaStore(t)
	for i := 0; i < 20; i++ {
		qaPut(t, s, "default", qaSec(fmt.Sprintf("K%d", i), "value-"+fmt.Sprint(i)))
	}
	_ = s.AppendAudit(AuditEvent{Action: "x", Detail: "d"})
	snap := func() map[string]string {
		m := map[string]string{}
		_ = s.db.View(func(tx *bolt.Tx) error {
			for _, bn := range [][]byte{bItems, bHistory, bAudit} {
				b := tx.Bucket(bn)
				var walk func(b *bolt.Bucket, prefix string)
				walk = func(b *bolt.Bucket, prefix string) {
					_ = b.ForEach(func(k, v []byte) error {
						if v == nil {
							walk(b.Bucket(k), prefix+string(k)+"/")
							return nil
						}
						m[string(bn)+"/"+prefix+string(k)] = string(v)
						return nil
					})
				}
				walk(b, "")
			}
			return nil
		})
		return m
	}
	before := snap()
	var wrappedBefore []byte
	_ = s.db.View(func(tx *bolt.Tx) error { wrappedBefore = clone(tx.Bucket(bMeta).Get(keyDEK)); return nil })

	newKey, _ := crypto.NewKey()
	if err := s.Rekey(newKey, map[string][]byte{"kdf-salt": []byte("salty")}); err != nil {
		t.Fatal(err)
	}
	after := snap()
	if !reflect.DeepEqual(before, after) {
		t.Errorf("Rekey touched item/history/audit records (%d vs %d rows); it must only rewrap the data key", len(before), len(after))
	}
	var wrappedAfter []byte
	_ = s.db.View(func(tx *bolt.Tx) error { wrappedAfter = clone(tx.Bucket(bMeta).Get(keyDEK)); return nil })
	if bytes.Equal(wrappedBefore, wrappedAfter) {
		t.Error("wrapped DEK unchanged by Rekey")
	}
	if v, err := s.MetaGet("kdf-salt"); err != nil || string(v) != "salty" {
		t.Errorf("meta from Rekey: %q %v", v, err)
	}
	// bad rekey calls leave the old key working
	if err := s.Rekey(make([]byte, 5), nil); !errors.Is(err, ErrInvalid) {
		t.Errorf("short rekey = %v", err)
	}
	if err := s.Rekey(kek, map[string][]byte{"dek": []byte("evil")}); !errors.Is(err, ErrInvalid) {
		t.Errorf("reserved meta in Rekey = %v", err)
	}
	if err := s.MetaPut("dek", []byte("x")); !errors.Is(err, ErrInvalid) {
		t.Errorf("MetaPut(dek) = %v", err)
	}
	if err := s.MetaPut("dekx", []byte("x")); !errors.Is(err, ErrInvalid) {
		t.Errorf("MetaPut(dekx) = %v", err)
	}
	if _, err := s.MetaGet("dek"); !errors.Is(err, ErrNotFound) {
		t.Errorf("MetaGet(dek) = %v (wrapped key must not be readable)", err)
	}
	s.Close()

	s2, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()
	if err := s2.Unlock(kek); !errors.Is(err, ErrBadMasterKey) {
		t.Errorf("old key after Rekey = %v, want ErrBadMasterKey", err)
	}
	if err := s2.Unlock(newKey); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 20; i++ {
		it, err := s2.GetItem("default", fmt.Sprintf("K%d", i))
		if err != nil || it.Value != "value-"+fmt.Sprint(i) {
			t.Fatalf("K%d after rekey: %v %v", i, it, err)
		}
	}
	if ev, err := s2.QueryAudit(AuditFilter{}); err != nil || len(ev) != 1 || ev[0].Detail != "d" {
		t.Errorf("audit after rekey: %v %v", ev, err)
	}
}

func TestQASecondOpenFailsFast(t *testing.T) {
	path := filepath.Join(t.TempDir(), "envpin.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	start := time.Now()
	go func() {
		s2, err := Open(path)
		if err == nil {
			s2.Close()
		}
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("second Open succeeded while first open")
		}
		if d := time.Since(start); d > 5*time.Second {
			t.Errorf("took %v to fail", d)
		}
		msg := err.Error()
		if !strings.Contains(msg, "in use") || strings.Contains(msg, "timeout") {
			t.Errorf("unclear error: %q", msg)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("second Open hung")
	}
	// first store still healthy
	if err := s.CreateWorkspace("still-ok"); err != nil {
		t.Errorf("first store broken after second open attempt: %v", err)
	}
	s.Close()
	s3, err := Open(path)
	if err != nil {
		t.Fatalf("Open after Close: %v", err)
	}
	s3.Close()
}

func TestQAFilePermissions(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX modes only")
	}
	_, _, path := qaStore(t)
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Errorf("db mode = %v, want 0600", fi.Mode().Perm())
	}
	di, _ := os.Stat(filepath.Dir(path))
	if di.Mode().Perm() != 0o700 {
		t.Errorf("data dir mode = %v, want 0700", di.Mode().Perm())
	}
}

// ---------------------------------------------------------------- users/tokens/settings

func TestQAUsersTokensSettings(t *testing.T) {
	s, _, _ := qaStore(t)
	u := &User{Name: "alice", Role: RoleUser, Grants: map[string]string{"default": GrantRead}, PasswordHash: "$argon2id$x"}
	if err := s.CreateUser(u); err != nil || u.ID == "" {
		t.Fatalf("CreateUser: %v", err)
	}
	for _, bad := range []*User{
		{Name: "alice", Role: RoleUser}, {Name: "Bob", Role: RoleUser}, {Name: "", Role: RoleUser},
		{Name: "x", Role: "root"}, {Name: "y", Role: RoleUser, Grants: map[string]string{"default": "write"}},
		{Name: strings.Repeat("a", 65), Role: RoleUser},
	} {
		if err := s.CreateUser(bad); err == nil {
			t.Errorf("CreateUser(%+v) succeeded", bad)
		}
	}
	if err := s.CreateUser(&User{Name: "alice", Role: RoleAdmin}); !errors.Is(err, ErrExists) {
		t.Errorf("dup user = %v", err)
	}
	bob := &User{Name: "bob", Role: RoleAdmin}
	_ = s.CreateUser(bob)
	// rename to existing name refused, index stays consistent
	rn := *bob
	rn.Name = "alice"
	if err := s.UpdateUser(&rn); !errors.Is(err, ErrExists) {
		t.Errorf("rename collision = %v", err)
	}
	rn.Name = "robert"
	if err := s.UpdateUser(&rn); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetUserByName("bob"); !errors.Is(err, ErrNotFound) {
		t.Errorf("old name still resolves: %v", err)
	}
	if g, err := s.GetUserByName("robert"); err != nil || g.ID != bob.ID {
		t.Errorf("new name: %v %v", g, err)
	}
	// tokens
	if err := s.CreateToken(&Token{UserID: "u_nope", Hash: "h0"}); !errors.Is(err, ErrNotFound) {
		t.Errorf("token for missing user = %v", err)
	}
	if err := s.CreateToken(&Token{UserID: u.ID}); !errors.Is(err, ErrInvalid) {
		t.Errorf("token without hash = %v", err)
	}
	exp := time.Now().Add(time.Hour)
	t1 := &Token{UserID: u.ID, Hash: "hash1", Label: "L1", Workspaces: []string{"default"}, ReadOnly: true, RunOnly: true, ExpiresAt: &exp}
	t2 := &Token{UserID: u.ID, Hash: "hash2"}
	t3 := &Token{UserID: bob.ID, Hash: "hash3"}
	for _, tk := range []*Token{t1, t2, t3} {
		if err := s.CreateToken(tk); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.CreateToken(&Token{UserID: u.ID, Hash: "hash1"}); !errors.Is(err, ErrExists) {
		t.Errorf("duplicate hash = %v", err)
	}
	g, err := s.GetTokenByHash("hash1")
	if err != nil || g.ID != t1.ID || !g.ReadOnly || !g.RunOnly || g.ExpiresAt == nil || g.Label != "L1" || len(g.Workspaces) != 1 {
		t.Errorf("GetTokenByHash: %+v %v", g, err)
	}
	if _, err := s.GetTokenByHash("nope"); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown hash = %v", err)
	}
	if _, err := s.GetTokenByHash(""); !errors.Is(err, ErrNotFound) {
		t.Errorf("empty hash = %v", err)
	}
	at := time.Now().Add(-time.Minute)
	if err := s.TouchToken(t1.ID, at); err != nil {
		t.Fatal(err)
	}
	if g, _ := s.GetToken(t1.ID); g.LastUsedAt == nil || !g.LastUsedAt.Equal(at) {
		t.Errorf("touch: %+v", g)
	}
	if err := s.TouchToken("nope", at); !errors.Is(err, ErrNotFound) {
		t.Errorf("touch missing = %v", err)
	}
	if ts, _ := s.ListTokens(u.ID); len(ts) != 2 {
		t.Errorf("alice tokens = %d", len(ts))
	}
	if ts, _ := s.ListTokens(""); len(ts) != 3 {
		t.Errorf("all tokens = %d", len(ts))
	}
	// delete user cascades; other user's token survives
	if err := s.DeleteUser(u.ID); err != nil {
		t.Fatal(err)
	}
	for _, h := range []string{"hash1", "hash2"} {
		if _, err := s.GetTokenByHash(h); !errors.Is(err, ErrNotFound) {
			t.Errorf("token %s survived user deletion: %v", h, err)
		}
	}
	if _, err := s.GetToken(t1.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("token by id survived: %v", err)
	}
	if _, err := s.GetTokenByHash("hash3"); err != nil {
		t.Errorf("unrelated token lost: %v", err)
	}
	if _, err := s.GetUserByName("alice"); !errors.Is(err, ErrNotFound) {
		t.Errorf("alice still there")
	}
	// name reusable and hash reusable after deletion
	if err := s.CreateUser(&User{Name: "alice", Role: RoleUser}); err != nil {
		t.Errorf("recreate alice: %v", err)
	}
	if err := s.DeleteUser("u_nope"); !errors.Is(err, ErrNotFound) {
		t.Errorf("delete missing user = %v", err)
	}
	if err := s.DeleteToken(t3.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteToken(t3.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("double token delete = %v", err)
	}
	if err := s.CreateToken(&Token{UserID: bob.ID, Hash: "hash3"}); err != nil {
		t.Errorf("hash reuse after delete: %v", err)
	}
	// settings
	if _, ok, err := s.GetSetting("nope"); ok || err != nil {
		t.Errorf("missing setting: %v %v", ok, err)
	}
	if err := s.SetSetting("", "x"); !errors.Is(err, ErrInvalid) {
		t.Errorf("empty setting name = %v", err)
	}
	_ = s.SetSetting("retention_days", "90")
	_ = s.SetSetting("empty", "")
	if v, ok, _ := s.GetSetting("retention_days"); !ok || v != "90" {
		t.Errorf("setting = %q %v", v, ok)
	}
	if v, ok, _ := s.GetSetting("empty"); !ok || v != "" {
		t.Errorf("empty-value setting = %q %v", v, ok)
	}
	// token hash stored, plaintext never: the hash string is what we gave; make sure
	// nothing like a plain token is derivable - the store only ever receives hashes.
}

func TestQADeleteWorkspaceRemovesGrantsOnly(t *testing.T) {
	s, _, _ := qaStore(t)
	_ = s.CreateWorkspace("w1")
	_ = s.CreateWorkspace("w2")
	u := &User{Name: "u1", Role: RoleUser, Grants: map[string]string{"w1": GrantRead, "w2": GrantReadWrite}}
	_ = s.CreateUser(u)
	if err := s.DeleteWorkspace("w1", false); err != nil {
		t.Fatal(err)
	}
	g, _ := s.GetUser(u.ID)
	if _, ok := g.Grants["w1"]; ok || g.Grants["w2"] != GrantReadWrite {
		t.Errorf("grants after delete: %v", g.Grants)
	}
}

// ---------------------------------------------------------------- audit

func TestQAAuditQueryPrune(t *testing.T) {
	s, _, _ := qaStore(t)
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for i := 0; i < 30; i++ {
		ev := AuditEvent{Time: base.Add(time.Duration(i) * time.Hour), User: []string{"a", "b"}[i%2], Workspace: "default", Key: fmt.Sprintf("K%d", i%3), Action: []string{"read", "write", "delete"}[i%3], Result: "ok", IP: "10.0.0.1", TokenLabel: "lbl"}
		if err := s.AppendAudit(ev); err != nil {
			t.Fatal(err)
		}
	}
	all, err := s.QueryAudit(AuditFilter{Limit: 100})
	if err != nil || len(all) != 30 {
		t.Fatalf("all = %d %v", len(all), err)
	}
	for i := 1; i < len(all); i++ {
		if all[i-1].Time.Before(all[i].Time) {
			t.Fatalf("not newest-first at %d", i)
		}
	}
	if got, _ := s.QueryAudit(AuditFilter{Limit: 3}); len(got) != 3 || !got[0].Time.Equal(base.Add(29*time.Hour)) {
		t.Errorf("limit: %+v", got)
	}
	got, _ := s.QueryAudit(AuditFilter{Since: base.Add(10 * time.Hour), Until: base.Add(12 * time.Hour)})
	if len(got) != 3 {
		t.Errorf("since/until inclusive: %d, want 3", len(got))
	}
	if got, _ := s.QueryAudit(AuditFilter{Action: "read", User: "a"}); len(got) == 0 {
		t.Errorf("action+user filter empty")
	} else {
		for _, e := range got {
			if e.Action != "read" || e.User != "a" {
				t.Errorf("filter leak: %+v", e)
			}
		}
	}
	if got, _ := s.QueryAudit(AuditFilter{Key: "K1", Token: "lbl", Workspace: "default"}); len(got) != 10 {
		t.Errorf("key filter = %d", len(got))
	}
	if got, _ := s.QueryAudit(AuditFilter{Until: base.Add(-time.Hour)}); len(got) != 0 {
		t.Errorf("until before all = %d", len(got))
	}
	if got, _ := s.QueryAudit(AuditFilter{Since: base.Add(100 * time.Hour)}); len(got) != 0 {
		t.Errorf("since after all = %d", len(got))
	}
	if got, _ := s.QueryAudit(AuditFilter{Until: base.Add(1000 * time.Hour)}); len(got) != 30 {
		t.Errorf("until after all = %d", len(got))
	}
	n, err := s.PruneAudit(base.Add(10 * time.Hour))
	if err != nil || n != 10 {
		t.Errorf("prune = %d %v, want 10", n, err)
	}
	if n, _ := s.PruneAudit(base.Add(10 * time.Hour)); n != 0 {
		t.Errorf("second prune = %d", n)
	}
	if n, _ := s.PruneAudit(time.Time{}); n != 0 {
		t.Errorf("prune(zero time) removed %d", n)
	}
	rest, _ := s.QueryAudit(AuditFilter{Limit: 100})
	if len(rest) != 20 {
		t.Errorf("remaining = %d", len(rest))
	}
	// unspecified time = now
	_ = s.AppendAudit(AuditEvent{Action: "login"})
	last, _ := s.QueryAudit(AuditFilter{Limit: 1})
	if len(last) != 1 || last[0].Action != "login" || time.Since(last[0].Time) > time.Minute || last[0].ID == "" {
		t.Errorf("auto time/id: %+v", last)
	}
	// large and hostile detail
	_ = s.AppendAudit(AuditEvent{Action: "x", Detail: strings.Repeat("é\n\"", 100000)})
}

// ---------------------------------------------------------------- dump / restore

func qaSnapshot(t *testing.T, s *Store) string {
	t.Helper()
	d, err := s.Dump()
	if err != nil {
		t.Fatal(err)
	}
	d.CreatedAt = time.Time{}
	b, err := json.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestQAReplaceAllMalformedLeavesDataUnchanged(t *testing.T) {
	s, _, _ := qaStore(t)
	_ = s.CreateWorkspace("prod")
	qaPut(t, s, "default", qaSec("A", "1"))
	qaPut(t, s, "prod", qaSec("B", "2"))
	qaPut(t, s, "prod", qaSec("B", "3"))
	u := &User{Name: "alice", Role: RoleUser}
	_ = s.CreateUser(u)
	_ = s.CreateToken(&Token{UserID: u.ID, Hash: "hh"})
	_ = s.SetSetting("s", "v")
	_ = s.AppendAudit(AuditEvent{Action: "x", Detail: "d"})
	before := qaSnapshot(t, s)

	good, _ := s.Dump()
	clone := func() *Dump {
		b, _ := json.Marshal(good)
		var d Dump
		_ = json.Unmarshal(b, &d)
		return &d
	}
	good2 := func() *Dump {
		d := clone()
		d.Items = map[string][]Item{"default": {{Key: "NEW", Value: "n", Type: TypeSecret, Version: 1}}}
		return d
	}
	type mut struct {
		name string
		d    *Dump
	}
	muts := []mut{{name: "nil", d: nil}}
	add := func(name string, f func(d *Dump)) {
		d := good2()
		f(d)
		muts = append(muts, mut{name, d})
	}
	add("bad format", func(d *Dump) { d.Format = 99 })
	add("format 0", func(d *Dump) { d.Format = 0 })
	add("bad ws name", func(d *Dump) { d.Workspaces = append(d.Workspaces, Workspace{Name: "Bad Name"}) })
	add("items unknown ws", func(d *Dump) { d.Items["ghost"] = []Item{{Key: "A", Value: "v", Type: TypeSecret, Version: 1}} })
	add("invalid key", func(d *Dump) {
		d.Items["default"] = append(d.Items["default"], Item{Key: "1bad", Value: "v", Type: TypeSecret, Version: 1})
	})
	add("empty value", func(d *Dump) {
		d.Items["default"] = append(d.Items["default"], Item{Key: "E", Value: "", Type: TypeSecret, Version: 1})
	})
	add("no version", func(d *Dump) {
		d.Items["default"] = append(d.Items["default"], Item{Key: "V", Value: "v", Type: TypeSecret})
	})
	add("neg version", func(d *Dump) {
		d.Items["default"] = append(d.Items["default"], Item{Key: "V", Value: "v", Type: TypeSecret, Version: -3})
	})
	add("dup version", func(d *Dump) {
		d.Items["default"] = append(d.Items["default"], Item{Key: "D", Value: "a", Type: TypeSecret, Version: 2}, Item{Key: "D", Value: "b", Type: TypeSecret, Version: 2})
	})
	add("too big value", func(d *Dump) {
		d.Items["default"] = append(d.Items["default"], Item{Key: "H", Value: strings.Repeat("x", MaxValueBytes+1), Type: TypeSecret, Version: 1})
	})
	add("bad tag", func(d *Dump) {
		d.Items["default"] = append(d.Items["default"], Item{Key: "T", Value: "v", Type: TypeSecret, Version: 1, Tags: []string{"BAD"}})
	})
	add("bad user role", func(d *Dump) { d.Users = append(d.Users, User{ID: "u_x", Name: "zed", Role: "god"}) })
	add("user no id", func(d *Dump) { d.Users = append(d.Users, User{Name: "zed", Role: RoleUser}) })
	add("dup user name", func(d *Dump) {
		d.Users = append(d.Users, User{ID: "u_1", Name: "dupe", Role: RoleUser}, User{ID: "u_2", Name: "dupe", Role: RoleUser})
	})
	add("dup user id", func(d *Dump) {
		d.Users = append(d.Users, User{ID: "u_same", Name: "d1", Role: RoleUser}, User{ID: "u_same", Name: "d2", Role: RoleUser})
	})
	add("token unknown user", func(d *Dump) { d.Tokens = append(d.Tokens, Token{ID: "tok_x", UserID: "u_ghost", Hash: "zz"}) })
	add("token no hash", func(d *Dump) { d.Tokens = append(d.Tokens, Token{ID: "tok_x", UserID: d.Users[0].ID}) })
	add("dup token hash", func(d *Dump) {
		d.Tokens = append(d.Tokens, Token{ID: "tok_a", UserID: d.Users[0].ID, Hash: "same"}, Token{ID: "tok_b", UserID: d.Users[0].ID, Hash: "same"})
	})
	add("dup token id", func(d *Dump) {
		d.Tokens = append(d.Tokens, Token{ID: "tok_a", UserID: d.Users[0].ID, Hash: "h1"}, Token{ID: "tok_a", UserID: d.Users[0].ID, Hash: "h2"})
	})
	for _, m := range muts {
		if err := s.ReplaceAll(m.d); err == nil {
			t.Errorf("%s: ReplaceAll accepted malformed dump", m.name)
		}
		if after := qaSnapshot(t, s); after != before {
			t.Errorf("%s: data changed after rejected ReplaceAll", m.name)
		}
	}
	// store still fully usable
	if it, err := s.GetItem("prod", "B"); err != nil || it.Value != "3" || it.Version != 2 {
		t.Errorf("after failed restores: %v %v", it, err)
	}
	if _, err := s.GetTokenByHash("hh"); err != nil {
		t.Errorf("token lost: %v", err)
	}
}

func TestQADumpRestoreAcrossMasterKeys(t *testing.T) {
	src, _, _ := qaStore(t)
	_ = src.CreateWorkspace("prod")
	exp := time.Now().Add(48 * time.Hour).UTC().Truncate(time.Second)
	for i := 1; i <= 12; i++ {
		qaPut(t, src, "prod", Item{Key: "HIST", Value: fmt.Sprintf("secret-v%d", i), Type: TypeSecret, Description: fmt.Sprintf("desc %d", i), Tags: []string{"a"}, ExpiresAt: &exp})
	}
	qaPut(t, src, "default", Item{Key: "Note 日本", Value: "# body\n```x```", Type: TypeNote, Sensitive: false})
	u := &User{Name: "alice", Role: RoleUser, Grants: map[string]string{"prod": GrantRead}, PasswordHash: "ph"}
	_ = src.CreateUser(u)
	_ = src.CreateToken(&Token{UserID: u.ID, Hash: "tokhash", Label: "lab", RunOnly: true})
	_ = src.SetSetting("retention_days", "30")
	_ = src.AppendAudit(AuditEvent{Action: "write", Detail: "ZQQAUDIT"})
	d, err := src.Dump()
	if err != nil {
		t.Fatal(err)
	}
	// round trip through JSON like the backup layer will
	b, err := json.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	var d2 Dump
	if err := json.Unmarshal(b, &d2); err != nil {
		t.Fatal(err)
	}

	dst, dkek, dpath := qaStore(t)
	qaPut(t, dst, "default", qaSec("OLD_ONLY", "old"))
	_ = dst.CreateWorkspace("gone")
	_ = dst.SetSetting("stale", "1")
	if err := dst.ReplaceAll(&d2); err != nil {
		t.Fatal(err)
	}
	if _, err := dst.GetItem("default", "OLD_ONLY"); !errors.Is(err, ErrNotFound) {
		t.Errorf("old data survived restore: %v", err)
	}
	if ok, _ := dst.WorkspaceExists("gone"); ok {
		t.Errorf("old workspace survived")
	}
	if _, ok, _ := dst.GetSetting("stale"); ok {
		t.Errorf("old setting survived")
	}
	vs, err := dst.ItemVersions("prod", "HIST")
	if err != nil || len(vs) != 10 || vs[0].Version != 12 || vs[0].Value != "secret-v12" || vs[9].Version != 3 || vs[9].Description != "desc 3" {
		t.Errorf("history after restore: %d %v", len(vs), err)
	}
	if cur, _ := dst.GetItem("prod", "HIST"); cur == nil || cur.ExpiresAt == nil || !cur.ExpiresAt.Equal(exp) {
		t.Errorf("fields after restore: %+v", cur)
	}
	if r, err := dst.RollbackItem("prod", "HIST", 3, "x"); err != nil || r.Version != 13 || r.Value != "secret-v3" {
		t.Errorf("rollback after restore: %+v %v", r, err)
	}
	if n, _ := dst.GetItem("default", "Note 日本"); n == nil || n.Sensitive || n.Type != TypeNote {
		t.Errorf("note: %+v", n)
	}
	if g, err := dst.GetTokenByHash("tokhash"); err != nil || g.UserID != u.ID || !g.RunOnly {
		t.Errorf("token after restore: %+v %v", g, err)
	}
	if g, err := dst.GetUserByName("alice"); err != nil || g.ID != u.ID || g.PasswordHash != "ph" || g.Grants["prod"] != GrantRead {
		t.Errorf("user after restore: %+v %v", g, err)
	}
	if v, ok, _ := dst.GetSetting("retention_days"); !ok || v != "30" {
		t.Errorf("setting: %q", v)
	}
	ev, _ := dst.QueryAudit(AuditFilter{})
	if len(ev) != 1 || ev[0].Detail != "ZQQAUDIT" {
		t.Errorf("audit after restore: %+v", ev)
	}
	// destination keeps ITS master key; source's must not unlock destination
	dst.Close()
	again, err := Open(dpath)
	if err != nil {
		t.Fatal(err)
	}
	defer again.Close()
	if err := again.Unlock(dkek); err != nil {
		t.Fatalf("destination key no longer works after restore: %v", err)
	}
	if it, err := again.GetItem("prod", "HIST"); err != nil || it.Value != "secret-v3" {
		t.Errorf("reopened: %v %v", it, err)
	}
	// default workspace always present even when dump omits it
	empty := &Dump{Format: 1}
	if err := again.ReplaceAll(empty); err != nil {
		t.Fatal(err)
	}
	if ok, _ := again.WorkspaceExists("default"); !ok {
		t.Errorf("default missing after empty restore")
	}
	// raw file of destination has no clear text
	_ = again.db.Sync()
	// (data was replaced by empty; re-restore and scan)
	if err := again.ReplaceAll(&d2); err != nil {
		t.Fatal(err)
	}
	_ = again.db.Sync()
	raw, _ := os.ReadFile(dpath)
	for _, m := range []string{"secret-v12", "secret-v3", "ZQQAUDIT", "desc 3", "# body"} {
		if bytes.Contains(raw, []byte(m)) {
			t.Errorf("clear text %q in restored data file", m)
		}
	}
}

func TestQAEmptyAndNilFieldsInDump(t *testing.T) {
	s, _, _ := qaStore(t)
	d := &Dump{Format: 1, Items: nil, Settings: nil}
	if err := s.ReplaceAll(d); err != nil {
		t.Errorf("minimal dump rejected: %v", err)
	}
	if _, err := s.Dump(); err != nil {
		t.Error(err)
	}
}

func TestQADumpDoesNotLeakIntoOtherStore(t *testing.T) {
	// Dump is decrypted: ensure it is a snapshot (mutating it does not alter the store).
	s, _, _ := qaStore(t)
	qaPut(t, s, "default", qaSec("K", "v", "t1"))
	d, _ := s.Dump()
	d.Items["default"][0].Value = "mutated"
	d.Items["default"][0].Tags[0] = "mutated"
	it, _ := s.GetItem("default", "K")
	if it.Value != "v" || it.Tags[0] != "t1" {
		t.Errorf("store changed through Dump: %+v", it)
	}
}

// ------------------------------------------------------------ round 2 probes

func TestQAR2MetadataAuthEdgeCases(t *testing.T) {
	s, _, _ := qaStore(t)
	zero := time.Time{}
	far := time.Date(9999, 12, 31, 23, 59, 59, 999999999, time.UTC)
	past := time.Date(1960, 1, 1, 0, 0, 0, 0, time.FixedZone("neg", -11*3600))
	cases := []struct {
		name string
		it   Item
		by   string
	}{
		{"zero expiry", Item{Key: "Z", Value: "v", Type: TypeSecret, ExpiresAt: &zero}, "u"},
		{"far expiry", Item{Key: "F", Value: "v", Type: TypeSecret, ExpiresAt: &far}, "u"},
		{"past nonutc expiry", Item{Key: "P", Value: "v", Type: TypeSecret, ExpiresAt: &past}, "u"},
		{"empty by", Item{Key: "E", Value: "v", Type: TypeSecret}, ""},
		{"unicode by", Item{Key: "U", Value: "v", Type: TypeSecret}, "\u65e5\u672c\u8a9e \u00fcn\u00ef \U0001F510"},
		{"html by", Item{Key: "H", Value: "v", Type: TypeSecret}, "<a href=\"x\">&amp;</a>\u2028"},
		{"invalid utf8 by", Item{Key: "I", Value: "v", Type: TypeSecret}, "bad\xff\xfeby"},
		{"nul by", Item{Key: "N", Value: "v", Type: TypeSecret}, "a\x00b\n\"\\"},
		{"tag order", Item{Key: "T", Value: "v", Type: TypeSecret, Tags: []string{"z", "a", "m", "a"}}, "u"},
		{"note pipe key", Item{Key: "a|1|{\"t\":1}", Value: "v", Type: TypeNote}, "u"},
		{"insensitive", Item{Key: "S", Value: "v", Type: TypeSecret, Sensitive: false}, "u"},
	}
	for _, c := range cases {
		for i := 0; i < 3; i++ {
			if _, err := s.PutItem("default", c.it, c.by); err != nil {
				t.Errorf("%s: put %d: %v", c.name, i, err)
			}
		}
		if _, err := s.GetItem("default", c.it.Key); err != nil {
			t.Errorf("%s: get: %v", c.name, err)
		}
		if _, err := s.ItemVersions("default", c.it.Key); err != nil {
			t.Errorf("%s: versions: %v", c.name, err)
		}
		if _, err := s.RollbackItem("default", c.it.Key, 1, c.by); err != nil {
			t.Errorf("%s: rollback: %v", c.name, err)
		}
	}
	if _, err := s.QueryItems("default", Query{}); err != nil {
		t.Errorf("query: %v", err)
	}
	// through JSON like the backup layer, into a store with another key
	d, err := s.Dump()
	if err != nil {
		t.Fatalf("dump: %v", err)
	}
	for ws := range d.Items { // invalid UTF-8 would be mangled by JSON; sanitise as backup would
		_ = ws
	}
	raw, err := json.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	var d2 Dump
	if err := json.Unmarshal(raw, &d2); err != nil {
		t.Fatal(err)
	}
	dst, _, _ := qaStore(t)
	if err := dst.ReplaceAll(&d2); err != nil {
		t.Fatalf("restore through JSON: %v", err)
	}
	if _, err := dst.QueryItems("default", Query{}); err != nil {
		t.Errorf("query after restore: %v", err)
	}
	for _, c := range cases {
		if _, err := dst.ItemVersions("default", c.it.Key); err != nil {
			t.Errorf("%s: versions after restore: %v", c.name, err)
		}
	}
	// future years > 9999 must not panic
	y := time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC)
	_, err = s.PutItem("default", Item{Key: "Y", Value: "v", Type: TypeSecret, ExpiresAt: &y}, "u")
	t.Logf("year-10000 expiry: err=%v", err)
}

func TestQAR2SemanticallyEqualRewriteStillOpens(t *testing.T) {
	// re-serialising the record with different JSON layout/key order is not tampering
	s, _, _ := qaStore(t)
	exp := time.Now().Add(time.Hour).In(time.FixedZone("x", 7200))
	qaPut(t, s, "default", Item{Key: "K", Value: "v", Type: TypeSecret, Tags: []string{"b", "a"}, ExpiresAt: &exp, Description: "d"})
	var m map[string]any
	_ = json.Unmarshal(qaRawItem(t, s, "default", "K"), &m)
	raw, _ := json.MarshalIndent(m, "", "   ")
	qaSetRawItem(t, s, "default", "K", raw)
	if it, err := s.GetItem("default", "K"); err != nil || it.Value != "v" {
		t.Errorf("benign re-serialisation rejected: %v", err)
	}
}

func TestQAR2CorruptRecordRecovery(t *testing.T) {
	s, _, _ := qaStore(t)
	qaPut(t, s, "default", qaSec("GOOD", "g"))
	qaPut(t, s, "default", qaSec("BAD", "b"))
	qaPut(t, s, "default", qaSec("BAD", "b2"))
	var r itemRec
	_ = json.Unmarshal(qaRawItem(t, s, "default", "BAD"), &r)
	r.Sensitive = !r.Sensitive
	raw, _ := json.Marshal(r)
	qaSetRawItem(t, s, "default", "BAD", raw)
	if _, err := s.GetItem("default", "BAD"); !errors.Is(err, crypto.ErrDecrypt) {
		t.Fatalf("tamper not detected: %v", err)
	}
	if it, err := s.GetItem("default", "GOOD"); err != nil || it.Value != "g" {
		t.Errorf("unrelated item affected: %v", err)
	}
	// admin must be able to recover by deleting the corrupt item
	if err := s.DeleteItem("default", "BAD"); err != nil {
		t.Fatalf("cannot delete corrupt item: %v", err)
	}
	if it, err := s.PutItem("default", qaSec("BAD", "fresh"), "x"); err != nil || it.Version != 1 {
		t.Errorf("re-create after delete: %+v %v", it, err)
	}
	if _, err := s.QueryItems("default", Query{}); err != nil {
		t.Errorf("query after recovery: %v", err)
	}
	// Document: one corrupt record in a workspace fails the whole listing.
	qaSetRawItem(t, s, "default", "BAD", raw)
	_, err := s.QueryItems("default", Query{})
	t.Logf("QueryItems with one corrupt record: err=%v (whole listing fails)", err)
	_, err = s.QueryItems("default", Query{Search: "GOOD"})
	t.Logf("QueryItems(search GOOD) with one corrupt record elsewhere: err=%v", err)
	_, err = s.Dump()
	t.Logf("Dump with one corrupt record: err=%v", err)
}

func TestQAR2HistoryPruningAndStaleRows(t *testing.T) {
	s, _, _ := qaStore(t)
	for i := 1; i <= 40; i++ {
		qaPut(t, s, "default", qaSec("K", fmt.Sprint(i)))
		if i%7 == 0 {
			if _, err := s.RollbackItem("default", "K", i-2, "x"); err != nil {
				t.Fatalf("rollback at %d: %v", i, err)
			}
		}
	}
	vs, err := s.ItemVersions("default", "K")
	if err != nil || len(vs) != 10 {
		t.Fatalf("versions: %d %v", len(vs), err)
	}
	if n := qaHistCount(t, s, "default", "K"); n != 9 {
		t.Errorf("history rows %d, want 9", n)
	}
	d, err := s.Dump()
	if err != nil {
		t.Fatal(err)
	}
	dst, _, _ := qaStore(t)
	if err := dst.ReplaceAll(d); err != nil {
		t.Fatal(err)
	}
	v2, err := dst.ItemVersions("default", "K")
	if err != nil || len(v2) != 10 || v2[0].Version != vs[0].Version {
		t.Errorf("after restore: %d %v", len(v2), err)
	}
	// restoring a dump whose history is non-contiguous / starts high still opens
	d.Items["default"] = []Item{{Key: "G", Value: "a", Type: TypeSecret, Version: 5}, {Key: "G", Value: "b", Type: TypeSecret, Version: 50}}
	if err := dst.ReplaceAll(d); err != nil {
		t.Fatal(err)
	}
	if v, err := dst.ItemVersions("default", "G"); err != nil || len(v) != 2 {
		t.Errorf("sparse versions: %v %v", v, err)
	}
	if r, err := dst.RollbackItem("default", "G", 5, "x"); err != nil || r.Version != 51 {
		t.Errorf("rollback sparse: %+v %v", r, err)
	}
}

func TestQAR2QueryPerformance5000(t *testing.T) {
	s, _, _ := qaStore(t)
	const n = 5000
	err := s.db.Update(func(tx *bolt.Tx) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	t0 := time.Now()
	// bulk load through ReplaceAll (single tx) to keep setup fast
	items := make([]Item, 0, n)
	for i := 0; i < n; i++ {
		items = append(items, Item{Key: fmt.Sprintf("KEY_%05d", i), Value: strings.Repeat("v", 64) + fmt.Sprint(i), Type: TypeSecret, Sensitive: true,
			Tags: []string{"env-" + fmt.Sprint(i%10), "svc-" + fmt.Sprint(i%50), "common"}, Description: fmt.Sprintf("Description for item number %d used by service %d", i, i%50),
			Version: 1, CreatedAt: time.Now(), UpdatedAt: time.Now(), UpdatedBy: "bulk"})
	}
	if err := s.ReplaceAll(&Dump{Format: 1, Items: map[string][]Item{"default": items}}); err != nil {
		t.Fatal(err)
	}
	t.Logf("ReplaceAll(%d items): %v", n, time.Since(t0))
	timeit := func(name string, q Query, wantMin int) {
		t0 := time.Now()
		out, err := s.QueryItems("default", q)
		d := time.Since(t0)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		t.Logf("QueryItems %-28s -> %5d items in %v", name, len(out), d)
		if len(out) < wantMin {
			t.Errorf("%s: %d items < %d", name, len(out), wantMin)
		}
		if d > 5*time.Second {
			t.Errorf("%s too slow: %v", name, d)
		}
	}
	timeit("all", Query{}, n)
	timeit("tag common", Query{Tags: []string{"common"}}, n)
	timeit("tag env-3", Query{Tags: []string{"env-3"}}, n/10)
	timeit("search desc (miss on key)", Query{Search: "number 4999 used"}, 1)
	timeit("search desc no match", Query{Search: "zzzznomatch"}, 0)
	timeit("search key", Query{Search: "KEY_0123"}, 1)
	t0 = time.Now()
	for i := 0; i < 1000; i++ {
		if _, err := s.GetItem("default", fmt.Sprintf("KEY_%05d", i)); err != nil {
			t.Fatal(err)
		}
	}
	t.Logf("1000 x GetItem: %v", time.Since(t0))
	t0 = time.Now()
	for i := 0; i < 200; i++ {
		if _, err := s.PutItem("default", qaSec(fmt.Sprintf("KEY_%05d", i), "new"), "x"); err != nil {
			t.Fatal(err)
		}
	}
	t.Logf("200 x PutItem(update) in 5000-item ws: %v", time.Since(t0))
	t0 = time.Now()
	d, err := s.Dump()
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("Dump: %v (%d ws items)", time.Since(t0), len(d.Items["default"]))
}

func TestQAR3ExpiryYearBounds(t *testing.T) {
	s, _, _ := qaStore(t)
	mk := func(tm time.Time) *time.Time { return &tm }
	ok := map[string]*time.Time{
		"year 1 utc":        mk(time.Date(1, 1, 1, 0, 0, 0, 0, time.UTC)),
		"year 9999 end utc": mk(time.Date(9999, 12, 31, 23, 59, 59, 999999999, time.UTC)),
		"y9999 west offset": mk(time.Date(9999, 12, 31, 23, 0, 0, 0, time.FixedZone("e", -5*3600))), // UTC year 10000
		"y1 east of utc":    mk(time.Date(1, 1, 1, 0, 0, 0, 0, time.FixedZone("w", 5*3600))),        // UTC year 0
		"normal":            mk(time.Now().Add(time.Hour)),
	}
	for name, tm := range ok {
		it := Item{Key: "X", Value: "v", Type: TypeSecret, ExpiresAt: tm}
		if _, err := s.PutItem("default", it, "qa"); err != nil {
			t.Errorf("%s: rejected: %v", name, err)
			continue
		}
		g, err := s.GetItem("default", "X")
		if err != nil || g.ExpiresAt == nil || !g.ExpiresAt.Equal(*tm) {
			t.Errorf("%s: round trip: %v %v", name, g, err)
		}
		if _, err := s.ItemVersions("default", "X"); err != nil {
			t.Errorf("%s: versions: %v", name, err)
		}
	}
	bad := map[string]*time.Time{
		"year 10000": mk(time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC)),
		"year 12345": mk(time.Date(12345, 6, 1, 0, 0, 0, 0, time.UTC)),
		"year 0":     mk(time.Date(0, 12, 31, 0, 0, 0, 0, time.UTC)),
		"year -1":    mk(time.Date(-1, 1, 1, 0, 0, 0, 0, time.UTC)),
		"year -5000": mk(time.Date(-5000, 1, 1, 0, 0, 0, 0, time.UTC)),
	}
	for name, tm := range bad {
		it := Item{Key: "BAD", Value: "v", Type: TypeSecret, ExpiresAt: tm}
		_, err := s.PutItem("default", it, "qa")
		if !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: err = %v, want ErrInvalid", name, err)
		}
		if err := ValidateItem(it); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: ValidateItem = %v", name, err)
		}
		if _, err := s.GetItem("default", "BAD"); !errors.Is(err, ErrNotFound) {
			t.Errorf("%s: item was created despite rejection: %v", name, err)
		}
	}
	cur, _ := s.GetItem("default", "X")
	if _, err := s.PutItem("default", Item{Key: "X", Value: "v2", Type: TypeSecret, ExpiresAt: bad["year 10000"]}, "qa"); !errors.Is(err, ErrInvalid) {
		t.Errorf("update with bad expiry = %v", err)
	}
	if after, _ := s.GetItem("default", "X"); after.Version != cur.Version {
		t.Errorf("version changed by rejected update")
	}
	before := qaSnapshot(t, s)
	d, _ := s.Dump()
	d.Items["default"] = append(d.Items["default"], Item{Key: "Z", Value: "v", Type: TypeSecret, Version: 1, ExpiresAt: bad["year 10000"]})
	if err := s.ReplaceAll(d); !errors.Is(err, ErrInvalid) {
		t.Errorf("ReplaceAll with year-10000 expiry = %v", err)
	}
	if qaSnapshot(t, s) != before {
		t.Errorf("data changed after rejected restore")
	}
	if _, err := s.PutItem("default", Item{Key: "NOEXP", Value: "v", Type: TypeSecret}, "qa"); err != nil {
		t.Errorf("nil expiry: %v", err)
	}
}
