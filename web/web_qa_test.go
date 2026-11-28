package web

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kernelv5/envpin/internal/config"
	"github.com/kernelv5/envpin/internal/store"
	"github.com/kernelv5/envpin/internal/unlock"
)

// TestQAAuditDump is a QA helper for the real browser run (test/web/e2e.mjs). It is skipped
// unless ENVPIN_QA_DB (a COPY of envpin.db), ENVPIN_QA_KEYFILE and ENVPIN_QA_OUT are set.
// It opens the copy, decrypts the audit log and writes every event as JSON lines to OUT.
// It also fails when any audit event or the raw database copy contains one of the clear-text
// canary values listed in ENVPIN_QA_CANARIES (comma separated).
func TestQAAuditDump(t *testing.T) {
	db, key, out := os.Getenv("ENVPIN_QA_DB"), os.Getenv("ENVPIN_QA_KEYFILE"), os.Getenv("ENVPIN_QA_OUT")
	if db == "" || key == "" || out == "" {
		t.Skip("ENVPIN_QA_* not set")
	}
	cfg := config.DefaultServer()
	cfg.Storage.DataDir = filepath.Dir(db)
	cfg.Unlock.Mode = config.UnlockKeyfile
	cfg.Unlock.KeyFile = key
	st, err := store.Open(db)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := unlock.Unlock(st, &cfg, unlock.Options{}); err != nil {
		t.Fatal(err)
	}
	events, err := st.QueryAudit(store.AuditFilter{Limit: 100000})
	if err != nil {
		t.Fatal(err)
	}
	var sb strings.Builder
	for _, e := range events {
		b, _ := json.Marshal(e)
		sb.Write(b)
		sb.WriteByte('\n')
	}
	if err := os.WriteFile(out, []byte(sb.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(db)
	for _, c := range strings.Split(os.Getenv("ENVPIN_QA_CANARIES"), ",") {
		if c == "" {
			continue
		}
		if strings.Contains(sb.String(), c) {
			t.Errorf("audit log contains clear-text canary %q", c)
		}
		if strings.Contains(string(raw), c) {
			t.Errorf("database file contains clear-text canary %q", c)
		}
	}
}
