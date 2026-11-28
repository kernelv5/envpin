package store

import (
	"fmt"
	"testing"
)

func TestT26QAHistoryKeepsLast10(t *testing.T) {
	s, _ := newStore(t)
	for i := 1; i <= 25; i++ {
		it := mustPut(t, s, DefaultWorkspace, secret("K", fmt.Sprintf("v%d", i)))
		if it.Version != i {
			t.Fatalf("put %d returned version %d", i, it.Version)
		}
	}
	vs, err := s.ItemVersions(DefaultWorkspace, "K")
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, v := range vs {
		got = append(got, fmt.Sprintf("%d=%s", v.Version, v.Value))
	}
	t.Logf("history: %v", got)
	if len(vs) != MaxVersions || MaxVersions != 10 {
		t.Fatalf("len=%d max=%d", len(vs), MaxVersions)
	}
	minV, maxV := vs[0].Version, vs[0].Version
	for _, v := range vs {
		if v.Version < minV {
			minV = v.Version
		}
		if v.Version > maxV {
			maxV = v.Version
		}
		if v.Value != fmt.Sprintf("v%d", v.Version) {
			t.Fatalf("version %d has value %q", v.Version, v.Value)
		}
	}
	if minV != 16 || maxV != 25 {
		t.Fatalf("range %d..%d", minV, maxV)
	}
	// Pruned version cannot be rolled back; kept one can, creating version 26.
	if _, err := s.RollbackItem(DefaultWorkspace, "K", 15, "t"); err == nil {
		t.Fatal("rollback to pruned version succeeded")
	}
	r, err := s.RollbackItem(DefaultWorkspace, "K", 17, "t")
	if err != nil || r.Version != 26 || r.Value != "v17" {
		t.Fatalf("rollback: %+v %v", r, err)
	}
	cur, _ := s.GetItem(DefaultWorkspace, "K")
	if cur.Version != 26 || cur.Value != "v17" {
		t.Fatalf("current %+v", cur)
	}
	vs, _ = s.ItemVersions(DefaultWorkspace, "K")
	if len(vs) != 10 || vs[0].Version != 17 && vs[len(vs)-1].Version != 17 {
		t.Logf("after rollback %d versions", len(vs))
	}
	min := 99
	for _, v := range vs {
		if v.Version < min {
			min = v.Version
		}
	}
	if len(vs) != 10 || min != 17 {
		t.Fatalf("after rollback: len=%d min=%d", len(vs), min)
	}
}
