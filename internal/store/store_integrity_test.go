package store

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/kernelv5/envpin/internal/crypto"
)

// Editing any clear metadata of a stored record must make it fail to open:
// the metadata is authenticated through the AAD of the sealed value/description.
func TestTamperedMetadataRejected(t *testing.T) {
	exp := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
	later := exp.Add(48 * time.Hour)
	mutations := []struct {
		name string
		mod  func(r *itemRec)
	}{
		{"flip sensitive", func(r *itemRec) { r.Sensitive = !r.Sensitive }},
		{"change type", func(r *itemRec) { r.Type = TypeNote }},
		{"change tag", func(r *itemRec) { r.Tags[0] = "dev" }},
		{"add tag", func(r *itemRec) { r.Tags = append(r.Tags, "extra") }},
		{"drop tags", func(r *itemRec) { r.Tags = nil }},
		{"reorder tags", func(r *itemRec) { r.Tags[0], r.Tags[1] = r.Tags[1], r.Tags[0] }},
		{"change expiry", func(r *itemRec) { r.ExpiresAt = &later }},
		{"remove expiry", func(r *itemRec) { r.ExpiresAt = nil }},
		{"change created_at", func(r *itemRec) { r.CreatedAt = r.CreatedAt.Add(time.Hour) }},
		{"change updated_at", func(r *itemRec) { r.UpdatedAt = r.UpdatedAt.Add(time.Hour) }},
		{"change updated_by", func(r *itemRec) { r.UpdatedBy = "mallory" }},
		{"change version", func(r *itemRec) { r.Version++ }},
		{"change key", func(r *itemRec) { r.Key = "OTHER" }},
	}
	for _, m := range mutations {
		t.Run("current/"+m.name, func(t *testing.T) {
			s, _ := newStore(t)
			in := secret("K", "the-value", "prod", "db")
			in.ExpiresAt = &exp
			in.Description = "d"
			mustPut(t, s, "default", in)
			var r itemRec
			if err := json.Unmarshal(qaRawItem(t, s, "default", "K"), &r); err != nil {
				t.Fatal(err)
			}
			m.mod(&r)
			raw, _ := json.Marshal(r)
			qaSetRawItem(t, s, "default", "K", raw)
			if it, err := s.GetItem("default", "K"); err == nil {
				t.Fatalf("tampered record accepted: %+v", it)
			} else if !errors.Is(err, crypto.ErrDecrypt) {
				t.Fatalf("error = %v, want wrapping ErrDecrypt", err)
			}
			if _, err := s.QueryItems("default", Query{}); err == nil {
				t.Fatal("QueryItems accepted tampered record")
			}
			if _, err := s.Dump(); err == nil {
				t.Fatal("Dump accepted tampered record")
			}
			// A write must not silently move a tampered record into history.
			if _, err := s.PutItem("default", secret("K", "new"), "u"); err == nil {
				t.Fatal("PutItem accepted tampered current record")
			}
			if n := qaHistCount(t, s, "default", "K"); n != 0 {
				t.Fatalf("tampered record moved into history (%d rows)", n)
			}
		})
		t.Run("history/"+m.name, func(t *testing.T) {
			s, _ := newStore(t)
			for i := 0; i < 2; i++ {
				in := secret("K", "the-value", "prod", "db")
				in.ExpiresAt = &exp
				mustPut(t, s, "default", in)
			}
			var r itemRec
			if err := json.Unmarshal(qaRawHist(t, s, "default", "K", 1), &r); err != nil {
				t.Fatal(err)
			}
			m.mod(&r)
			raw, _ := json.Marshal(r)
			qaSetRawHist(t, s, "default", "K", 1, raw)
			if _, err := s.ItemVersions("default", "K"); err == nil {
				t.Fatal("ItemVersions accepted tampered history record")
			}
			if _, err := s.RollbackItem("default", "K", 1, "u"); err == nil {
				t.Fatal("RollbackItem accepted tampered history record")
			}
			if _, err := s.Dump(); err == nil {
				t.Fatal("Dump accepted tampered history record")
			}
		})
	}
}

// Metadata stays readable in the clear and an untouched record opens fine,
// including after JSON round trips of times and non-UTC expiry.
func TestMetadataAuthenticationRoundTrip(t *testing.T) {
	s, _ := newStore(t)
	loc := time.FixedZone("x", 5*3600+1800)
	exp := time.Date(2031, 5, 6, 7, 8, 9, 123456789, loc)
	in := Item{Key: "N o t e", Type: TypeNote, Value: "body", Tags: []string{"b", "a", "b"}, ExpiresAt: &exp, Description: "ü"}
	mustPut(t, s, "default", in)
	mustPut(t, s, "default", in)
	if _, err := s.RollbackItem("default", "N o t e", 1, "x"); err != nil {
		t.Fatal(err)
	}
	vs, err := s.ItemVersions("default", "N o t e")
	if err != nil || len(vs) != 3 {
		t.Fatalf("versions = %d %v", len(vs), err)
	}
	if !vs[0].ExpiresAt.Equal(exp) || len(vs[0].Tags) != 2 || vs[0].Tags[0] != "b" {
		t.Fatalf("metadata changed: %+v", vs[0])
	}
	if _, err := s.Dump(); err != nil {
		t.Fatal(err)
	}
	var r itemRec
	_ = json.Unmarshal(qaRawItem(t, s, "default", "N o t e"), &r)
	if r.Tags[0] != "b" || r.Type != TypeNote { // still clear text
		t.Fatalf("clear metadata missing: %+v", r)
	}
}

// A record can only be opened at the location it was sealed for; the
// location comes from the caller/bucket key, not from the record.
func TestRecordBoundToRequestedLocation(t *testing.T) {
	s, _ := newStore(t)
	mustPut(t, s, "default", secret("AAA", "a"))
	mustPut(t, s, "default", secret("BBB", "b"))
	raw := qaRawItem(t, s, "default", "AAA")
	qaSetRawItem(t, s, "default", "BBB", raw)
	// Even with the inner key rewritten to match the location, the AAD fails.
	var r itemRec
	_ = json.Unmarshal(raw, &r)
	r.Key = "BBB"
	fixed, _ := json.Marshal(r)
	qaSetRawItem(t, s, "default", "BBB", fixed)
	if it, err := s.GetItem("default", "BBB"); err == nil {
		t.Fatalf("served %+v", it)
	}
	// RollbackItem never writes into another key.
	mustPut(t, s, "default", secret("AAA", "a2"))
	if _, err := s.RollbackItem("default", "BBB", 1, "u"); err == nil {
		t.Fatal("rollback on corrupt record succeeded")
	}
	if it, err := s.GetItem("default", "AAA"); err != nil || it.Version != 2 || it.Value != "a2" {
		t.Fatalf("AAA modified by rollback of BBB: %+v %v", it, err)
	}
}
