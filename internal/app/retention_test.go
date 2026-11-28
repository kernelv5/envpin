package app

import (
	"bytes"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kernelv5/envpin/internal/crypto"
	"github.com/kernelv5/envpin/internal/store"
	"github.com/kernelv5/envpin/internal/unlock"
)

func openUnlockedStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "envpin.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	kek, err := crypto.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Unlock(kek); err != nil {
		t.Fatal(err)
	}
	return st
}

// seedAges appends one event per age (in days) and returns their keys.
func seedAges(t *testing.T, st *store.Store, ages []float64) {
	t.Helper()
	now := time.Now()
	for _, age := range ages {
		ev := store.AuditEvent{
			Time: now.Add(-time.Duration(age * 24 * float64(time.Hour))),
			User: "u", Action: "read", Result: "ok",
			Key: fmt.Sprintf("age-%g", age),
		}
		if err := st.AppendAudit(ev); err != nil {
			t.Fatal(err)
		}
	}
}

func keysOf(t *testing.T, st *store.Store) []string {
	t.Helper()
	evs, err := st.QueryAudit(store.AuditFilter{Limit: 10000})
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range evs {
		out = append(out, e.Key)
	}
	return out
}

func TestPruneAuditHonoursRetentionDays(t *testing.T) {
	ages := []float64{0, 0.5, 1.5, 6.9, 7.1, 29, 31, 89, 91, 400}
	for _, tc := range []struct {
		days int
		want []string // newest first
	}{
		{1, []string{"age-0", "age-0.5"}},
		{7, []string{"age-0", "age-0.5", "age-1.5", "age-6.9"}},
		{30, []string{"age-0", "age-0.5", "age-1.5", "age-6.9", "age-7.1", "age-29"}},
		{90, []string{"age-0", "age-0.5", "age-1.5", "age-6.9", "age-7.1", "age-29", "age-31", "age-89"}},
		{1000, []string{"age-0", "age-0.5", "age-1.5", "age-6.9", "age-7.1", "age-29", "age-31", "age-89", "age-91", "age-400"}},
	} {
		t.Run(fmt.Sprintf("%d days", tc.days), func(t *testing.T) {
			st := openUnlockedStore(t)
			seedAges(t, st, ages)
			var warn bytes.Buffer
			pruneAudit(st, tc.days, &warn)
			if warn.Len() != 0 {
				t.Fatalf("unexpected warning: %s", warn.String())
			}
			got := keysOf(t, st)
			if strings.Join(got, ",") != strings.Join(tc.want, ",") {
				t.Fatalf("kept %v, want %v", got, tc.want)
			}
			// Idempotent.
			pruneAudit(st, tc.days, &warn)
			if again := keysOf(t, st); strings.Join(again, ",") != strings.Join(tc.want, ",") {
				t.Fatalf("second prune changed the log: %v", again)
			}
		})
	}
}

func TestPruneAuditWarnsOnFailure(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "envpin.db")) // never unlocked
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	var warn bytes.Buffer
	pruneAudit(st, 90, &warn) // must not panic
	if !strings.Contains(warn.String(), "audit retention prune failed") {
		t.Fatalf("warning = %q", warn.String())
	}
}

// Serve must prune at start using cfg.Audit.RetentionDays, and keep recent events.
func TestServePrunesOldAuditEventsAtStart(t *testing.T) {
	cfg := testCfg(t)
	cfg.Audit.RetentionDays = 30

	// First run creates the store and the key file.
	_, _, stop := startServe(t, cfg)
	if err := stop(); err != nil {
		t.Fatal(err)
	}

	st, err := store.Open(unlock.DBPath(cfg))
	if err != nil {
		t.Fatal(err)
	}
	if err := unlock.Unlock(st, cfg, unlock.Options{Warn: io.Discard}); err != nil {
		st.Close()
		t.Fatal(err)
	}
	seedAges(t, st, []float64{0.1, 29, 31, 45, 120})
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}

	// Second run prunes. A 30-day retention keeps 0.1 and 29 days, drops the rest.
	_, _, stop = startServe(t, cfg)
	if err := stop(); err != nil {
		t.Fatal(err)
	}
	st, err = store.Open(unlock.DBPath(cfg))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := unlock.Unlock(st, cfg, unlock.Options{Warn: io.Discard}); err != nil {
		t.Fatal(err)
	}
	var kept []string
	evs, err := st.QueryAudit(store.AuditFilter{Limit: 10000})
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range evs {
		if strings.HasPrefix(e.Key, "age-") {
			kept = append(kept, e.Key)
		}
	}
	if got := strings.Join(kept, ","); got != "age-0.1,age-29" {
		t.Fatalf("kept %q, want age-0.1,age-29", got)
	}
}
