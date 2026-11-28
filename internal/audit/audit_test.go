package audit

import (
	"bytes"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/kernelv5/envpin/internal/auth"
	"github.com/kernelv5/envpin/internal/crypto"
	"github.com/kernelv5/envpin/internal/store"
)

func newStore(t *testing.T, unlock bool) *store.Store {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "a.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	if unlock {
		k, _ := crypto.NewKey()
		if err := st.Unlock(k); err != nil {
			t.Fatal(err)
		}
	}
	return st
}

func TestRecordFillsFields(t *testing.T) {
	st := newStore(t, true)
	r := New(st, nil)
	req := httptest.NewRequest("GET", "/x", nil)
	req.RemoteAddr = "203.0.113.7:5555"
	req.Header.Set("X-Forwarded-For", "9.9.9.9") // proxy headers are never trusted

	p := &auth.Principal{
		User:  store.User{Name: "alice"},
		Token: &store.Token{ID: "tok_1", Label: "laptop"},
	}
	before := time.Now().Add(-time.Second)
	r.Record(req, p, "reveal", "dev", "DB_PASSWORD", ResultOK, "count=1")
	r.Record(req, &auth.Principal{User: store.User{Name: "bob"}, SessionID: "s"}, "login", "", "", ResultOK, "")
	r.Record(req, nil, "read", "dev", "K", ResultDenied, "")
	r.RecordAnon(req, "mallory", "login", ResultDenied, "invalid credentials")

	evs, err := st.QueryAudit(store.AuditFilter{})
	if err != nil || len(evs) != 4 {
		t.Fatalf("events = %d, err %v", len(evs), err)
	}
	byAction := func(action, user string) store.AuditEvent {
		for _, e := range evs {
			if e.Action == action && e.User == user {
				return e
			}
		}
		t.Fatalf("no event %s/%s in %+v", action, user, evs)
		return store.AuditEvent{}
	}
	e := byAction("reveal", "alice")
	if e.TokenID != "tok_1" || e.TokenLabel != "laptop" || e.IP != "203.0.113.7" || e.Workspace != "dev" ||
		e.Key != "DB_PASSWORD" || e.Result != "ok" || e.Detail != "count=1" || e.Time.Before(before) || e.ID == "" {
		t.Fatalf("event = %+v", e)
	}
	if e := byAction("login", "bob"); e.TokenID != "" || e.TokenLabel != "web-session" {
		t.Fatalf("session event = %+v", e)
	}
	if e := byAction("read", ""); e.Result != "denied" || e.TokenLabel != "" || e.IP != "203.0.113.7" {
		t.Fatalf("anonymous principal event = %+v", e)
	}
	if e := byAction("login", "mallory"); e.Result != "denied" || e.Detail != "invalid credentials" || e.TokenID != "" {
		t.Fatalf("anon event = %+v", e)
	}
}

func TestResultAndDetailNormalised(t *testing.T) {
	st := newStore(t, true)
	r := New(st, nil)
	r.Record(nil, nil, "a", "", "", "", "")
	r.Record(nil, nil, "b", "", "", "weird", "")
	r.Record(nil, nil, "c", "", "", ResultError, strings.Repeat("d", 1000))
	evs, _ := st.QueryAudit(store.AuditFilter{})
	got := map[string]store.AuditEvent{}
	for _, e := range evs {
		got[e.Action] = e
	}
	if got["a"].Result != "ok" || got["b"].Result != "error" || got["c"].Result != "error" {
		t.Fatalf("results = %v %v %v", got["a"].Result, got["b"].Result, got["c"].Result)
	}
	if d := got["c"].Detail; utf8.RuneCountInString(d) != maxField || !strings.HasSuffix(d, clipMarker) {
		t.Fatalf("detail = %q (%d runes)", d, utf8.RuneCountInString(d))
	}
	if got["a"].IP != "" {
		t.Fatalf("nil request must give empty IP, got %q", got["a"].IP)
	}
}

func TestWriteFailureGoesToErrLogAndNeverPanics(t *testing.T) {
	st := newStore(t, false) // locked: AppendAudit fails
	var log bytes.Buffer
	r := New(st, &log)
	r.Record(nil, nil, "read", "dev", "K", ResultOK, "count=1")
	r.RecordAnon(nil, "u", "login", ResultDenied, "")
	if n := strings.Count(log.String(), "audit: cannot record"); n != 2 {
		t.Fatalf("errLog = %q", log.String())
	}
}

func TestNilRecorderIsNoop(t *testing.T) {
	var r *Recorder
	r.Record(nil, nil, "x", "", "", ResultOK, "")
	r.RecordAnon(nil, "u", "x", ResultOK, "")
	r.Logf("nothing %d", 1)
	New(nil, nil).Record(nil, nil, "x", "", "", ResultOK, "") // nil store: dropped silently
}

func TestConcurrentRecord(t *testing.T) {
	st := newStore(t, true)
	r := New(st, nil)
	done := make(chan struct{})
	for i := 0; i < 8; i++ {
		go func() {
			defer func() { done <- struct{}{} }()
			for j := 0; j < 10; j++ {
				r.Record(nil, nil, "read", "dev", "K", ResultOK, "")
			}
		}()
	}
	for i := 0; i < 8; i++ {
		<-done
	}
	evs, _ := st.QueryAudit(store.AuditFilter{})
	if len(evs) != 80 {
		t.Fatalf("events = %d, want 80", len(evs))
	}
}
