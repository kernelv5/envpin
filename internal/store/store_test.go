package store

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf16"

	bolt "go.etcd.io/bbolt"

	"github.com/kernelv5/envpin/internal/crypto"
)

func newKEK(t *testing.T) []byte {
	t.Helper()
	k, err := crypto.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func openAt(t *testing.T, path string) *Store {
	t.Helper()
	s, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

// newStore returns an unlocked store and its KEK.
func newStore(t *testing.T) (*Store, []byte) {
	t.Helper()
	s := openAt(t, filepath.Join(t.TempDir(), "data", "envpin.db"))
	kek := newKEK(t)
	if err := s.Unlock(kek); err != nil {
		t.Fatalf("Unlock: %v", err)
	}
	return s, kek
}

func secret(key, value string, tags ...string) Item {
	return Item{Key: key, Value: value, Type: TypeSecret, Sensitive: true, Tags: tags}
}

func mustPut(t *testing.T, s *Store, ws string, it Item) *Item {
	t.Helper()
	out, err := s.PutItem(ws, it, "tester")
	if err != nil {
		t.Fatalf("PutItem(%s): %v", it.Key, err)
	}
	return out
}

func TestDefaultWorkspace(t *testing.T) {
	s, _ := newStore(t)
	ok, err := s.WorkspaceExists(DefaultWorkspace)
	if err != nil || !ok {
		t.Fatalf("default workspace missing: %v %v", ok, err)
	}
	if err := s.DeleteWorkspace(DefaultWorkspace, true); !errors.Is(err, ErrInvalid) {
		t.Fatalf("delete default = %v, want ErrInvalid", err)
	}
	if err := s.CreateWorkspace("proj-a"); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateWorkspace("proj-a"); !errors.Is(err, ErrExists) {
		t.Fatalf("duplicate create = %v, want ErrExists", err)
	}
	mustPut(t, s, "proj-a", secret("A_KEY", "v"))
	if err := s.DeleteWorkspace("proj-a", false); !errors.Is(err, ErrNotEmpty) {
		t.Fatalf("non-empty delete = %v, want ErrNotEmpty", err)
	}
	wss, err := s.ListWorkspaces()
	if err != nil {
		t.Fatal(err)
	}
	if len(wss) != 2 || wss[0].Name != "default" || wss[1].Name != "proj-a" || wss[1].ItemCount != 1 || wss[0].ItemCount != 0 {
		t.Fatalf("ListWorkspaces = %+v", wss)
	}
	if err := s.DeleteWorkspace("proj-a", true); err != nil {
		t.Fatal(err)
	}
	if ok, _ := s.WorkspaceExists("proj-a"); ok {
		t.Fatal("workspace still exists after force delete")
	}
	if _, err := s.GetItem("proj-a", "A_KEY"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("GetItem in deleted ws = %v", err)
	}
	if err := s.DeleteWorkspace("nope", false); !errors.Is(err, ErrNotFound) {
		t.Fatalf("delete missing = %v", err)
	}
	// Recreating must start empty (history cleared too).
	if err := s.CreateWorkspace("proj-a"); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.QueryItems("proj-a", Query{}); len(got) != 0 {
		t.Fatalf("recreated workspace not empty: %v", got)
	}
}

func TestDeleteWorkspaceRemovesGrants(t *testing.T) {
	s, _ := newStore(t)
	if err := s.CreateWorkspace("shared"); err != nil {
		t.Fatal(err)
	}
	u := &User{Name: "bob", Role: RoleUser, Grants: map[string]string{"shared": GrantRead, "default": GrantReadWrite}}
	if err := s.CreateUser(u); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteWorkspace("shared", false); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetUser(u.ID)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"default": GrantReadWrite}
	if !reflect.DeepEqual(got.Grants, want) {
		t.Fatalf("grants = %v, want %v", got.Grants, want)
	}
}

func TestValidWorkspaceName(t *testing.T) {
	tests := []struct {
		name string
		ok   bool
	}{
		{"default", true}, {"a", true}, {"my-ws-1", true}, {strings.Repeat("a", 64), true},
		{strings.Repeat("a", 65), false}, {"", false}, {"Upper", false}, {"has space", false},
		{"under_score", false}, {"dot.name", false}, {"slash/x", false},
	}
	for _, tc := range tests {
		err := ValidWorkspaceName(tc.name)
		if (err == nil) != tc.ok {
			t.Errorf("ValidWorkspaceName(%q) = %v, ok want %v", tc.name, err, tc.ok)
		}
		if err != nil && !errors.Is(err, ErrInvalid) {
			t.Errorf("error not ErrInvalid: %v", err)
		}
	}
	s, _ := newStore(t)
	if err := s.CreateWorkspace("Bad Name"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("CreateWorkspace(bad) = %v", err)
	}
}

func TestValidateItem(t *testing.T) {
	manyTags := make([]string, 21)
	for i := range manyTags {
		manyTags[i] = fmt.Sprintf("t%d", i)
	}
	dupTags := make([]string, 30)
	for i := range dupTags {
		dupTags[i] = fmt.Sprintf("t%d", i%5)
	}
	tests := []struct {
		name string
		it   Item
		ok   bool
	}{
		{"secret ok", Item{Key: "API_KEY", Value: "x", Type: "secret"}, true},
		{"secret underscore start", Item{Key: "_x1", Value: "x", Type: "secret"}, true},
		{"secret digit start", Item{Key: "1ABC", Value: "x", Type: "secret"}, false},
		{"secret dash", Item{Key: "A-B", Value: "x", Type: "secret"}, false},
		{"secret space", Item{Key: "A B", Value: "x", Type: "secret"}, false},
		{"secret empty key", Item{Key: "", Value: "x", Type: "secret"}, false},
		{"secret 256", Item{Key: strings.Repeat("A", 256), Value: "x", Type: "secret"}, true},
		{"secret 257", Item{Key: strings.Repeat("A", 257), Value: "x", Type: "secret"}, false},
		{"note ok", Item{Key: "Meeting notes: 2026 (draft)", Value: "# hi", Type: "note"}, true},
		{"note unicode", Item{Key: "ünïcode ノート", Value: "x", Type: "note"}, true},
		{"note slash", Item{Key: "a/b", Value: "x", Type: "note"}, false},
		{"note control", Item{Key: "a\tb", Value: "x", Type: "note"}, false},
		{"note newline", Item{Key: "a\nb", Value: "x", Type: "note"}, false},
		{"note empty", Item{Key: "", Value: "x", Type: "note"}, false},
		{"note 200", Item{Key: strings.Repeat("n", 200), Value: "x", Type: "note"}, true},
		{"note 201", Item{Key: strings.Repeat("n", 201), Value: "x", Type: "note"}, false},
		{"bad type", Item{Key: "K", Value: "x", Type: "other"}, false},
		{"empty type", Item{Key: "K", Value: "x"}, false},
		{"empty value", Item{Key: "K", Value: "", Type: "secret"}, false},
		{"value 1MB", Item{Key: "K", Value: strings.Repeat("v", MaxValueBytes), Type: "secret"}, true},
		{"value 1MB+1", Item{Key: "K", Value: strings.Repeat("v", MaxValueBytes+1), Type: "secret"}, false},
		{"tags ok", Item{Key: "K", Value: "x", Type: "secret", Tags: []string{"a", "b-c", "d_e", "1"}}, true},
		{"tag upper", Item{Key: "K", Value: "x", Type: "secret", Tags: []string{"Prod"}}, false},
		{"tag space", Item{Key: "K", Value: "x", Type: "secret", Tags: []string{"a b"}}, false},
		{"tag empty", Item{Key: "K", Value: "x", Type: "secret", Tags: []string{""}}, false},
		{"tag 64", Item{Key: "K", Value: "x", Type: "secret", Tags: []string{strings.Repeat("a", 64)}}, true},
		{"tag 65", Item{Key: "K", Value: "x", Type: "secret", Tags: []string{strings.Repeat("a", 65)}}, false},
		{"20 tags", Item{Key: "K", Value: "x", Type: "secret", Tags: manyTags[:20]}, true},
		{"21 tags", Item{Key: "K", Value: "x", Type: "secret", Tags: manyTags}, false},
		{"duplicate tags collapse", Item{Key: "K", Value: "x", Type: "secret", Tags: dupTags}, true},
		{"desc 500", Item{Key: "K", Value: "x", Type: "secret", Description: strings.Repeat("d", 500)}, true},
		{"desc 501", Item{Key: "K", Value: "x", Type: "secret", Description: strings.Repeat("d", 501)}, false},
		{"desc 500 runes", Item{Key: "K", Value: "x", Type: "secret", Description: strings.Repeat("é", 500)}, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateItem(tc.it)
			if (err == nil) != tc.ok {
				t.Fatalf("ValidateItem = %v, ok want %v", err, tc.ok)
			}
			if err != nil && !errors.Is(err, ErrInvalid) {
				t.Fatalf("error not ErrInvalid: %v", err)
			}
		})
	}
	// Errors must not leak the value.
	err := ValidateItem(Item{Key: "bad key", Value: "TOP-SECRET-VALUE", Type: "secret"})
	if err == nil || strings.Contains(err.Error(), "TOP-SECRET-VALUE") {
		t.Fatalf("validation error leaks value: %v", err)
	}
}

func TestPutItemValidatesAndNeedsWorkspace(t *testing.T) {
	s, _ := newStore(t)
	if _, err := s.PutItem("default", secret("bad key", "x"), "u"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("PutItem invalid = %v", err)
	}
	if _, err := s.PutItem("missing", secret("K", "x"), "u"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("PutItem missing ws = %v", err)
	}
	if _, err := s.GetItem("default", "NOPE"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("GetItem missing = %v", err)
	}
	if err := s.DeleteItem("default", "NOPE"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("DeleteItem missing = %v", err)
	}
}

func TestPutGetItemRoundTrip(t *testing.T) {
	s, _ := newStore(t)
	exp := time.Now().Add(24 * time.Hour).UTC().Truncate(time.Second)
	in := Item{
		Key: "DB_URL", Value: "postgres://u:p@h/db", Type: TypeSecret, Sensitive: true,
		Tags: []string{"prod", "db", "prod"}, Description: "main database ünï", ExpiresAt: &exp,
		Version: 99, CreatedAt: time.Unix(1, 0), UpdatedBy: "ignored",
	}
	out, err := s.PutItem("default", in, "alice")
	if err != nil {
		t.Fatal(err)
	}
	if out.Version != 1 || out.UpdatedBy != "alice" || out.CreatedAt.Year() < 2026 {
		t.Fatalf("PutItem result = %+v", out)
	}
	got, err := s.GetItem("default", "DB_URL")
	if err != nil {
		t.Fatal(err)
	}
	if got.Value != in.Value || got.Description != in.Description || got.Type != TypeSecret || !got.Sensitive ||
		!reflect.DeepEqual(got.Tags, []string{"prod", "db"}) || got.Version != 1 || got.UpdatedBy != "alice" ||
		got.ExpiresAt == nil || !got.ExpiresAt.Equal(exp) {
		t.Fatalf("GetItem = %+v", got)
	}
	if !got.UpdatedAt.Equal(out.UpdatedAt) || !got.CreatedAt.Equal(out.CreatedAt) {
		t.Fatalf("timestamps differ: %+v vs %+v", got, out)
	}
	if got.Expired(time.Now()) || !got.Expired(exp.Add(time.Second)) {
		t.Fatal("Expired wrong")
	}
	if (Item{}).Expired(time.Now()) {
		t.Fatal("no expiry should never expire")
	}
	// Note item with empty tags returns non-nil tags.
	mustPut(t, s, "default", Item{Key: "My note", Value: "# md\n```go\nx\n```", Type: TypeNote})
	n, err := s.GetItem("default", "My note")
	if err != nil || n.Tags == nil || len(n.Tags) != 0 || n.Sensitive {
		t.Fatalf("note = %+v err %v", n, err)
	}
}

func TestVersionsPruneAndRollback(t *testing.T) {
	s, _ := newStore(t)
	var first *Item
	for i := 1; i <= 12; i++ {
		it := secret("TOKEN", fmt.Sprintf("value-%d", i), "t")
		it.Description = fmt.Sprintf("desc-%d", i)
		out, err := s.PutItem("default", it, fmt.Sprintf("user%d", i))
		if err != nil {
			t.Fatal(err)
		}
		if out.Version != i {
			t.Fatalf("version = %d, want %d", out.Version, i)
		}
		if i == 1 {
			first = out
		}
	}
	cur, _ := s.GetItem("default", "TOKEN")
	if cur.Version != 12 || cur.Value != "value-12" || !cur.CreatedAt.Equal(first.CreatedAt) {
		t.Fatalf("current = %+v", cur)
	}
	vs, err := s.ItemVersions("default", "TOKEN")
	if err != nil {
		t.Fatal(err)
	}
	if len(vs) != MaxVersions {
		t.Fatalf("len(versions) = %d, want %d", len(vs), MaxVersions)
	}
	for i, v := range vs {
		wantV := 12 - i
		if v.Version != wantV || v.Value != fmt.Sprintf("value-%d", wantV) || v.Description != fmt.Sprintf("desc-%d", wantV) || v.UpdatedBy != fmt.Sprintf("user%d", wantV) {
			t.Fatalf("versions[%d] = %+v", i, v)
		}
	}
	// Pruned versions are gone, also physically.
	if _, err := s.RollbackItem("default", "TOKEN", 2, "r"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("rollback to pruned = %v", err)
	}
	if _, err := s.RollbackItem("default", "TOKEN", 99, "r"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("rollback to unknown = %v", err)
	}
	if _, err := s.RollbackItem("default", "NOPE", 1, "r"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("rollback of missing item = %v", err)
	}
	var histCount int
	s.db.View(func(tx *bolt.Tx) error {
		return tx.Bucket(bHistory).ForEach(func(k, v []byte) error { histCount++; return nil })
	})
	if histCount != MaxVersions-1 {
		t.Fatalf("history rows = %d, want %d", histCount, MaxVersions-1)
	}

	rb, err := s.RollbackItem("default", "TOKEN", 5, "roller")
	if err != nil {
		t.Fatal(err)
	}
	if rb.Version != 13 || rb.Value != "value-5" || rb.Description != "desc-5" || rb.UpdatedBy != "roller" {
		t.Fatalf("rollback result = %+v", rb)
	}
	got, _ := s.GetItem("default", "TOKEN")
	if got.Version != 13 || got.Value != "value-5" {
		t.Fatalf("after rollback = %+v", got)
	}
	vs, _ = s.ItemVersions("default", "TOKEN")
	if len(vs) != MaxVersions || vs[0].Version != 13 || vs[len(vs)-1].Version != 4 {
		t.Fatalf("versions after rollback: len %d first %d last %d", len(vs), vs[0].Version, vs[len(vs)-1].Version)
	}
	// Rollback to the current version also creates a new one.
	rb, err = s.RollbackItem("default", "TOKEN", 13, "r")
	if err != nil || rb.Version != 14 || rb.Value != "value-5" {
		t.Fatalf("rollback to current = %+v %v", rb, err)
	}

	// Delete removes history too.
	if err := s.DeleteItem("default", "TOKEN"); err != nil {
		t.Fatal(err)
	}
	histCount = 0
	s.db.View(func(tx *bolt.Tx) error {
		return tx.Bucket(bHistory).ForEach(func(k, v []byte) error { histCount++; return nil })
	})
	if histCount != 0 {
		t.Fatalf("history rows after delete = %d", histCount)
	}
	if _, err := s.ItemVersions("default", "TOKEN"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("ItemVersions after delete = %v", err)
	}
}

func TestQueryItems(t *testing.T) {
	s, _ := newStore(t)
	put := func(key, val, typ, desc string, tags ...string) {
		mustPut(t, s, "default", Item{Key: key, Value: val, Type: typ, Description: desc, Tags: tags, Sensitive: true})
	}
	put("ZED", "v-zed", TypeSecret, "last one", "prod", "db")
	put("ALPHA", "needle-in-value", TypeSecret, "first", "prod")
	put("MID_KEY", "v", TypeSecret, "Connection to the Database", "dev", "db")
	put("Runbook", "steps", TypeNote, "ops guide", "prod", "docs")
	put("Other", "x", TypeNote, "", "staging-env")

	keys := func(items []Item) string {
		var ks []string
		for _, it := range items {
			ks = append(ks, it.Key)
		}
		return strings.Join(ks, ",")
	}
	tests := []struct {
		name string
		q    Query
		want string
	}{
		{"all sorted", Query{}, "ALPHA,MID_KEY,Other,Runbook,ZED"},
		{"tag", Query{Tags: []string{"prod"}}, "ALPHA,Runbook,ZED"},
		{"tags AND", Query{Tags: []string{"prod", "db"}}, "ZED"},
		{"tags AND none", Query{Tags: []string{"dev", "prod"}}, ""},
		{"type secret", Query{Type: TypeSecret}, "ALPHA,MID_KEY,ZED"},
		{"type note", Query{Type: TypeNote}, "Other,Runbook"},
		{"type+tag", Query{Type: TypeNote, Tags: []string{"prod"}}, "Runbook"},
		{"search key ci", Query{Search: "mid_k"}, "MID_KEY"},
		{"search tag", Query{Search: "STAGING"}, "Other"},
		{"search desc ci", Query{Search: "database"}, "MID_KEY"},
		{"search never value", Query{Search: "needle"}, ""},
		{"search+type", Query{Search: "o", Type: TypeNote}, "Other,Runbook"},
		{"search + tag", Query{Search: "d", Tags: []string{"db"}}, "MID_KEY,ZED"},
	}
	for _, tc := range tests {
		got, err := s.QueryItems("default", tc.q)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if keys(got) != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, keys(got), tc.want)
		}
	}
	all, _ := s.QueryItems("default", Query{Type: TypeSecret, Search: "alpha"})
	if len(all) != 1 || all[0].Value != "needle-in-value" {
		t.Fatalf("query should return decrypted values: %+v", all)
	}
	if _, err := s.QueryItems("missing", Query{}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("query missing ws = %v", err)
	}
	empty, err := s.QueryItems("default", Query{Search: "zzzz"})
	if err != nil || empty == nil {
		t.Fatalf("empty result should be non-nil slice: %v %v", empty, err)
	}
}

func TestLocked(t *testing.T) {
	s := openAt(t, filepath.Join(t.TempDir(), "envpin.db"))
	checks := map[string]func() error{
		"GetItem":     func() error { _, err := s.GetItem("default", "K"); return err },
		"QueryItems":  func() error { _, err := s.QueryItems("default", Query{}); return err },
		"PutItem":     func() error { _, err := s.PutItem("default", secret("K", "v"), "u"); return err },
		"DeleteItem":  func() error { return s.DeleteItem("default", "K") },
		"Versions":    func() error { _, err := s.ItemVersions("default", "K"); return err },
		"Rollback":    func() error { _, err := s.RollbackItem("default", "K", 1, "u"); return err },
		"AppendAudit": func() error { return s.AppendAudit(AuditEvent{Action: "x"}) },
		"QueryAudit":  func() error { _, err := s.QueryAudit(AuditFilter{}); return err },
		"PruneAudit":  func() error { _, err := s.PruneAudit(time.Now()); return err },
		"Dump":        func() error { _, err := s.Dump(); return err },
		"ReplaceAll":  func() error { return s.ReplaceAll(&Dump{Format: 1}) },
		"Rekey":       func() error { return s.Rekey(newKEK(t), nil) },
	}
	for name, f := range checks {
		if err := f(); !errors.Is(err, ErrLocked) {
			t.Errorf("%s before Unlock = %v, want ErrLocked", name, err)
		}
	}
	if ok, err := s.IsInitialized(); err != nil || ok {
		t.Fatalf("IsInitialized fresh = %v %v", ok, err)
	}
	// Workspaces, users and settings work while locked.
	if ok, _ := s.WorkspaceExists(DefaultWorkspace); !ok {
		t.Fatal("default workspace should exist")
	}
	if err := s.Unlock(make([]byte, 5)); !errors.Is(err, ErrInvalid) {
		t.Fatalf("short KEK = %v", err)
	}
	if err := s.Unlock(newKEK(t)); err != nil {
		t.Fatal(err)
	}
	if ok, _ := s.IsInitialized(); !ok {
		t.Fatal("IsInitialized after Unlock = false")
	}
}

func TestUnlockWrongKeyAndRekey(t *testing.T) {
	path := filepath.Join(t.TempDir(), "envpin.db")
	kek1, kek2, kek3 := newKEK(t), newKEK(t), newKEK(t)

	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Unlock(kek1); err != nil {
		t.Fatal(err)
	}
	mustPut(t, s, "default", secret("K", "the-value"))
	if err := s.Rekey(kek2, map[string][]byte{"kdf_salt": []byte("salty")}); err != nil {
		t.Fatal(err)
	}
	if err := s.Rekey(kek2, map[string][]byte{"dekfoo": nil}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("reserved meta name = %v", err)
	}
	// Still readable in this session.
	if it, err := s.GetItem("default", "K"); err != nil || it.Value != "the-value" {
		t.Fatalf("after rekey: %v %v", it, err)
	}
	s.Close()

	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.Unlock(kek1); !errors.Is(err, ErrBadMasterKey) {
		t.Fatalf("old KEK = %v, want ErrBadMasterKey", err)
	}
	if err := s.Unlock(kek3); !errors.Is(err, ErrBadMasterKey) {
		t.Fatalf("random KEK = %v, want ErrBadMasterKey", err)
	}
	if _, err := s.GetItem("default", "K"); !errors.Is(err, ErrLocked) {
		t.Fatalf("after failed unlock = %v, want ErrLocked", err)
	}
	if err := s.Unlock(kek2); err != nil {
		t.Fatal(err)
	}
	it, err := s.GetItem("default", "K")
	if err != nil || it.Value != "the-value" {
		t.Fatalf("data after rekey: %v %v", it, err)
	}
	salt, err := s.MetaGet("kdf_salt")
	if err != nil || string(salt) != "salty" {
		t.Fatalf("meta from rekey = %q %v", salt, err)
	}
}

func TestMeta(t *testing.T) {
	s, _ := newStore(t)
	if _, err := s.MetaGet("nope"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("MetaGet missing = %v", err)
	}
	if err := s.MetaPut("kdf_params", []byte(`{"t":3}`)); err != nil {
		t.Fatal(err)
	}
	v, err := s.MetaGet("kdf_params")
	if err != nil || string(v) != `{"t":3}` {
		t.Fatalf("MetaGet = %q %v", v, err)
	}
	if err := s.MetaPut("dek", []byte("x")); !errors.Is(err, ErrInvalid) {
		t.Fatalf("MetaPut(dek) = %v", err)
	}
	if err := s.MetaPut("dek2", []byte("x")); !errors.Is(err, ErrInvalid) {
		t.Fatalf("MetaPut(dek2) = %v", err)
	}
	if _, err := s.MetaGet("dek"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("MetaGet(dek) = %v", err)
	}
}

func TestSettings(t *testing.T) {
	s, _ := newStore(t)
	if _, ok, err := s.GetSetting("audit_retention_days"); err != nil || ok {
		t.Fatalf("missing setting = %v %v", ok, err)
	}
	if err := s.SetSetting("audit_retention_days", "90"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetSetting("audit_retention_days", "30"); err != nil {
		t.Fatal(err)
	}
	if v, ok, err := s.GetSetting("audit_retention_days"); err != nil || !ok || v != "30" {
		t.Fatalf("setting = %q %v %v", v, ok, err)
	}
	if err := s.SetSetting("empty", ""); err != nil {
		t.Fatal(err)
	}
	if v, ok, _ := s.GetSetting("empty"); !ok || v != "" {
		t.Fatalf("empty setting = %q %v", v, ok)
	}
	if err := s.SetSetting("", "x"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("empty name = %v", err)
	}
}

func TestUsers(t *testing.T) {
	s, _ := newStore(t)
	bad := []User{
		{Name: "", Role: RoleUser}, {Name: "Alice", Role: RoleUser}, {Name: "-x", Role: RoleUser},
		{Name: strings.Repeat("a", 65), Role: RoleUser}, {Name: "ok", Role: "root"},
		{Name: "ok", Role: RoleUser, Grants: map[string]string{"default": "write"}},
	}
	for i, u := range bad {
		u := u
		if err := s.CreateUser(&u); !errors.Is(err, ErrInvalid) {
			t.Errorf("bad[%d] = %v, want ErrInvalid", i, err)
		}
	}
	admin := &User{Name: "admin", Role: RoleAdmin, PasswordHash: "$argon2id$x"}
	if err := s.CreateUser(admin); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(admin.ID, "u_") || len(admin.ID) != 18 || admin.CreatedAt.IsZero() {
		t.Fatalf("admin id/created = %q %v", admin.ID, admin.CreatedAt)
	}
	if err := s.CreateUser(&User{Name: "admin", Role: RoleUser}); !errors.Is(err, ErrExists) {
		t.Fatalf("duplicate name = %v", err)
	}
	bob := &User{Name: "bob.smith_2", Role: RoleUser, Grants: map[string]string{"default": GrantRead}}
	if err := s.CreateUser(bob); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetUserByName("bob.smith_2")
	if err != nil || got.ID != bob.ID || !reflect.DeepEqual(got.Grants, bob.Grants) {
		t.Fatalf("GetUserByName = %+v %v", got, err)
	}
	if g, err := s.GetUser(admin.ID); err != nil || g.PasswordHash != "$argon2id$x" || g.Role != RoleAdmin {
		t.Fatalf("GetUser = %+v %v", g, err)
	}
	if _, err := s.GetUser("u_missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("GetUser missing = %v", err)
	}
	if _, err := s.GetUserByName("zzz"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("GetUserByName missing = %v", err)
	}
	list, err := s.ListUsers()
	if err != nil || len(list) != 2 || list[0].Name != "admin" || list[1].Name != "bob.smith_2" {
		t.Fatalf("ListUsers = %+v %v", list, err)
	}

	// Update: grants + rename keeps index consistent.
	bob.Name = "robert"
	bob.Grants = map[string]string{"default": GrantReadWrite, "other": GrantRead}
	bob.CreatedAt = time.Time{} // must be ignored
	if err := s.UpdateUser(bob); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetUserByName("bob.smith_2"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("old name still resolves: %v", err)
	}
	g, err := s.GetUserByName("robert")
	if err != nil || g.ID != bob.ID || g.CreatedAt.IsZero() || len(g.Grants) != 2 {
		t.Fatalf("after rename = %+v %v", g, err)
	}
	bob.Name = "admin"
	if err := s.UpdateUser(bob); !errors.Is(err, ErrExists) {
		t.Fatalf("rename to taken = %v", err)
	}
	if err := s.UpdateUser(&User{ID: "u_nope", Name: "nope", Role: RoleUser}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("update missing = %v", err)
	}
	// Name can be reused after rename.
	if err := s.CreateUser(&User{Name: "bob.smith_2", Role: RoleUser}); err != nil {
		t.Fatalf("reuse of freed name: %v", err)
	}

	// Delete.
	if err := s.DeleteUser(admin.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetUserByName("admin"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("deleted user by name = %v", err)
	}
	if err := s.DeleteUser(admin.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("delete twice = %v", err)
	}
}

func TestTokens(t *testing.T) {
	s, _ := newStore(t)
	u1 := &User{Name: "u1", Role: RoleUser}
	u2 := &User{Name: "u2", Role: RoleUser}
	for _, u := range []*User{u1, u2} {
		if err := s.CreateUser(u); err != nil {
			t.Fatal(err)
		}
	}
	exp := time.Now().Add(time.Hour).UTC()
	t1 := &Token{UserID: u1.ID, Hash: "hash1", Label: "laptop", Workspaces: []string{"default"}, ReadOnly: true, ExpiresAt: &exp, CreatedAt: time.Now().Add(-2 * time.Hour)}
	t2 := &Token{UserID: u1.ID, Hash: "hash2", RunOnly: true}
	t3 := &Token{UserID: u2.ID, Hash: "hash3"}
	for _, tk := range []*Token{t1, t2, t3} {
		if err := s.CreateToken(tk); err != nil {
			t.Fatal(err)
		}
	}
	if !strings.HasPrefix(t2.ID, "tok_") || len(t2.ID) != 20 || t2.CreatedAt.IsZero() {
		t.Fatalf("token id/created = %q %v", t2.ID, t2.CreatedAt)
	}
	if err := s.CreateToken(&Token{UserID: u1.ID, Hash: "hash1"}); !errors.Is(err, ErrExists) {
		t.Fatalf("duplicate hash = %v", err)
	}
	if err := s.CreateToken(&Token{UserID: u1.ID}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("empty hash = %v", err)
	}
	if err := s.CreateToken(&Token{UserID: "u_ghost", Hash: "hx"}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown user = %v", err)
	}
	got, err := s.GetTokenByHash("hash1")
	if err != nil || got.ID != t1.ID || got.Label != "laptop" || !got.ReadOnly || got.RunOnly ||
		!reflect.DeepEqual(got.Workspaces, []string{"default"}) || got.ExpiresAt == nil || !got.ExpiresAt.Equal(exp) {
		t.Fatalf("GetTokenByHash = %+v %v", got, err)
	}
	if _, err := s.GetTokenByHash("nope"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing hash = %v", err)
	}
	if g, err := s.GetToken(t2.ID); err != nil || !g.RunOnly {
		t.Fatalf("GetToken = %+v %v", g, err)
	}
	all, _ := s.ListTokens("")
	if len(all) != 3 || all[0].ID != t1.ID { // t1 has the oldest CreatedAt
		t.Fatalf("ListTokens(all) = %+v", all)
	}
	mine, _ := s.ListTokens(u1.ID)
	if len(mine) != 2 {
		t.Fatalf("ListTokens(u1) = %d", len(mine))
	}
	if g, _ := s.GetToken(t3.ID); g.LastUsedAt != nil {
		t.Fatal("LastUsedAt should be nil initially")
	}
	at := time.Now().UTC().Add(time.Minute)
	if err := s.TouchToken(t3.ID, at); err != nil {
		t.Fatal(err)
	}
	if g, _ := s.GetToken(t3.ID); g.LastUsedAt == nil || !g.LastUsedAt.Equal(at) {
		t.Fatalf("LastUsedAt = %v", g.LastUsedAt)
	}
	if err := s.TouchToken("tok_nope", at); !errors.Is(err, ErrNotFound) {
		t.Fatalf("touch missing = %v", err)
	}

	// Delete one token: hash lookup must stop working.
	if err := s.DeleteToken(t2.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetTokenByHash("hash2"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("deleted token still resolves: %v", err)
	}
	if err := s.DeleteToken(t2.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("delete twice = %v", err)
	}
	// Hash can be reused after deletion.
	if err := s.CreateToken(&Token{UserID: u2.ID, Hash: "hash2"}); err != nil {
		t.Fatalf("reuse hash: %v", err)
	}

	// Deleting a user deletes the user's tokens only.
	if err := s.DeleteUser(u1.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetTokenByHash("hash1"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("token survived user deletion: %v", err)
	}
	if _, err := s.GetToken(t1.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("token survived user deletion: %v", err)
	}
	rest, _ := s.ListTokens("")
	if len(rest) != 2 {
		t.Fatalf("remaining tokens = %d, want 2", len(rest))
	}
	for _, r := range rest {
		if r.UserID != u2.ID {
			t.Fatalf("foreign token left: %+v", r)
		}
	}
}

func TestAudit(t *testing.T) {
	s, _ := newStore(t)
	base := time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)
	events := []AuditEvent{
		{Time: base, User: "alice", TokenID: "tok_1", TokenLabel: "laptop", IP: "10.0.0.1", Workspace: "default", Key: "A", Action: "read", Result: "ok"},
		{Time: base.Add(1 * time.Hour), User: "bob", TokenID: "tok_2", TokenLabel: "agent", Workspace: "prod", Key: "B", Action: "write", Result: "ok", Detail: "created"},
		{Time: base.Add(2 * time.Hour), User: "alice", TokenID: "tok_1", TokenLabel: "laptop", Workspace: "prod", Key: "A", Action: "delete", Result: "denied"},
		{Time: base.Add(3 * time.Hour), User: "carol", Action: "login", Result: "ok", IP: "10.0.0.9"},
	}
	for _, e := range events {
		if err := s.AppendAudit(e); err != nil {
			t.Fatal(err)
		}
	}
	// ID and Time auto-set.
	before := time.Now().Add(-time.Second)
	if err := s.AppendAudit(AuditEvent{User: "dave", Action: "login"}); err != nil {
		t.Fatal(err)
	}
	all, err := s.QueryAudit(AuditFilter{})
	if err != nil || len(all) != 5 {
		t.Fatalf("all = %d %v", len(all), err)
	}
	if all[0].User != "dave" || all[0].ID == "" || all[0].Time.Before(before) {
		t.Fatalf("auto fields: %+v", all[0])
	}
	if len(all[0].ID) != 24 {
		t.Fatalf("id = %q", all[0].ID)
	}
	for i := 1; i < len(all); i++ {
		if all[i].Time.After(all[i-1].Time) {
			t.Fatalf("not newest-first at %d", i)
		}
	}
	users := func(es []AuditEvent) string {
		var u []string
		for _, e := range es {
			u = append(u, e.User)
		}
		return strings.Join(u, ",")
	}
	tests := []struct {
		name string
		f    AuditFilter
		want string
	}{
		{"user", AuditFilter{User: "alice"}, "alice,alice"},
		{"token id", AuditFilter{Token: "tok_2"}, "bob"},
		{"token label", AuditFilter{Token: "laptop"}, "alice,alice"},
		{"workspace", AuditFilter{Workspace: "prod"}, "alice,bob"},
		{"key", AuditFilter{Key: "A"}, "alice,alice"},
		{"action", AuditFilter{Action: "login"}, "dave,carol"},
		{"since", AuditFilter{Since: base.Add(time.Hour)}, "dave,carol,alice,bob"},
		{"since exact excludes earlier", AuditFilter{Since: base.Add(time.Hour + time.Nanosecond)}, "dave,carol,alice"},
		{"until", AuditFilter{Until: base.Add(time.Hour)}, "bob,alice"},
		{"until before all", AuditFilter{Until: base.Add(-time.Hour)}, ""},
		{"range", AuditFilter{Since: base.Add(time.Hour), Until: base.Add(2 * time.Hour)}, "alice,bob"},
		{"combined", AuditFilter{User: "alice", Workspace: "prod", Action: "delete"}, "alice"},
		{"limit", AuditFilter{Limit: 2}, "dave,carol"},
		{"limit with filter", AuditFilter{User: "alice", Limit: 1}, "alice"},
		{"no match", AuditFilter{User: "zed"}, ""},
	}
	for _, tc := range tests {
		got, err := s.QueryAudit(tc.f)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if users(got) != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, users(got), tc.want)
		}
	}
	if got, _ := s.QueryAudit(AuditFilter{User: "bob"}); got[0].Detail != "created" || got[0].Result != "ok" || got[0].TokenLabel != "agent" {
		t.Fatalf("fields lost: %+v", got[0])
	}
	// Prune the two oldest.
	n, err := s.PruneAudit(base.Add(time.Hour))
	if err != nil || n != 1 {
		t.Fatalf("prune = %d %v, want 1", n, err)
	}
	n, err = s.PruneAudit(base.Add(2*time.Hour + time.Nanosecond))
	if err != nil || n != 2 {
		t.Fatalf("prune = %d %v, want 2", n, err)
	}
	left, _ := s.QueryAudit(AuditFilter{})
	if users(left) != "dave,carol" {
		t.Fatalf("after prune: %s", users(left))
	}
	if n, _ := s.PruneAudit(time.Now().Add(time.Hour)); n != 2 {
		t.Fatalf("prune all = %d", n)
	}
	if left, _ := s.QueryAudit(AuditFilter{}); len(left) != 0 {
		t.Fatalf("not empty: %d", len(left))
	}
}

func TestAuditDefaultLimit(t *testing.T) {
	s, _ := newStore(t)
	base := time.Now().Add(-time.Hour)
	err := s.db.Update(func(tx *bolt.Tx) error {
		for i := 0; i < 1005; i++ {
			if err := putAuditTx(tx, s.dek, AuditEvent{Time: base.Add(time.Duration(i) * time.Millisecond), Action: "x", Detail: fmt.Sprint(i)}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	got, _ := s.QueryAudit(AuditFilter{})
	if len(got) != 1000 || got[0].Detail != "1004" {
		t.Fatalf("default limit: %d first %q", len(got), got[0].Detail)
	}
}

// rawDB reads the database file bytes (the store keeps it open; bbolt writes
// through the page cache so a plain read sees everything committed).
func rawDB(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func markerForms(marker string) map[string][]byte {
	forms := map[string][]byte{"plain": []byte(marker)}
	u16 := utf16.Encode([]rune(marker))
	le := make([]byte, 0, len(u16)*2)
	be := make([]byte, 0, len(u16)*2)
	for _, c := range u16 {
		le = append(le, byte(c), byte(c>>8))
		be = append(be, byte(c>>8), byte(c))
	}
	forms["utf16le"], forms["utf16be"] = le, be
	// Base64 of the marker at each alignment: search the stable middle part.
	for off := 0; off < 3; off++ {
		enc := base64.StdEncoding.EncodeToString([]byte(strings.Repeat("x", off) + marker))
		start := 4
		end := len(enc) - 4
		forms[fmt.Sprintf("b64-%d", off)] = []byte(enc[start:end])
		enc = base64.RawURLEncoding.EncodeToString([]byte(strings.Repeat("x", off) + marker))
		forms[fmt.Sprintf("b64url-%d", off)] = []byte(enc[start : len(enc)-4])
	}
	forms["hex"] = []byte(fmt.Sprintf("%x", marker))
	return forms
}

func TestNoClearTextInDataFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "envpin.db")
	s := openAt(t, path)
	if err := s.Unlock(newKEK(t)); err != nil {
		t.Fatal(err)
	}
	const (
		mVal   = "ZQXVALUEMARKER-7f3a9c1e5b2d"
		mDesc  = "ZQXDESCMARKER-4e8d2a6f0c13"
		mAudit = "ZQXAUDITMARKER-91b7c3d5e2f4"
		mNote  = "ZQXNOTEMARKER-0a6c4e2b8d17"
		mOld   = "ZQXOLDVERSIONMARKER-c5e1a9b3f7d2"
	)
	mustPut(t, s, "default", Item{Key: "SECRET_ONE", Value: mOld, Type: TypeSecret, Sensitive: true, Description: "old"})
	mustPut(t, s, "default", Item{Key: "SECRET_ONE", Value: mVal, Type: TypeSecret, Sensitive: true, Description: mDesc, Tags: []string{"x"}})
	mustPut(t, s, "default", Item{Key: "A note", Value: "# Title\n" + mNote + "\n```sh\necho hi\n```", Type: TypeNote})
	if err := s.AppendAudit(AuditEvent{User: "alice", Action: "write", Result: "ok", Detail: mAudit}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RollbackItem("default", "SECRET_ONE", 1, "u"); err != nil {
		t.Fatal(err)
	}
	// Sanity: the data really is readable through the store.
	if it, err := s.GetItem("default", "SECRET_ONE"); err != nil || it.Value != mOld {
		t.Fatalf("sanity: %v %v", it, err)
	}
	if err := s.db.Sync(); err != nil {
		t.Fatal(err)
	}
	raw := rawDB(t, path)
	for _, m := range []string{mVal, mDesc, mAudit, mNote, mOld} {
		for name, form := range markerForms(m) {
			if bytes.Contains(raw, form) {
				t.Errorf("clear text %s form of %q found in data file", name, m)
			}
		}
	}
	// And the scan itself works: keys are clear by design.
	if !bytes.Contains(raw, []byte("SECRET_ONE")) {
		t.Fatal("scanner sanity check failed: key not found in file")
	}
}

func TestCiphertextBoundToLocation(t *testing.T) {
	s, _ := newStore(t)
	mustPut(t, s, "default", secret("AAA", "value-a"))
	mustPut(t, s, "default", secret("BBB", "value-b"))
	// Swap the sealed value of AAA into BBB's record.
	err := s.db.Update(func(tx *bolt.Tx) error {
		b := tx.Bucket(bItems).Bucket([]byte("default"))
		ra, _ := decodeRec(b.Get([]byte("AAA")))
		rb, _ := decodeRec(b.Get([]byte("BBB")))
		rb.Value = ra.Value
		raw, _ := json.Marshal(rb)
		return b.Put([]byte("BBB"), raw)
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetItem("default", "BBB"); !errors.Is(err, crypto.ErrDecrypt) {
		t.Fatalf("swapped ciphertext = %v, want ErrDecrypt", err)
	}
	if it, err := s.GetItem("default", "AAA"); err != nil || it.Value != "value-a" {
		t.Fatalf("untouched item: %v %v", it, err)
	}
}

func TestOpenTwiceInUse(t *testing.T) {
	path := filepath.Join(t.TempDir(), "envpin.db")
	s := openAt(t, path)
	_ = s
	start := time.Now()
	_, err := Open(path)
	if err == nil {
		t.Fatal("second Open should fail while the first is open")
	}
	if !strings.Contains(err.Error(), "in use by another ep server") {
		t.Fatalf("error = %v", err)
	}
	if time.Since(start) > 10*time.Second {
		t.Fatal("took too long")
	}
}

func TestReopenKeepsData(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a", "b", "envpin.db")
	kek := newKEK(t)
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Unlock(kek); err != nil {
		t.Fatal(err)
	}
	mustPut(t, s, "default", secret("K", "v1"))
	mustPut(t, s, "default", secret("K", "v2"))
	if err := s.CreateWorkspace("w2"); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s = openAt(t, path)
	if err := s.Unlock(kek); err != nil {
		t.Fatal(err)
	}
	vs, err := s.ItemVersions("default", "K")
	if err != nil || len(vs) != 2 || vs[0].Value != "v2" || vs[1].Value != "v1" {
		t.Fatalf("after reopen: %+v %v", vs, err)
	}
	if ok, _ := s.WorkspaceExists("w2"); !ok {
		t.Fatal("w2 lost")
	}
}

func TestDumpReplaceAllRoundTrip(t *testing.T) {
	src, _ := newStore(t)
	if err := src.CreateWorkspace("prod"); err != nil {
		t.Fatal(err)
	}
	exp := time.Now().Add(time.Hour).UTC()
	for i := 1; i <= 3; i++ {
		mustPut(t, src, "default", Item{Key: "K1", Value: fmt.Sprintf("k1-v%d", i), Type: TypeSecret, Sensitive: true, Description: fmt.Sprintf("d%d", i), Tags: []string{"a", "b"}})
	}
	mustPut(t, src, "default", Item{Key: "Plain", Value: "debug", Type: TypeSecret, Sensitive: false, ExpiresAt: &exp})
	mustPut(t, src, "prod", Item{Key: "A note", Value: "# md", Type: TypeNote, Tags: []string{"docs"}})
	if _, err := src.RollbackItem("default", "K1", 1, "roller"); err != nil {
		t.Fatal(err)
	}
	u := &User{Name: "bob", Role: RoleUser, PasswordHash: "hash", Grants: map[string]string{"prod": GrantRead}}
	if err := src.CreateUser(u); err != nil {
		t.Fatal(err)
	}
	tk := &Token{UserID: u.ID, Hash: "thash", Label: "lbl", Workspaces: []string{"prod"}, ReadOnly: true}
	if err := src.CreateToken(tk); err != nil {
		t.Fatal(err)
	}
	if err := src.TouchToken(tk.ID, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := src.SetSetting("audit_retention_days", "45"); err != nil {
		t.Fatal(err)
	}
	if err := src.AppendAudit(AuditEvent{User: "bob", Action: "read", Key: "K1", Detail: "d"}); err != nil {
		t.Fatal(err)
	}
	d, err := src.Dump()
	if err != nil {
		t.Fatal(err)
	}
	if d.Format != 1 || len(d.Workspaces) != 2 || len(d.Items["default"]) != 5 || len(d.Items["prod"]) != 1 ||
		len(d.Users) != 1 || len(d.Tokens) != 1 || len(d.Audit) != 1 || d.Settings["audit_retention_days"] != "45" {
		t.Fatalf("dump shape: %+v", d)
	}
	// Oldest first per key.
	var vers []int
	for _, it := range d.Items["default"] {
		if it.Key == "K1" {
			vers = append(vers, it.Version)
		}
	}
	if !reflect.DeepEqual(vers, []int{1, 2, 3, 4}) {
		t.Fatalf("dump versions = %v", vers)
	}
	// The dump must survive JSON (the backup format).
	blob, err := json.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	var d2 Dump
	if err := json.Unmarshal(blob, &d2); err != nil {
		t.Fatal(err)
	}

	dstFile := filepath.Join(t.TempDir(), "dst.db")
	dst := openAt(t, dstFile)
	kek2 := newKEK(t)
	if err := dst.Unlock(kek2); err != nil {
		t.Fatal(err)
	}
	// Pre-existing data in the target must be wiped.
	mustPut(t, dst, "default", secret("OLD", "old"))
	if err := dst.CreateWorkspace("stale"); err != nil {
		t.Fatal(err)
	}
	if err := dst.CreateUser(&User{Name: "stale", Role: RoleUser}); err != nil {
		t.Fatal(err)
	}
	if err := dst.MetaPut("kdf_salt", []byte("keepme")); err != nil {
		t.Fatal(err)
	}
	if err := dst.ReplaceAll(&d2); err != nil {
		t.Fatalf("ReplaceAll: %v", err)
	}
	d3, err := dst.Dump()
	if err != nil {
		t.Fatal(err)
	}
	d.CreatedAt, d3.CreatedAt = time.Time{}, time.Time{}
	d2.CreatedAt = time.Time{}
	normalize := func(x *Dump) {
		sortedJSON(t, x)
	}
	normalize(d)
	normalize(d3)
	b1, _ := json.Marshal(d)
	b3, _ := json.Marshal(d3)
	if !bytes.Equal(b1, b3) {
		t.Fatalf("round trip differs:\n%s\n%s", b1, b3)
	}
	if _, err := dst.GetItem("default", "OLD"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("old data survived: %v", err)
	}
	if ok, _ := dst.WorkspaceExists("stale"); ok {
		t.Fatal("stale workspace survived")
	}
	if _, err := dst.GetUserByName("stale"); !errors.Is(err, ErrNotFound) {
		t.Fatal("stale user survived")
	}
	if v, err := dst.MetaGet("kdf_salt"); err != nil || string(v) != "keepme" {
		t.Fatalf("meta must be kept: %q %v", v, err)
	}
	// Indexes work after restore.
	if g, err := dst.GetTokenByHash("thash"); err != nil || g.ID != tk.ID {
		t.Fatalf("token by hash after restore: %v %v", g, err)
	}
	if g, err := dst.GetUserByName("bob"); err != nil || g.ID != u.ID {
		t.Fatalf("user by name after restore: %v %v", g, err)
	}
	vs, err := dst.ItemVersions("default", "K1")
	if err != nil || len(vs) != 4 || vs[0].Version != 4 || vs[0].Value != "k1-v1" || vs[3].Value != "k1-v1" || vs[2].Value != "k1-v2" {
		t.Fatalf("history after restore: %+v %v", vs, err)
	}
	// A further put continues the version sequence.
	if out := mustPut(t, dst, "default", secret("K1", "next")); out.Version != 5 {
		t.Fatalf("version after restore = %d", out.Version)
	}
	// Restored data is readable with the new KEK only.
	if err := dst.Close(); err != nil {
		t.Fatal(err)
	}
	re := openAt(t, dstFile)
	if err := re.Unlock(kek2); err != nil {
		t.Fatal(err)
	}
	if err := re.Unlock(newKEK(t)); !errors.Is(err, ErrBadMasterKey) {
		t.Fatalf("other KEK = %v", err)
	}
}

// sortedJSON normalises ordering-insensitive parts of a Dump in place.
func sortedJSON(t *testing.T, d *Dump) {
	t.Helper()
	for i := range d.Items {
		items := d.Items[i]
		for j := range items {
			if items[j].Tags == nil {
				items[j].Tags = []string{}
			}
		}
	}
}

func TestReplaceAllValidation(t *testing.T) {
	s, _ := newStore(t)
	mustPut(t, s, "default", secret("KEEP", "me"))
	good := func() *Dump {
		return &Dump{Format: 1, Workspaces: []Workspace{{Name: "default"}}, Items: map[string][]Item{}}
	}
	tests := []struct {
		name string
		mod  func(d *Dump)
	}{
		{"format", func(d *Dump) { d.Format = 7 }},
		{"bad ws name", func(d *Dump) { d.Workspaces = append(d.Workspaces, Workspace{Name: "BAD"}) }},
		{"items unknown ws", func(d *Dump) { d.Items["ghost"] = []Item{{Key: "K", Value: "v", Type: "secret", Version: 1}} }},
		{"invalid item", func(d *Dump) { d.Items["default"] = []Item{{Key: "1bad", Value: "v", Type: "secret", Version: 1}} }},
		{"no version", func(d *Dump) { d.Items["default"] = []Item{{Key: "K", Value: "v", Type: "secret"}} }},
		{"dup version", func(d *Dump) {
			d.Items["default"] = []Item{{Key: "K", Value: "v", Type: "secret", Version: 1}, {Key: "K", Value: "w", Type: "secret", Version: 1}}
		}},
		{"dup users", func(d *Dump) {
			d.Users = []User{{ID: "u_1", Name: "a", Role: "user"}, {ID: "u_2", Name: "a", Role: "user"}}
		}},
		{"orphan token", func(d *Dump) { d.Tokens = []Token{{ID: "tok_1", UserID: "u_x", Hash: "h"}} }},
	}
	for _, tc := range tests {
		d := good()
		tc.mod(d)
		if err := s.ReplaceAll(d); err == nil {
			t.Errorf("%s: expected error", tc.name)
		}
	}
	if err := s.ReplaceAll(nil); !errors.Is(err, ErrInvalid) {
		t.Errorf("nil dump = %v", err)
	}
	// Nothing changed by failed attempts.
	if it, err := s.GetItem("default", "KEEP"); err != nil || it.Value != "me" {
		t.Fatalf("data changed by failed ReplaceAll: %v %v", it, err)
	}
	// A dump without "default" still leaves one.
	if err := s.ReplaceAll(&Dump{Format: 1}); err != nil {
		t.Fatal(err)
	}
	if ok, _ := s.WorkspaceExists(DefaultWorkspace); !ok {
		t.Fatal("default must exist after restore")
	}
	if got, _ := s.QueryItems("default", Query{}); len(got) != 0 {
		t.Fatal("not wiped")
	}
}

func TestConcurrentPutGet(t *testing.T) {
	s, _ := newStore(t)
	const (
		workers = 8
		rounds  = 25
	)
	var wg sync.WaitGroup
	errc := make(chan error, workers*2)
	for w := 0; w < workers; w++ {
		w := w
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 1; i <= rounds; i++ {
				// Each worker owns a key; one shared key is hammered by everybody.
				own := fmt.Sprintf("OWN_%d", w)
				if _, err := s.PutItem("default", secret(own, fmt.Sprintf("v%d", i)), "w"); err != nil {
					errc <- err
					return
				}
				if _, err := s.PutItem("default", secret("SHARED", fmt.Sprintf("w%d-%d", w, i)), "w"); err != nil {
					errc <- err
					return
				}
				got, err := s.GetItem("default", own)
				if err != nil {
					errc <- err
					return
				}
				if got.Version != i || got.Value != fmt.Sprintf("v%d", i) {
					errc <- fmt.Errorf("own key %s: got version %d value %q at round %d", own, got.Version, got.Value, i)
					return
				}
				if _, err := s.GetItem("default", "SHARED"); err != nil {
					errc <- err
					return
				}
				if _, err := s.QueryItems("default", Query{Search: "own"}); err != nil {
					errc <- err
					return
				}
				if err := s.AppendAudit(AuditEvent{Action: "write", Key: own}); err != nil {
					errc <- err
					return
				}
			}
		}()
	}
	wg.Wait()
	close(errc)
	for err := range errc {
		t.Fatal(err)
	}
	sh, err := s.GetItem("default", "SHARED")
	if err != nil || sh.Version != workers*rounds {
		t.Fatalf("SHARED version = %v, want %d (%v)", sh, workers*rounds, err)
	}
	vs, _ := s.ItemVersions("default", "SHARED")
	if len(vs) != MaxVersions {
		t.Fatalf("versions = %d", len(vs))
	}
	if a, _ := s.QueryAudit(AuditFilter{Limit: 5000}); len(a) != workers*rounds {
		t.Fatalf("audit events = %d, want %d", len(a), workers*rounds)
	}
}

func TestCloseWipesKey(t *testing.T) {
	s, _ := newStore(t)
	dek := s.dek
	if len(dek) != crypto.KeySize {
		t.Fatal("no dek")
	}
	s.Close()
	if !bytes.Equal(dek, make([]byte, crypto.KeySize)) {
		t.Fatal("DEK not wiped on Close")
	}
}
