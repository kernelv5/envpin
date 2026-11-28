package store

import (
	"path/filepath"
	"testing"
	"time"
)

func qaAuditStore(t *testing.T) *Store {
	t.Helper()
	s := openAt(t, filepath.Join(t.TempDir(), "envpin.db"))
	if err := s.Unlock(newKEK(t)); err != nil {
		t.Fatal(err)
	}
	return s
}

// QA T17: an Until far in the future ("no end") must not hide events. UnixNano overflows int64
// after the year 2262, so a naive nanos(Until)+1 wraps and the query returns nothing.
func TestQAAuditUntilFarFutureStillMatches(t *testing.T) {
	s := qaAuditStore(t)
	if err := s.AppendAudit(AuditEvent{Time: time.Now(), User: "u", Action: "read", Result: "ok"}); err != nil {
		t.Fatal(err)
	}
	for _, until := range []time.Time{
		time.Date(2262, 4, 11, 0, 0, 0, 0, time.UTC), // still representable
		time.Date(2262, 12, 31, 23, 59, 59, 0, time.UTC),
		time.Date(2300, 1, 1, 0, 0, 0, 0, time.UTC),
		time.Date(9999, 12, 31, 23, 59, 59, 999999999, time.UTC),
	} {
		evs, err := s.QueryAudit(AuditFilter{Until: until})
		if err != nil {
			t.Fatal(err)
		}
		if len(evs) != 1 {
			t.Errorf("Until=%v: got %d events, want 1", until, len(evs))
		}
	}
}

// Since far in the future / far in the past must be handled too.
func TestQAAuditSinceExtremes(t *testing.T) {
	s := qaAuditStore(t)
	if err := s.AppendAudit(AuditEvent{Time: time.Now(), User: "u", Action: "read", Result: "ok"}); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		since time.Time
		want  int
	}{
		{time.Date(1, 1, 1, 0, 0, 0, 0, time.UTC), 1},
		{time.Date(1900, 1, 1, 0, 0, 0, 0, time.UTC), 1},
		{time.Date(2300, 1, 1, 0, 0, 0, 0, time.UTC), 0},
		{time.Date(9999, 12, 31, 0, 0, 0, 0, time.UTC), 0},
	} {
		evs, err := s.QueryAudit(AuditFilter{Since: c.since})
		if err != nil {
			t.Fatal(err)
		}
		if len(evs) != c.want {
			t.Errorf("Since=%v: got %d events, want %d", c.since, len(evs), c.want)
		}
	}
}
