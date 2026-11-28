package audit

import (
	"net/http/httptest"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/kernelv5/envpin/internal/auth"
	"github.com/kernelv5/envpin/internal/store"
)

func TestClip(t *testing.T) {
	for _, tc := range []struct {
		name, in string
		want     string
	}{
		{"empty", "", ""},
		{"short", "abc", "abc"},
		{"exactly max", strings.Repeat("a", maxField), strings.Repeat("a", maxField)},
		{"one over", strings.Repeat("a", maxField+1), strings.Repeat("a", maxField-1) + clipMarker},
		{"huge", strings.Repeat("a", 60000), strings.Repeat("a", maxField-1) + clipMarker},
		{"multibyte within max", strings.Repeat("é", maxField), strings.Repeat("é", maxField)},
		{"multibyte over", strings.Repeat("日", maxField+10), strings.Repeat("日", maxField-1) + clipMarker},
		{"invalid utf8", "a\xffb", "a\uFFFDb"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := clip(tc.in)
			if got != tc.want {
				t.Fatalf("clip = %q, want %q", got, tc.want)
			}
			if !utf8.ValidString(got) || utf8.RuneCountInString(got) > maxField {
				t.Fatalf("clip result invalid: %d runes", utf8.RuneCountInString(got))
			}
		})
	}
}

func TestEveryFieldIsClipped(t *testing.T) {
	st := newStore(t, true)
	r := New(st, nil)
	long := strings.Repeat("x", 60000)
	p := &auth.Principal{
		User:  store.User{Name: long},
		Token: &store.Token{ID: long, Label: long},
	}
	r.Record(httptest.NewRequest("GET", "/x", nil), p, long, long, long, ResultOK, long)
	r.RecordAnon(nil, long, long, ResultDenied, long)
	evs, err := st.QueryAudit(store.AuditFilter{})
	if err != nil || len(evs) != 2 {
		t.Fatalf("events = %d, err %v", len(evs), err)
	}
	for _, e := range evs {
		for name, v := range map[string]string{"user": e.User, "token id": e.TokenID, "token label": e.TokenLabel,
			"workspace": e.Workspace, "key": e.Key, "action": e.Action, "detail": e.Detail} {
			if v == "" {
				continue
			}
			if utf8.RuneCountInString(v) != maxField || !strings.HasSuffix(v, clipMarker) {
				t.Errorf("%s not clipped: %d runes", name, utf8.RuneCountInString(v))
			}
		}
		if e.User == "" || e.Action == "" {
			t.Errorf("event lost its user or action: %+v", e)
		}
	}
}
