package cli

import (
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/kernelv5/envpin/internal/store"
	"github.com/kernelv5/envpin/internal/wire"
	"github.com/spf13/cobra"
)

const (
	t10Pass   = "s3cr3t-value-ABC123" // sensitive, 19 chars -> "s3cr********"
	t10Short  = "short-pw"            // sensitive, < 12 chars -> "********"
	t10Plain  = "debug-level-visible"
	t10Prompt = "prompted-secret-XYZ789"
)

func TestParseExpiry(t *testing.T) {
	tests := []struct {
		in      string
		want    string // RFC3339 UTC, "" = nil
		wantErr bool
	}{
		{"", "", false},
		{"  ", "", false},
		{"2027-01-31", "2027-02-01T00:00:00Z", false},
		{"2027-12-31", "2028-01-01T00:00:00Z", false},
		{"2028-02-28", "2028-02-29T00:00:00Z", false},
		{"2027-01-31T18:00:00Z", "2027-01-31T18:00:00Z", false},
		{"2027-01-31T18:00:00+02:00", "2027-01-31T16:00:00Z", false},
		{"31/01/2027", "", true},
		{"2027-13-01", "", true},
		{"tomorrow", "", true},
	}
	for _, tt := range tests {
		got, err := parseExpiry(tt.in)
		if (err != nil) != tt.wantErr {
			t.Errorf("parseExpiry(%q) err = %v, wantErr %v", tt.in, err, tt.wantErr)
			continue
		}
		if tt.want == "" {
			if got != nil {
				t.Errorf("parseExpiry(%q) = %v, want nil", tt.in, got)
			}
			continue
		}
		if got == nil || got.Format(time.RFC3339) != tt.want {
			t.Errorf("parseExpiry(%q) = %v, want %s", tt.in, got, tt.want)
		}
	}
}

func TestExpiryLabel(t *testing.T) {
	tests := []struct{ in, want string }{
		{"2027-02-01T00:00:00Z", "2027-01-31"}, // a plain date is stored as the next midnight
		{"2028-01-01T00:00:00Z", "2027-12-31"},
		{"2027-01-31T18:30:00Z", "2027-01-31 18:30Z"},
		{"2027-01-31T20:00:00+02:00", "2027-01-31 18:00Z"},
	}
	for _, tt := range tests {
		ts, err := time.Parse(time.RFC3339, tt.in)
		if err != nil {
			t.Fatal(err)
		}
		if got := expiryLabel(ts); got != tt.want {
			t.Errorf("expiryLabel(%s) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestItemDisplayValue(t *testing.T) {
	tests := []struct {
		name string
		it   wire.Item
		off  bool
		want string
	}{
		{"sensitive long", wire.Item{Value: t10Pass, Sensitive: true}, false, "s3cr********"},
		{"sensitive short", wire.Item{Value: t10Short, Sensitive: true}, false, "********"},
		{"sensitive 11 chars", wire.Item{Value: "12345678901", Sensitive: true}, false, "********"},
		{"sensitive 12 chars", wire.Item{Value: "123456789012", Sensitive: true}, false, "1234********"},
		{"plain", wire.Item{Value: t10Plain}, false, t10Plain},
		{"security off", wire.Item{Value: t10Pass, Sensitive: true}, true, t10Pass},
		{"already masked", wire.Item{Value: "s3cr********", Sensitive: true, Masked: true}, false, "s3cr********"},
	}
	for _, tt := range tests {
		if got := itemDisplayValue(tt.it, tt.off); got != tt.want {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
	}
}

func TestValidateSecretKey(t *testing.T) {
	for _, k := range []string{"DB_PASSWORD", "_x", "a1", "Key"} {
		if err := validateSecretKey(k); err != nil {
			t.Errorf("%q rejected: %v", k, err)
		}
	}
	for _, k := range []string{"", "1ABC", "A-B", "A B", "A.B", "ключ", strings.Repeat("A", 257)} {
		if err := validateSecretKey(k); err == nil {
			t.Errorf("%q accepted", k)
		}
	}
}

func TestOneLine(t *testing.T) {
	tests := []struct {
		in   string
		max  int
		want string
	}{
		{"abc", 10, "abc"},
		{"abcdef", 3, "abc…"},
		{"first\nsecond", 20, "first…"},
		{"a\tb", 20, "a b"},
		{"line\r\nnext", 20, "line…"},
		{"ключ-ключ", 4, "ключ…"},
	}
	for _, tt := range tests {
		if got := oneLine(tt.in, tt.max); got != tt.want {
			t.Errorf("oneLine(%q,%d) = %q, want %q", tt.in, tt.max, got, tt.want)
		}
	}
}

func TestSecretsSetCreateAndUpdate(t *testing.T) {
	e := newT10Env(t)

	out, errs := t10Must(t, "", "secrets", "set", "DB_PASSWORD", t10Pass, "--tag", "backend", "--tag", "prod", "--desc", "Main Postgres")
	if want := `Created secret "DB_PASSWORD" (version 1) in workspace "dev".` + "\n"; out != want {
		t.Errorf("create output = %q, want %q", out, want)
	}
	t10NoLeak(t, "set", []string{t10Pass}, out, errs)
	it := e.item("DB_PASSWORD")
	if it.Value != t10Pass || !it.Sensitive || it.Type != "secret" || strings.Join(it.Tags, ",") != "backend,prod" || it.Description != "Main Postgres" {
		t.Errorf("stored item = %+v", it)
	}

	out, _ = t10Must(t, "", "secrets", "set", "DB_PASSWORD", "another-secret-value-1")
	if want := `Updated secret "DB_PASSWORD" (version 2) in workspace "dev".` + "\n"; out != want {
		t.Errorf("update output = %q, want %q", out, want)
	}
	// A value-only update keeps tags and description.
	it = e.item("DB_PASSWORD")
	if it.Value != "another-secret-value-1" || strings.Join(it.Tags, ",") != "backend,prod" || it.Description != "Main Postgres" || !it.Sensitive {
		t.Errorf("value-only update lost metadata: %+v", it)
	}
}

func TestSecretsSetKeepsAndReplacesMetadata(t *testing.T) {
	e := newT10Env(t)
	t10Must(t, "", "secrets", "set", "LOG_LEVEL", "debug", "--plain", "--tag", "backend", "--desc", "verbosity", "--expires", "2099-01-31")
	it := e.item("LOG_LEVEL")
	if it.Sensitive {
		t.Fatal("--plain should store sensitive=false")
	}
	if it.ExpiresAt == nil || it.ExpiresAt.Format(time.RFC3339) != "2099-02-01T00:00:00Z" {
		t.Fatalf("expires_at = %v, want 2099-02-01T00:00:00Z (end of the given date)", it.ExpiresAt)
	}

	// Value-only update keeps tags, description, expiry AND the plain flag.
	t10Must(t, "", "secrets", "set", "LOG_LEVEL", "info")
	it = e.item("LOG_LEVEL")
	if it.Value != "info" || it.Sensitive || it.ExpiresAt == nil || it.Description != "verbosity" || strings.Join(it.Tags, ",") != "backend" {
		t.Errorf("value-only update changed metadata: %+v", it)
	}

	// Explicit flags replace. --tag replaces all tags.
	t10Must(t, "", "secrets", "set", "LOG_LEVEL", "warn", "--tag", "ops", "--desc", "", "--expires", "", "--plain=false")
	it = e.item("LOG_LEVEL")
	if it.Value != "warn" || !it.Sensitive || it.ExpiresAt != nil || it.Description != "" || strings.Join(it.Tags, ",") != "ops" {
		t.Errorf("explicit flags not applied: %+v", it)
	}
}

func TestSecretsSetPrompt(t *testing.T) {
	e := newT10Env(t)
	out, errs := t10Must(t, t10Prompt+"\n", "secrets", "set", "API_KEY")
	if e.item("API_KEY").Value != t10Prompt {
		t.Errorf("prompted value not stored")
	}
	t10NoLeak(t, "prompt", []string{t10Prompt}, out, errs)
	if !strings.Contains(errs, "Value for API_KEY") {
		t.Errorf("prompt text should go to stderr, got %q", errs)
	}
	if strings.Contains(out, "Value for") {
		t.Errorf("prompt leaked to stdout: %q", out)
	}
}

func TestSecretsSetErrors(t *testing.T) {
	e := newT10Env(t)
	e.seed(store.Item{Key: "A_NOTE_TITLE", Type: store.TypeNote, Value: "body of the note", Sensitive: true})
	tests := []struct {
		name    string
		stdin   string
		args    []string
		wantErr string
	}{
		{"bad key", "", []string{"secrets", "set", "1BAD", "v"}, "invalid secret key"},
		{"dash in key", "", []string{"secrets", "set", "MY-KEY", "v"}, "invalid secret key"},
		{"bad expires", "", []string{"secrets", "set", "K", "v", "--expires", "soon"}, "invalid --expires"},
		{"empty prompt", "\n", []string{"secrets", "set", "K"}, "empty"},
		{"no input at all", "", []string{"secrets", "set", "K"}, "no input"},
		{"empty arg", "", []string{"secrets", "set", "K", ""}, "empty"},
		{"bad tag", "", []string{"secrets", "set", "K", "v", "--tag", "Bad Tag"}, "tag"},
		{"key is a note", "", []string{"secrets", "set", "A_NOTE_TITLE", "v"}, "already exists as a note"},
		{"too many args", "", []string{"secrets", "set", "K", "v", "x"}, "accepts between"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, _, msg := t10Fail(t, tt.stdin, tt.args...)
			if !strings.Contains(msg, tt.wantErr) {
				t.Errorf("error = %q, want it to contain %q", msg, tt.wantErr)
			}
		})
	}
	for _, k := range []string{"1BAD", "MY-KEY", "K"} {
		if e.hasItem(k) {
			t.Errorf("%q was created by a failing command", k)
		}
	}
	if e.item("A_NOTE_TITLE").Value != "body of the note" {
		t.Error("note body changed")
	}
}

func TestSecretsSetPermissionErrors(t *testing.T) {
	e := newT10Env(t)
	e.seed(store.Item{Key: "K", Value: "v-original-123456", Sensitive: true})

	e.login(e.readOnly)
	_, _, msg := t10Fail(t, "", "secrets", "set", "K", "v-hacked")
	if !strings.Contains(msg, "read-only") {
		t.Errorf("read-only token error = %q", msg)
	}
	if e.item("K").Value != "v-original-123456" {
		t.Error("read-only token changed a value")
	}

	e.login(e.runOnly)
	_, _, msg = t10Fail(t, "", "secrets", "set", "K", "v-hacked")
	if !strings.Contains(msg, "run-only") || !strings.Contains(msg, "ep run") {
		t.Errorf("run-only error = %q", msg)
	}
}

func TestSecretsSetJSONDoesNotEchoValue(t *testing.T) {
	e := newT10Env(t)
	out, errs := t10Must(t, "", "secrets", "set", "DB_PASSWORD", t10Pass, "--json")
	t10NoLeak(t, "set --json", []string{t10Pass, "s3cr"}, out, errs)
	var it wire.Item
	t10JSON(t, out, &it)
	if it.Key != "DB_PASSWORD" || it.Version != 1 || it.Value != "********" {
		t.Errorf("json = %+v", it)
	}
	_ = e
}

func TestSecretsSetWorkspaceFlag(t *testing.T) {
	e := newT10Env(t)
	if err := e.st.CreateWorkspace("other"); err != nil {
		t.Fatal(err)
	}
	out, _ := t10Must(t, "", "secrets", "set", "K", "value-in-other-ws", "--workspace", "other")
	if !strings.Contains(out, `workspace "other"`) {
		t.Errorf("output = %q", out)
	}
	if e.hasItem("K") {
		t.Error("item landed in dev instead of other")
	}
	if _, err := e.st.GetItem("other", "K"); err != nil {
		t.Error(err)
	}
	_, _, msg := t10Fail(t, "", "secrets", "set", "K", "v", "--workspace", "nope")
	if !strings.Contains(msg, "not found") {
		t.Errorf("missing workspace error = %q", msg)
	}
}

func TestSecretsGetMasking(t *testing.T) {
	e := newT10Env(t)
	e.seed(store.Item{Key: "DB_PASSWORD", Value: t10Pass, Sensitive: true})
	e.seed(store.Item{Key: "SHORT", Value: t10Short, Sensitive: true})
	e.seed(store.Item{Key: "LOG_LEVEL", Value: t10Plain, Sensitive: false})

	tests := []struct{ key, want string }{
		{"DB_PASSWORD", "s3cr********"},
		{"SHORT", "********"},
		{"LOG_LEVEL", t10Plain},
	}
	for _, tt := range tests {
		out, errs := t10Must(t, "", "secrets", "get", tt.key)
		if out != tt.want+"\n" {
			t.Errorf("get %s = %q, want %q", tt.key, out, tt.want)
		}
		if tt.key != "LOG_LEVEL" {
			t10NoLeak(t, "get "+tt.key, []string{t10Pass, t10Short}, out, errs)
		}
	}

	// The clear value of a sensitive item must never even be requested while security is on.
	for _, r := range e.seen() {
		if strings.HasPrefix(r, "GET /api/v1/workspaces/dev/items/") {
			q := r[strings.Index(r, "?"):]
			if !strings.Contains(q, "mask=true") || strings.Contains(q, "reveal") {
				t.Errorf("request %q asked for clear text while security is on", r)
			}
		}
	}

	// JSON is masked too.
	out, _ := t10Must(t, "", "secrets", "get", "DB_PASSWORD", "--json")
	t10NoLeak(t, "get --json", []string{t10Pass}, out)
	var it wire.Item
	t10JSON(t, out, &it)
	if it.Value != "s3cr********" || !it.Masked {
		t.Errorf("json item = %+v", it)
	}
}

func TestSecretsGetSecurityOff(t *testing.T) {
	e := newT10Env(t)
	e.seed(store.Item{Key: "DB_PASSWORD", Value: t10Pass, Sensitive: true})
	t.Setenv("ENVPIN_SECURITY", "off")
	out, _ := t10Must(t, "", "secrets", "get", "DB_PASSWORD")
	if out != t10Pass+"\n" {
		t.Errorf("security off: got %q, want clear value", out)
	}
	out, _ = t10Must(t, "", "secrets", "get", "DB_PASSWORD", "--json")
	var it wire.Item
	t10JSON(t, out, &it)
	if it.Value != t10Pass {
		t.Errorf("security off json value = %q", it.Value)
	}
	// Any case works, other values do not turn masking off.
	t.Setenv("ENVPIN_SECURITY", "OFF")
	if out, _ = t10Must(t, "", "secrets", "get", "DB_PASSWORD"); out != t10Pass+"\n" {
		t.Errorf("ENVPIN_SECURITY=OFF: %q", out)
	}
	t.Setenv("ENVPIN_SECURITY", "on")
	if out, _ = t10Must(t, "", "secrets", "get", "DB_PASSWORD"); strings.Contains(out, t10Pass) {
		t.Errorf("ENVPIN_SECURITY=on revealed the value: %q", out)
	}
}

func TestSecretsGetErrorsAndExpiry(t *testing.T) {
	e := newT10Env(t)
	past := time.Now().Add(-48 * time.Hour)
	e.seed(store.Item{Key: "OLD_KEY", Value: t10Pass, Sensitive: true, ExpiresAt: &past})
	e.seed(store.Item{Key: "DB_PASSWORD", Value: t10Pass, Sensitive: true})

	out, errs := t10Must(t, "", "secrets", "get", "OLD_KEY")
	if out != "s3cr********\n" {
		t.Errorf("expired item still prints its masked value, got %q", out)
	}
	if !strings.Contains(errs, "OLD_KEY") || !strings.Contains(errs, "expired") {
		t.Errorf("expected an expiry warning on stderr, got %q", errs)
	}
	if _, errs = t10Must(t, "", "secrets", "get", "DB_PASSWORD"); errs != "" {
		t.Errorf("unexpected stderr for a valid item: %q", errs)
	}

	_, _, msg := t10Fail(t, "", "secrets", "get", "MISSING")
	if !strings.Contains(msg, "not found") {
		t.Errorf("missing key error = %q", msg)
	}

	e.login(e.runOnly)
	for _, off := range []string{"", "off"} {
		t.Setenv("ENVPIN_SECURITY", off)
		out, errs, msg = t10Fail(t, "", "secrets", "get", "DB_PASSWORD")
		if want := "this token is run-only: values are never returned; use `ep run`"; msg != want {
			t.Errorf("run-only (security %q) error = %q, want %q", off, msg, want)
		}
		t10NoLeak(t, "run-only get", []string{t10Pass}, out, errs, msg)
	}

	// Not logged in.
	e.login("")
	_, _, msg = t10Fail(t, "", "secrets", "get", "DB_PASSWORD")
	if !strings.Contains(msg, "ep login") {
		t.Errorf("not-logged-in error = %q", msg)
	}
}

func TestSecretsDelete(t *testing.T) {
	e := newT10Env(t)
	for _, k := range []string{"A", "B", "C", "D"} {
		e.seed(store.Item{Key: k, Value: "value-" + k + "-123456", Sensitive: true})
	}

	_, _, msg := t10Fail(t, "n\n", "secrets", "delete", "A")
	if !strings.Contains(msg, "aborted") || !e.hasItem("A") {
		t.Errorf("answering n must keep the item (err %q)", msg)
	}
	_, _, msg = t10Fail(t, "\n", "secrets", "delete", "A")
	if !e.hasItem("A") {
		t.Errorf("empty answer must default to no (err %q)", msg)
	}
	_, _, msg = t10Fail(t, "", "secrets", "delete", "A")
	if !e.hasItem("A") || !strings.Contains(msg, "--yes") {
		t.Errorf("closed stdin must not delete and should mention --yes (err %q)", msg)
	}

	out, errs := t10Must(t, "y\n", "secrets", "delete", "A")
	if e.hasItem("A") {
		t.Error("answering y did not delete")
	}
	if want := `Deleted "A" from workspace "dev".` + "\n"; out != want {
		t.Errorf("output = %q, want %q", out, want)
	}
	if !strings.Contains(errs, "[y/N]") {
		t.Errorf("prompt should show [y/N] on stderr, got %q", errs)
	}
	t10Must(t, "", "secrets", "delete", "B", "--yes")
	if e.hasItem("B") {
		t.Error("--yes did not delete")
	}
	out, _ = t10Must(t, "", "secrets", "delete", "C", "-y", "--json")
	var res map[string]any
	t10JSON(t, out, &res)
	if res["deleted"] != true || res["key"] != "C" {
		t.Errorf("json = %v", res)
	}
	_, _, msg = t10Fail(t, "", "secrets", "delete", "NOPE", "--yes")
	if !strings.Contains(msg, "not found") {
		t.Errorf("error = %q", msg)
	}
	if !e.hasItem("D") {
		t.Error("D should be untouched")
	}
}

func TestSecretsHistoryAndRollback(t *testing.T) {
	e := newT10Env(t)
	vals := []string{"first-value-aaaaaa", "second-value-bbbbb", "third-value-cccccc"}
	for _, v := range vals {
		t10Must(t, "", "secrets", "set", "DB_PASSWORD", v)
	}

	out, errs := t10Must(t, "", "secrets", "history", "DB_PASSWORD")
	t10NoLeak(t, "history", vals, out, errs)
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) != 4 {
		t.Fatalf("history has %d lines, want header + 3:\n%s", len(lines), out)
	}
	if got := strings.Fields(lines[0]); strings.Join(got, " ") != "VERSION UPDATED BY VALUE" {
		t.Errorf("header = %q", lines[0])
	}
	// newest first, values masked, BY filled
	for i, wantV := range []string{"3", "2", "1"} {
		f := strings.Fields(lines[i+1])
		if f[0] != wantV {
			t.Errorf("row %d version = %s, want %s", i, f[0], wantV)
		}
		if !strings.HasSuffix(lines[i+1], vals[2-i][:4]+"********") {
			t.Errorf("row %d not masked: %q", i, lines[i+1])
		}
		if !strings.Contains(lines[i+1], "admin") {
			t.Errorf("row %d lacks the user: %q", i, lines[i+1])
		}
	}

	// JSON: masked values.
	jout, _ := t10Must(t, "", "secrets", "history", "DB_PASSWORD", "--json")
	t10NoLeak(t, "history --json", vals, jout)
	var vs wire.Versions
	t10JSON(t, jout, &vs)
	if len(vs.Versions) != 3 || vs.Versions[0].Version != 3 {
		t.Errorf("json versions = %+v", vs.Versions)
	}

	// Security off shows the clear history.
	t.Setenv("ENVPIN_SECURITY", "off")
	out, _ = t10Must(t, "", "secrets", "history", "DB_PASSWORD")
	for _, v := range vals {
		if !strings.Contains(out, v) {
			t.Errorf("security off: %q missing from history:\n%s", v, out)
		}
	}
	t.Setenv("ENVPIN_SECURITY", "")

	// Rollback.
	out, errs = t10Must(t, "", "secrets", "rollback", "DB_PASSWORD", "--version", "1")
	if want := `Rolled back "DB_PASSWORD" to version 1 (now version 4) in workspace "dev".` + "\n"; out != want {
		t.Errorf("rollback output = %q, want %q", out, want)
	}
	t10NoLeak(t, "rollback", vals, out, errs)
	if it := e.item("DB_PASSWORD"); it.Value != vals[0] || it.Version != 4 {
		t.Errorf("after rollback: value %q version %d", it.Value, it.Version)
	}
	jout, _ = t10Must(t, "", "secrets", "rollback", "DB_PASSWORD", "--version", "2", "--json")
	t10NoLeak(t, "rollback --json", vals, jout)

	for _, args := range [][]string{
		{"secrets", "rollback", "DB_PASSWORD"},
		{"secrets", "rollback", "DB_PASSWORD", "--version", "0"},
		{"secrets", "rollback", "DB_PASSWORD", "--version", "99"},
		{"secrets", "rollback", "NOPE", "--version", "1"},
	} {
		if _, _, msg := t10Fail(t, "", args...); msg == "" {
			t.Errorf("%v: empty error", args)
		}
	}
}

func TestSecretsSubcommandRegistryIsUsed(t *testing.T) {
	old := secretsSubRegistry
	t.Cleanup(func() { secretsSubRegistry = old })
	registerSecretsSub(func() *cobra.Command { return &cobra.Command{Use: "t11probe", Run: func(*cobra.Command, []string) {}} })
	root := NewRootCmd()
	secrets, _, err := root.Find([]string{"secrets", "t11probe"})
	if err != nil || secrets.Name() != "t11probe" {
		t.Fatalf("secrets subcommand from registry not attached: %v", err)
	}
	for _, name := range []string{"set", "get", "delete", "history", "rollback"} {
		if c, _, err := root.Find([]string{"secrets", name}); err != nil || c.Name() != name {
			t.Errorf("secrets %s missing", name)
		}
	}
}

func TestShowItemsTable(t *testing.T) {
	e := newT10Env(t)
	past := time.Now().Add(-48 * time.Hour)
	future := time.Date(2099, 2, 1, 0, 0, 0, 0, time.UTC)
	e.seed(store.Item{Key: "DB_PASSWORD", Value: t10Pass, Sensitive: true, Tags: []string{"backend", "postgres"}})
	e.seed(store.Item{Key: "DB_HOST", Value: "db.internal", Sensitive: false, Tags: []string{"backend", "postgres"}})
	e.seed(store.Item{Key: "API_KEY", Value: "sk-live-abcdef123456", Sensitive: true, Tags: []string{"backend"}})
	e.seed(store.Item{Key: "OLD_KEY", Value: "old-secret-value-1234", Sensitive: true, ExpiresAt: &past})
	e.seed(store.Item{Key: "SOON_KEY", Value: "soon-secret-value-123", Sensitive: true, ExpiresAt: &future})
	e.seed(store.Item{Key: "Runbook", Type: store.TypeNote, Value: "# Prod runbook\nsecond line SECRETBODY", Sensitive: true, Tags: []string{"ops"}})

	out, errs := t10Must(t, "", "show")
	t10NoLeak(t, "show", []string{t10Pass, "sk-live-abcdef123456", "old-secret-value-1234", "SECRETBODY", "second line"}, out, errs)

	rows := map[string][]string{}
	var header []string
	for i, l := range strings.Split(strings.TrimSpace(out), "\n") {
		f := strings.Fields(l)
		if i == 0 {
			header = f
			continue
		}
		rows[f[0]] = f
	}
	if strings.Join(header, " ") != "KEY VALUE TYPE TAGS EXPIRES" {
		t.Errorf("header = %v", header)
	}
	check := func(key string, want ...string) {
		t.Helper()
		got := rows[key]
		if strings.Join(got, " ") != strings.Join(want, " ") {
			t.Errorf("%s row = %v, want %v", key, got, want)
		}
	}
	check("DB_PASSWORD", "DB_PASSWORD", "s3cr********", "secret", "backend,postgres", "-")
	check("DB_HOST", "DB_HOST", "db.internal", "secret", "backend,postgres", "-")
	check("API_KEY", "API_KEY", "sk-l********", "secret", "backend", "-")
	check("SOON_KEY", "SOON_KEY", "soon********", "secret", "-", "2099-01-31")
	check("OLD_KEY", "OLD_KEY", "old-********", "secret", "-", expiryLabel(past), "(expired)")
	if f := rows["Runbook"]; len(f) < 4 {
		t.Errorf("note row = %v", f)
	}

	// Always requested masked while security is on.
	for _, r := range e.seen() {
		if strings.Contains(r, "/items") && !strings.Contains(r, "mask=true") {
			t.Errorf("request %q was not masked", r)
		}
	}
}

func TestShowItemsNotesFirstLine(t *testing.T) {
	e := newT10Env(t)
	e.seed(store.Item{Key: "Plain note", Type: store.TypeNote, Value: "# Public heading, long enough to be cut off somewhere\nbody", Sensitive: false})
	e.seed(store.Item{Key: "Private note", Type: store.TypeNote, Value: "# Hidden heading\nbody text", Sensitive: true})
	out, _ := t10Must(t, "", "show", "--type", "note")
	if !strings.Contains(out, "# Public heading, long enough to be cut …") {
		t.Errorf("non-sensitive note should show a truncated first line:\n%s", out)
	}
	if strings.Contains(out, "body") {
		t.Errorf("only the first line may be shown:\n%s", out)
	}
	if strings.Contains(out, "Hidden heading") || !strings.Contains(out, "# Hi********") {
		t.Errorf("sensitive note must be masked:\n%s", out)
	}
	for _, l := range strings.Split(strings.TrimSpace(out), "\n")[1:] {
		if !strings.Contains(l, "note") {
			t.Errorf("TYPE column should say note: %q", l)
		}
	}
}

func TestShowItemsFilters(t *testing.T) {
	e := newT10Env(t)
	e.seed(store.Item{Key: "A_SECRET", Value: "value-a-123456789", Sensitive: true, Tags: []string{"backend", "frontend", "visible"}, Description: "payment gateway"})
	e.seed(store.Item{Key: "B_SECRET", Value: "value-b-123456789", Sensitive: true, Tags: []string{"backend", "visible"}})
	e.seed(store.Item{Key: "C_SECRET", Value: "value-c-123456789", Sensitive: true, Tags: []string{"frontend"}})
	e.seed(store.Item{Key: "Notes B", Type: store.TypeNote, Value: "note body 123456", Sensitive: true, Tags: []string{"backend"}})

	keys := func(args ...string) string {
		t.Helper()
		out, _ := t10Must(t, "", append([]string{"show", "--json"}, args...)...)
		var l wire.ItemList
		t10JSON(t, out, &l)
		var ks []string
		for _, it := range l.Items {
			ks = append(ks, it.Key)
		}
		if l.Count != len(ks) {
			t.Errorf("count %d != %d items", l.Count, len(ks))
		}
		return strings.Join(ks, ",")
	}
	tests := []struct {
		args []string
		want string
	}{
		{nil, "A_SECRET,B_SECRET,C_SECRET,Notes B"},
		{[]string{"--type", "secret"}, "A_SECRET,B_SECRET,C_SECRET"},
		{[]string{"--type", "note"}, "Notes B"},
		{[]string{"--tag", "backend", "--tag", "frontend", "--tag", "visible"}, "A_SECRET"}, // AND
		{[]string{"--tag", "backend", "--tag", "visible"}, "A_SECRET,B_SECRET"},
		{[]string{"--type", "note", "--tag", "backend"}, "Notes B"},
		{[]string{"--search", "payment"}, "A_SECRET"},
		{[]string{"--search", "value-a"}, ""}, // values are never searched
		{[]string{"--tag", "nope"}, ""},
	}
	for _, tt := range tests {
		if got := keys(tt.args...); got != tt.want {
			t.Errorf("show %v = %q, want %q", tt.args, got, tt.want)
		}
	}

	_, _, msg := t10Fail(t, "", "show", "--type", "bogus")
	if !strings.Contains(msg, "invalid --type") {
		t.Errorf("error = %q", msg)
	}
	out, _ := t10Must(t, "", "show", "--tag", "nope")
	if !strings.Contains(out, "No items") {
		t.Errorf("empty result message = %q", out)
	}
}

func TestShowItemsJSONAndSecurityOff(t *testing.T) {
	e := newT10Env(t)
	e.seed(store.Item{Key: "DB_PASSWORD", Value: t10Pass, Sensitive: true})
	e.seed(store.Item{Key: "LOG_LEVEL", Value: t10Plain, Sensitive: false})

	out, errs := t10Must(t, "", "show", "--json")
	t10NoLeak(t, "show --json", []string{t10Pass}, out, errs)
	var l wire.ItemList
	t10JSON(t, out, &l)
	if l.Workspace != "dev" || l.Count != 2 || len(l.Items) != 2 {
		t.Fatalf("list = %+v", l)
	}
	for _, it := range l.Items {
		if it.Key == "DB_PASSWORD" && (it.Value != "s3cr********" || !it.Masked) {
			t.Errorf("DB_PASSWORD json = %+v", it)
		}
		if it.Key == "LOG_LEVEL" && it.Value != t10Plain {
			t.Errorf("LOG_LEVEL json = %+v", it)
		}
	}

	t.Setenv("ENVPIN_SECURITY", "off")
	e.resetRequests()
	out, _ = t10Must(t, "", "show")
	if !strings.Contains(out, t10Pass) || !strings.Contains(out, t10Plain) {
		t.Errorf("security off: show should print clear text:\n%s", out)
	}
	for _, r := range e.seen() {
		if strings.Contains(r, "mask=true") {
			t.Errorf("security off should not request masked values: %q", r)
		}
	}
}

func TestShowItemsRunOnlyAndWorkspaceFlag(t *testing.T) {
	e := newT10Env(t)
	e.seed(store.Item{Key: "DB_PASSWORD", Value: t10Pass, Sensitive: true})
	e.login(e.runOnly)
	out, errs, msg := t10Fail(t, "", "show")
	if !strings.Contains(msg, "run-only") {
		t.Errorf("error = %q", msg)
	}
	t10NoLeak(t, "run-only show", []string{t10Pass}, out, errs, msg)

	e.login(e.admin)
	out, _ = t10Must(t, "", "show", "--workspace", "default")
	if strings.Contains(out, "DB_PASSWORD") {
		t.Errorf("--workspace default should not list dev items:\n%s", out)
	}
}

func TestGenerate(t *testing.T) {
	e := newT10Env(t)
	e.login("") // generate without --save needs no login

	out, _ := t10Must(t, "", "generate")
	pw := strings.TrimSpace(out)
	if len(pw) != 32 || strings.ContainsAny(pw, "!@#$%^&*()-_=+[]{};:,.<>?/~") {
		t.Errorf("default password = %q", pw)
	}
	out, _ = t10Must(t, "", "generate", "--length", "64", "--symbols")
	pw = strings.TrimSpace(out)
	if len(pw) != 64 || !strings.ContainsAny(pw, "!@#$%^&*()-_=+[]{};:,.<>?/~") {
		t.Errorf("--symbols password = %q", pw)
	}
	out, _ = t10Must(t, "", "generate", "--json")
	var j map[string]string
	t10JSON(t, out, &j)
	if len(j["password"]) != 32 {
		t.Errorf("json = %v", j)
	}
	a, _ := t10Must(t, "", "generate")
	b, _ := t10Must(t, "", "generate")
	if a == b {
		t.Error("two generated passwords are identical")
	}
	for _, n := range []string{"7", "129", "0", "-5"} {
		if _, _, msg := t10Fail(t, "", "generate", "--length", n); !strings.Contains(msg, "between 8 and 128") {
			t.Errorf("--length %s error = %q", n, msg)
		}
	}
	for _, n := range []string{"8", "128"} {
		out, _ = t10Must(t, "", "generate", "--length", n)
		if len(strings.TrimSpace(out)) != mustAtoi(t, n) {
			t.Errorf("--length %s gave %d chars", n, len(strings.TrimSpace(out)))
		}
	}
	if len(e.seen()) != 0 {
		t.Errorf("generate without --save talked to the server: %v", e.seen())
	}
}

func mustAtoi(t *testing.T, s string) int {
	t.Helper()
	n, err := strconv.Atoi(s)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func TestGenerateSave(t *testing.T) {
	e := newT10Env(t)
	e.seed(store.Item{Key: "DB_PASSWORD", Value: "old-password-value-1", Sensitive: true, Tags: []string{"backend"}, Description: "Main"})

	out, errs := t10Must(t, "", "generate", "--length", "40", "--symbols", "--save", "DB_PASSWORD")
	if want := `Saved generated secret "DB_PASSWORD" (version 2) in workspace "dev".` + "\n"; out != want {
		t.Errorf("output = %q, want %q", out, want)
	}
	it := e.item("DB_PASSWORD")
	if len(it.Value) != 40 || it.Value == "old-password-value-1" {
		t.Errorf("stored value = %q", it.Value)
	}
	if strings.Join(it.Tags, ",") != "backend" || it.Description != "Main" || !it.Sensitive {
		t.Errorf("--save lost metadata: %+v", it)
	}
	t10NoLeak(t, "generate --save", []string{it.Value}, out, errs)

	out, errs = t10Must(t, "", "generate", "--save", "NEW_KEY", "--json")
	it = e.item("NEW_KEY")
	t10NoLeak(t, "generate --save --json", []string{it.Value}, out, errs)
	if len(it.Value) != 32 {
		t.Errorf("new key value length = %d", len(it.Value))
	}

	if _, _, msg := t10Fail(t, "", "generate", "--save", "bad-key"); !strings.Contains(msg, "invalid secret key") {
		t.Errorf("error = %q", msg)
	}
	e.seed(store.Item{Key: "Some note", Type: store.TypeNote, Value: "body of note 123", Sensitive: true})
	e.seed(store.Item{Key: "NOTE_KEY", Type: store.TypeNote, Value: "body of note 123", Sensitive: true})
	if _, _, msg := t10Fail(t, "", "generate", "--save", "NOTE_KEY"); !strings.Contains(msg, "already exists as a note") {
		t.Errorf("error = %q", msg)
	}
	if e.item("NOTE_KEY").Value != "body of note 123" {
		t.Error("generate --save overwrote a note")
	}
	if _, _, msg := t10Fail(t, "", "generate", "--length", "3", "--save", "ZZ"); e.hasItem("ZZ") || msg == "" {
		t.Error("invalid length must not save anything")
	}
}
