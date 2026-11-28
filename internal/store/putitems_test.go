package store

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

func TestPutItemsWritesAllInOneGo(t *testing.T) {
	s, _ := newStore(t)
	if _, err := s.PutItem("default", Item{Key: "OLD", Value: "old-value-1", Type: TypeSecret, Sensitive: true}, "seed"); err != nil {
		t.Fatal(err)
	}
	items := []Item{
		{Key: "NEW_A", Value: "va", Type: TypeSecret, Sensitive: true, Tags: []string{"t", "t", "u"}},
		{Key: "OLD", Value: "old-value-2", Type: TypeSecret, Sensitive: false, Description: "d"},
		{Key: "A note", Value: "# body", Type: TypeNote, Sensitive: true},
	}
	got, err := s.PutItems("default", items, "bob")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 || got[0].Key != "NEW_A" || got[1].Key != "OLD" || got[2].Key != "A note" {
		t.Fatalf("returned %+v", got)
	}
	if got[0].Version != 1 || got[1].Version != 2 || got[0].UpdatedBy != "bob" || got[0].CreatedAt.IsZero() {
		t.Fatalf("returned items: %+v %+v", got[0], got[1])
	}
	a, err := s.GetItem("default", "NEW_A")
	if err != nil || a.Value != "va" || len(a.Tags) != 2 {
		t.Fatalf("NEW_A = %+v, %v", a, err)
	}
	o, _ := s.GetItem("default", "OLD")
	if o.Value != "old-value-2" || o.Version != 2 || o.Sensitive || o.Description != "d" {
		t.Fatalf("OLD = %+v", o)
	}
	vs, err := s.ItemVersions("default", "OLD")
	if err != nil || len(vs) != 2 || vs[1].Value != "old-value-1" {
		t.Fatalf("versions %+v %v", vs, err)
	}
	if n, _ := s.GetItem("default", "A note"); n == nil || n.Type != TypeNote {
		t.Fatalf("note = %+v", n)
	}
}

func TestPutItemsIsAtomic(t *testing.T) {
	s, _ := newStore(t)
	if _, err := s.PutItem("default", Item{Key: "KEEP", Value: "keep-1", Type: TypeSecret, Sensitive: true}, "seed"); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name  string
		ws    string
		items []Item
		want  error
	}{
		{"invalid item", "default", []Item{{Key: "KEEP", Value: "keep-2", Type: TypeSecret}, {Key: "1bad", Value: "x", Type: TypeSecret}}, ErrInvalid},
		{"empty value", "default", []Item{{Key: "KEEP", Value: "keep-2", Type: TypeSecret}, {Key: "E", Value: "", Type: TypeSecret}}, ErrInvalid},
		{"missing workspace", "nope", []Item{{Key: "KEEP", Value: "keep-2", Type: TypeSecret}}, ErrNotFound},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := s.PutItems(tc.ws, tc.items, "x"); !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
			k, _ := s.GetItem("default", "KEEP")
			if k.Value != "keep-1" || k.Version != 1 {
				t.Fatalf("KEEP changed: %+v", k)
			}
			if all, _ := s.QueryItems("default", Query{}); len(all) != 1 {
				t.Fatalf("items = %d", len(all))
			}
		})
	}
	// the message names the item, never the value
	_, err := s.PutItems("default", []Item{{Key: "1bad", Value: "SECRET-VALUE-XYZ", Type: TypeSecret}}, "x")
	if err == nil || !strings.Contains(err.Error(), "1bad") || strings.Contains(err.Error(), "SECRET-VALUE-XYZ") {
		t.Fatalf("err = %v", err)
	}
}

func TestPutItemsEmptyAndDuplicates(t *testing.T) {
	s, _ := newStore(t)
	if got, err := s.PutItems("default", nil, "x"); err != nil || len(got) != 0 {
		t.Fatalf("%v %v", got, err)
	}
	got, err := s.PutItems("default", []Item{{Key: "D", Value: "first", Type: TypeSecret}, {Key: "D", Value: "second", Type: TypeSecret}}, "x")
	if err != nil || got[1].Version != 2 {
		t.Fatalf("%+v %v", got, err)
	}
	if d, _ := s.GetItem("default", "D"); d.Value != "second" {
		t.Fatalf("D = %+v", d)
	}
}

func TestPutItemsMany(t *testing.T) {
	s, _ := newStore(t)
	var items []Item
	for i := 0; i < 2000; i++ {
		items = append(items, Item{Key: fmt.Sprintf("K%d", i), Value: fmt.Sprintf("v%d", i), Type: TypeSecret, Sensitive: true})
	}
	if _, err := s.PutItems("default", items, "x"); err != nil {
		t.Fatal(err)
	}
	if all, _ := s.QueryItems("default", Query{}); len(all) != 2000 {
		t.Fatalf("items = %d", len(all))
	}
}
