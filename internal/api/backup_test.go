package api

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"net/http"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/kernelv5/envpin/internal/crypto"
	"github.com/kernelv5/envpin/internal/store"
)

const bkPass = "correct horse battery staple"

func (e *testEnv) backupAs(who, pass string) *bytesResp {
	e.t.Helper()
	w := e.as(who, http.MethodPost, "/api/v1/backup", map[string]string{"passphrase": pass})
	return &bytesResp{w.Code, w.Body.Bytes(), w.Header()}
}

type bytesResp struct {
	code int
	body []byte
	hdr  http.Header
}

func (e *testEnv) restoreAs(who string, blob []byte, pass string) (int, string) {
	e.t.Helper()
	w := e.doWith(http.MethodPost, "/api/v1/restore", blob, func(r *http.Request) {
		r.Header.Set("Content-Type", "application/octet-stream")
		if tok := e.tokens[who]; tok != "" {
			r.Header.Set("Authorization", "Bearer "+tok)
		}
		if pass != "" {
			r.Header.Set("X-Backup-Passphrase", pass)
		}
	})
	return w.Code, w.Body.String()
}

func (e *testEnv) dump() *store.Dump {
	e.t.Helper()
	d, err := e.st.Dump()
	e.must(err)
	return d
}

// sealed builds a backup blob from an arbitrary plaintext (after gzip when gz is true).
func sealed(t *testing.T, pass string, plain []byte, gz bool) []byte {
	t.Helper()
	if gz {
		var b bytes.Buffer
		zw := gzip.NewWriter(&b)
		zw.Write(plain)
		zw.Close()
		plain = b.Bytes()
	}
	blob, err := crypto.SealWithPassphrase([]byte(pass), plain)
	if err != nil {
		t.Fatal(err)
	}
	return blob
}

// dataDump is Dump without the volatile parts (timestamp, audit log, token last-use times).
func (e *testEnv) dataDump() *store.Dump {
	d := e.dump()
	d.Audit, d.CreatedAt = nil, time.Time{}
	for i := range d.Tokens {
		d.Tokens[i].LastUsedAt = nil
	}
	return d
}

func errMsg(body string) string {
	var eb struct {
		Error struct{ Message string } `json:"error"`
	}
	_ = json.Unmarshal([]byte(body), &eb)
	return eb.Error.Message
}

func TestBackupRestorePermissions(t *testing.T) {
	e := newTestEnv(t)
	want := map[string]int{"admin": 200, "nadmin": 403, "rw": 403, "ro": 403, "narrow": 403, "rotok": 403, "runonly": 403, "expired": 401, "revoked": 401, "none": 401}
	blob := e.backupAs("admin", bkPass).body
	before := e.dump()
	for _, who := range principals {
		got := e.backupAs(who, bkPass)
		if got.code != want[who] {
			t.Errorf("backup as %s = %d, want %d", who, got.code, want[who])
		}
		if want[who] != 200 && strings.Contains(string(got.body), "ETPB") {
			t.Errorf("backup as %s leaked a file in an error", who)
		}
	}
	for _, who := range principals {
		if who == "admin" {
			continue // a successful restore is covered by the round-trip test
		}
		code, body := e.restoreAs(who, blob, bkPass)
		if code != want[who] {
			t.Errorf("restore as %s = %d, want %d (%s)", who, code, want[who], body)
		}
	}
	// Denied attempts changed nothing and were audited.
	after := e.dump()
	if !reflect.DeepEqual(before.Items, after.Items) || !reflect.DeepEqual(before.Users, after.Users) {
		t.Error("denied restore changed data")
	}
	if hasEvent(e.auditEvents(store.AuditFilter{}), "restore", "denied") == nil {
		t.Error("denied restore not audited")
	}
	if hasEvent(e.auditEvents(store.AuditFilter{}), "backup", "denied") == nil {
		t.Error("denied backup not audited")
	}
}

func TestBackupRequestValidation(t *testing.T) {
	e := newTestEnv(t)
	for name, body := range map[string]any{
		"short":          map[string]string{"passphrase": "1234567"},
		"empty":          map[string]string{"passphrase": ""},
		"missing":        map[string]string{},
		"unknown":        map[string]string{"passphrase": bkPass, "extra": "x"},
		"not json":       "passphrase=abcdefghij",
		"no body":        nil,
		"trailing space": map[string]string{"passphrase": "abcdefghij "},
		"leading space":  map[string]string{"passphrase": " abcdefghij"},
		"control char":   map[string]string{"passphrase": "abcdef\tghij"},
	} {
		w := e.as("admin", http.MethodPost, "/api/v1/backup", body)
		wantError(t, w, 400, "bad_request")
		if strings.Contains(w.Body.String(), "1234567") {
			t.Errorf("%s: passphrase echoed: %s", name, w.Body.String())
		}
	}
	// Length bounds: 1024 characters is accepted, 1025 is not; far larger bodies are 413.
	if got := e.backupAs("admin", strings.Repeat("x", MaxBackupPassphrase)); got.code != 200 {
		t.Errorf("1024-char passphrase = %d", got.code)
	}
	w := e.as("admin", http.MethodPost, "/api/v1/backup", map[string]string{"passphrase": strings.Repeat("x", MaxBackupPassphrase+1)})
	wantError(t, w, 400, "bad_request")
	if !strings.Contains(errMsg(w.Body.String()), "at most 1024") {
		t.Errorf("message = %q", errMsg(w.Body.String()))
	}
	wantError(t, e.as("admin", http.MethodPost, "/api/v1/backup", map[string]string{"passphrase": strings.Repeat("x", 70000)}), 413, "too_large")
	// Exactly 8 characters (multi-byte counts as characters) is accepted.
	if got := e.backupAs("admin", "pässwörd"); got.code != 200 {
		t.Errorf("8-char passphrase = %d", got.code)
	}
}

func TestBackupFileShape(t *testing.T) {
	e := newTestEnv(t)
	got := e.backupAs("admin", bkPass)
	if got.code != 200 {
		t.Fatalf("status %d", got.code)
	}
	if ct := got.hdr.Get("Content-Type"); ct != "application/octet-stream" {
		t.Errorf("Content-Type = %q", ct)
	}
	if cd := got.hdr.Get("Content-Disposition"); !regexp.MustCompile(`^attachment; filename="envpin-backup-\d{8}T\d{6}Z\.etb"$`).MatchString(cd) {
		t.Errorf("Content-Disposition = %q", cd)
	}
	if !crypto.IsPassphraseBlob(got.body) {
		t.Fatal("not a passphrase blob")
	}
	// No clear text anywhere: not the values, keys, workspace names, user names or the passphrase.
	for _, s := range append(append([]string{}, e.secrets...), "DB_PASSWORD", "Meeting notes", "admin-full", "prod", bkPass, "Main Postgres") {
		if bytes.Contains(got.body, []byte(s)) {
			t.Errorf("backup file contains clear text %q", s)
		}
	}
	// It decrypts to gzip JSON that contains the values (so the file is complete).
	gz, err := crypto.OpenWithPassphrase([]byte(bkPass), got.body)
	if err != nil {
		t.Fatal(err)
	}
	zr, err := gzip.NewReader(bytes.NewReader(gz))
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	buf.ReadFrom(zr)
	if !strings.Contains(buf.String(), valDBPass) {
		t.Error("decrypted backup lacks the values")
	}
	// Two backups differ (fresh salt and nonce).
	if again := e.backupAs("admin", bkPass); bytes.Equal(again.body, got.body) {
		t.Error("two backups are identical")
	}
}

func TestBackupRestoreRoundTripOtherMachine(t *testing.T) {
	a := newTestEnv(t)
	// Make the data interesting: history, settings, a session.
	a.put("dev", store.Item{Key: "DB_PASSWORD", Value: "rotated-secret-v2", Sensitive: true, Tags: []string{"backend"}})
	a.put("dev", store.Item{Key: "DB_PASSWORD", Value: "rotated-secret-v3", Sensitive: true})
	a.must(a.st.SetSetting("ui_idle_timeout", "30m"))
	a.must(a.st.SetSetting("clipboard_clear", "45s"))

	blob := a.backupAs("admin", bkPass).body
	want := a.dump() // nothing else touches A between the backup and this dump
	if n := len(want.Audit); n == 0 || want.Audit[n-1].Action != "backup" {
		t.Fatalf("expected the backup event last in A's audit log, got %+v", want.Audit)
	}
	want.Audit = want.Audit[:len(want.Audit)-1] // the backup event was written after the dump

	// "Another machine": own store, own random master key, own users and data.
	b := newTestEnv(t)
	b.must(b.st.CreateWorkspace("local-only"))
	b.put("local-only", store.Item{Key: "LOCAL", Value: "local-only-secret-value", Sensitive: true})
	sess, err := b.sessions.New(b.users["admin"].ID)
	b.must(err)
	oldToken := b.tokens["admin"]

	code, body := b.restoreAs("admin", blob, bkPass)
	if code != 204 || body != "" {
		t.Fatalf("restore = %d %q", code, body)
	}

	got := b.dump()
	if n := len(got.Audit); n == 0 || got.Audit[n-1].Action != "restore" || got.Audit[n-1].Result != "ok" {
		t.Fatalf("restore event missing at the end of the audit log: %+v", got.Audit)
	}
	got.Audit = got.Audit[:len(got.Audit)-1]
	want.CreatedAt, got.CreatedAt = time.Time{}, time.Time{}
	if !reflect.DeepEqual(want, got) {
		wj, _ := json.MarshalIndent(want, "", " ")
		gj, _ := json.MarshalIndent(got, "", " ")
		t.Fatalf("restored data differs from the original\nwant: %s\ngot:  %s", wj, gj)
	}
	if len(got.Items["dev"]) < 7 {
		t.Errorf("item history not carried over: %d versions in dev", len(got.Items["dev"]))
	}
	if _, err := b.st.GetItem("local-only", "LOCAL"); err == nil {
		t.Error("data that was only on the target survived the restore")
	}
	it, err := b.st.GetItem("dev", "DB_PASSWORD")
	if err != nil || it.Value != "rotated-secret-v3" || it.Version != 3 {
		t.Errorf("restored item = %+v, %v", it, err)
	}

	// Sessions are gone, the idle timeout of the backup applies, tokens now come from the backup.
	if _, ok := b.sessions.Get(sess.ID); ok {
		t.Error("session survived the restore")
	}
	if got := b.sessions.IdleTimeout(); got != 30*time.Minute {
		t.Errorf("idle timeout = %v, want 30m", got)
	}
	if w := b.do(oldToken, http.MethodGet, "/api/v1/ping", nil); w.Code != 401 {
		t.Errorf("target's old token still works: %d", w.Code)
	}
	if w := b.do(a.tokens["admin"], http.MethodGet, "/api/v1/ping", nil); w.Code != 200 {
		t.Errorf("token from the backup does not work on the target: %d", w.Code)
	}
	w := b.do(a.tokens["rw"], http.MethodGet, "/api/v1/workspaces/dev/items/DB_PASSWORD", nil)
	wantStatus(t, w, 200)

	// Audit trail: backup on A, restore on B, never a passphrase or value.
	if hasEvent(a.auditEvents(store.AuditFilter{}), "backup", "ok") == nil {
		t.Error("backup not audited on A")
	}
	for _, env := range []*testEnv{a, b} {
		scan := env.errLog.String()
		evs := env.auditEvents(store.AuditFilter{Limit: 100000})
		j, _ := json.Marshal(evs)
		scan += string(j)
		for _, s := range append([]string{bkPass}, env.secrets...) {
			if strings.Contains(scan, s) {
				t.Errorf("secret %q found in audit/log", s)
			}
		}
	}
}

func TestRestoreRejectsBadInput(t *testing.T) {
	a := newTestEnv(t)
	good := a.backupAs("admin", bkPass).body

	b := newTestEnv(t)
	before := b.dataDump()

	tamper := append([]byte(nil), good...)
	tamper[len(tamper)/2] ^= 0x01
	headerTamper := append([]byte(nil), good...)
	headerTamper[6] ^= 0x01 // inside the KDF parameters (AAD)

	validJSON := func(mod func(d *store.Dump)) []byte {
		d := a.dump()
		mod(d)
		raw, err := json.Marshal(d)
		if err != nil {
			t.Fatal(err)
		}
		return sealed(t, bkPass, raw, true)
	}

	cases := []struct {
		name string
		blob []byte
		pass string
		want string
	}{
		{"wrong passphrase", good, "not the passphrase", "wrong passphrase or corrupted backup"},
		{"truncated", good[:len(good)-20], bkPass, "wrong passphrase or corrupted backup"},
		{"tampered", tamper, bkPass, "wrong passphrase or corrupted backup"},
		{"tampered header", headerTamper, bkPass, "wrong passphrase or corrupted backup"},
		{"header only", good[:20], bkPass, "not an ep backup file"},
		{"empty-ish", []byte("x"), bkPass, "not an ep backup file"},
		{"plain text", []byte("KEY=value\nOTHER=1\n"), bkPass, "not an ep backup file"},
		{"json dump in clear", []byte(`{"format":1}`), bkPass, "not an ep backup file"},
		{"not gzip", sealed(t, bkPass, []byte("plain, not gzip"), false), bkPass, "the backup content is not valid"},
		{"not json", sealed(t, bkPass, []byte("not json at all"), true), bkPass, "the backup content is not valid"},
		{"bad format", validJSON(func(d *store.Dump) { d.Format = 99 }), bkPass, "unsupported backup format 99"},
		{"unknown workspace", validJSON(func(d *store.Dump) { d.Items["ghost"] = []store.Item{{Key: "A", Value: "b", Version: 1}} }), bkPass, "unknown workspace"},
		{"orphan token", validJSON(func(d *store.Dump) { d.Tokens[0].UserID = "nobody" }), bkPass, "unknown user"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			code, body := b.restoreAs("admin", c.blob, c.pass)
			if code != 400 {
				t.Fatalf("status = %d, want 400; %s", code, body)
			}
			if m := errMsg(body); !strings.Contains(m, c.want) {
				t.Errorf("message = %q, want it to contain %q", m, c.want)
			}
			if strings.Contains(body, c.pass) {
				t.Error("passphrase echoed")
			}
			if after := b.dataDump(); !reflect.DeepEqual(before, after) {
				t.Error("a failed restore changed data")
			}
		})
	}

	// Header and body are required.
	if code, body := b.restoreAs("admin", good, ""); code != 400 {
		t.Errorf("no passphrase header = %d %s", code, body)
	}
	if code, body := b.restoreAs("admin", nil, bkPass); code != 400 {
		t.Errorf("empty body = %d %s", code, body)
	}
	if strings.Contains(b.errLog.String(), bkPass) {
		t.Error("passphrase in the error log")
	}
	if hasEvent(b.auditEvents(store.AuditFilter{}), "restore", "error") == nil {
		t.Error("failed restore not audited")
	}
}

func TestRestoreZipBomb(t *testing.T) {
	old := maxRestoreDecompressed
	maxRestoreDecompressed = 1 << 20
	t.Cleanup(func() { maxRestoreDecompressed = old })

	e := newTestEnv(t)
	before := e.dataDump()
	// A few KiB of gzip that expands to 8 MiB of zeros.
	blob := sealed(t, bkPass, make([]byte, 8<<20), true)
	if len(blob) > 64<<10 {
		t.Fatalf("test blob is not small: %d", len(blob))
	}
	code, body := e.restoreAs("admin", blob, bkPass)
	if code != 400 || !strings.Contains(errMsg(body), "too large") {
		t.Fatalf("zip bomb = %d %s", code, body)
	}
	if after := e.dataDump(); !reflect.DeepEqual(before, after) {
		t.Error("zip bomb changed data")
	}
	// Just under the limit still gets past the size check (and then fails as JSON).
	blob = sealed(t, bkPass, make([]byte, 1<<20), true)
	code, body = e.restoreAs("admin", blob, bkPass)
	if code != 400 || !strings.Contains(errMsg(body), "not valid") {
		t.Fatalf("at-limit = %d %s", code, body)
	}
}

func TestRestoreBodyTooLarge(t *testing.T) {
	e := newTestEnv(t)
	code, body := e.restoreAs("admin", make([]byte, maxRestoreBody+1), bkPass)
	if code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d %s", code, body)
	}
}

func TestRestoreFromSameServerKeepsCaller(t *testing.T) {
	e := newTestEnv(t)
	blob := e.backupAs("admin", bkPass).body
	e.put("dev", store.Item{Key: "NEW_AFTER_BACKUP", Value: "added-later-value", Sensitive: true})
	code, _ := e.restoreAs("admin", blob, bkPass)
	if code != 204 {
		t.Fatalf("restore = %d", code)
	}
	if _, err := e.st.GetItem("dev", "NEW_AFTER_BACKUP"); err == nil {
		t.Error("item added after the backup survived the restore")
	}
	if w := e.as("admin", http.MethodGet, "/api/v1/workspaces/dev/items/DB_PASSWORD", nil); w.Code != 200 {
		t.Errorf("admin token after restore = %d", w.Code)
	}
}
