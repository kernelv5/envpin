package api

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/kernelv5/envpin/internal/auth"
	"github.com/kernelv5/envpin/internal/crypto"
	"github.com/kernelv5/envpin/internal/store"
	"github.com/kernelv5/envpin/internal/wire"
)

// Backup and restore (SPEC 6, 7, 10).
//
//	POST /api/v1/backup   admin only. Body {"passphrase": "..."} (8 to 1024 characters, no leading/trailing space or control characters).
//	                      Reply: application/octet-stream, the encrypted backup file (.etb).
//	POST /api/v1/restore  admin only. Body: the raw backup file. The passphrase travels in the
//	                      X-Backup-Passphrase header. Replaces ALL data (workspaces, items and
//	                      their history, users, tokens, settings, audit log) with the backup's.
//	                      Web sessions are cleared. Reply: 204.
//
// File format: JSON of store.Dump, gzip-compressed, then crypto.SealWithPassphrase
// (Argon2id + AES-256-GCM). The file contains no clear text.
//
// The restore body is capped at 64 MiB (the global server request limit), the
// decompressed backup at 1 GiB (zip-bomb protection).
//
// Users and tokens are replaced too: the caller's own token stops working unless it also
// exists in the backup.

const (
	// MinBackupPassphrase is the shortest accepted backup passphrase, in characters.
	MinBackupPassphrase = 8
	// MaxBackupPassphrase is the longest accepted backup passphrase, in characters.
	MaxBackupPassphrase = 1024
	// maxRestoreBody mirrors the global server request cap (server.MaxBodyBytes).
	maxRestoreBody = 64 << 20
	// BackupPassphraseHeader carries the passphrase of POST /restore.
	BackupPassphraseHeader = "X-Backup-Passphrase"
)

// maxRestoreDecompressed bounds the gunzipped backup (a variable so tests can lower it).
var maxRestoreDecompressed int64 = 1 << 30

func init() {
	registerRoutes(func(a *API, mux *http.ServeMux) {
		mux.HandleFunc("POST "+apiPrefix+"backup", a.withAuth(a.backup))
		mux.HandleFunc("POST "+apiPrefix+"restore", a.withAuth(a.restore))
	})
}

func (a *API) backup(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	const action = "backup"
	if !a.requireAdmin(w, r, p, action) {
		return
	}
	var in wire.Backup
	if err := decodeJSON(w, r, &in, maxJSONBody); err != nil {
		a.failed(w, r, p, action, "", "", err)
		return
	}
	pass := []byte(in.Passphrase)
	defer crypto.Wipe(pass)
	if utf8.RuneCountInString(in.Passphrase) < MinBackupPassphrase {
		a.failed(w, r, p, action, "", "", errBad("the backup passphrase must be at least %d characters", MinBackupPassphrase))
		return
	}
	if utf8.RuneCountInString(in.Passphrase) > MaxBackupPassphrase {
		a.failed(w, r, p, action, "", "", errBad("the backup passphrase must be at most %d characters", MaxBackupPassphrase))
		return
	}
	// The restore passphrase travels in an HTTP header, which trims surrounding blanks and
	// cannot carry control characters: refuse what could not be restored.
	if strings.TrimSpace(in.Passphrase) != in.Passphrase || strings.IndexFunc(in.Passphrase, unicode.IsControl) >= 0 {
		a.failed(w, r, p, action, "", "", errBad("the backup passphrase must not start or end with a space or contain control characters"))
		return
	}
	d, err := a.Store.Dump()
	if err != nil {
		a.failed(w, r, p, action, "", "", err)
		return
	}
	blob, err := sealDump(d, pass)
	if err != nil {
		a.failed(w, r, p, action, "", "", err)
		return
	}
	a.ok(r, p, action, "", "", fmt.Sprintf("bytes=%d workspaces=%d users=%d tokens=%d", len(blob), len(d.Workspaces), len(d.Users), len(d.Tokens)))

	h := w.Header()
	h.Set("Content-Type", "application/octet-stream")
	h.Set("Content-Disposition", fmt.Sprintf(`attachment; filename="envpin-backup-%s.etb"`, d.CreatedAt.UTC().Format("20060102T150405Z")))
	h.Set("Content-Length", fmt.Sprint(len(blob)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(blob)
}

// sealDump encodes, compresses and encrypts d. The intermediate buffers are wiped.
func sealDump(d *store.Dump, pass []byte) ([]byte, error) {
	raw, err := json.Marshal(d)
	if err != nil {
		return nil, err
	}
	defer crypto.Wipe(raw)
	var gz bytes.Buffer
	zw := gzip.NewWriter(&gz)
	if _, err := zw.Write(raw); err != nil {
		return nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	defer crypto.Wipe(gz.Bytes())
	return crypto.SealWithPassphrase(pass, gz.Bytes())
}

var errTooBigBackup = errors.New("backup too large once decompressed")

// openDump is the inverse of sealDump. Errors are client-safe *apiError values.
func openDump(pass, blob []byte) (*store.Dump, error) {
	if !crypto.IsPassphraseBlob(blob) {
		return nil, errBad("not an ep backup file")
	}
	gzData, err := crypto.OpenWithPassphrase(pass, blob)
	if err != nil {
		return nil, errBad("wrong passphrase or corrupted backup")
	}
	defer crypto.Wipe(gzData)
	zr, err := gzip.NewReader(bytes.NewReader(gzData))
	if err != nil {
		return nil, errBad("the backup content is not valid")
	}
	raw, err := io.ReadAll(io.LimitReader(zr, maxRestoreDecompressed+1))
	defer crypto.Wipe(raw)
	if err == nil && int64(len(raw)) > maxRestoreDecompressed {
		err = errTooBigBackup
	}
	if err != nil {
		if errors.Is(err, errTooBigBackup) {
			return nil, errBad("the backup is too large (more than %d MiB once decompressed)", maxRestoreDecompressed>>20)
		}
		return nil, errBad("the backup content is not valid")
	}
	var d store.Dump
	if err := json.Unmarshal(raw, &d); err != nil {
		return nil, errBad("the backup content is not valid")
	}
	return &d, nil
}

func (a *API) restore(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	const action = "restore"
	if !a.requireAdmin(w, r, p, action) {
		return
	}
	passStr := r.Header.Get(BackupPassphraseHeader)
	pass := []byte(passStr)
	defer crypto.Wipe(pass)
	if passStr == "" {
		a.failed(w, r, p, action, "", "", errBad("the %s header is required", BackupPassphraseHeader))
		return
	}
	if r.Body == nil {
		a.failed(w, r, p, action, "", "", errBad("request body is required"))
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxRestoreBody))
	if err != nil {
		a.failed(w, r, p, action, "", "", err)
		return
	}
	if len(body) == 0 {
		a.failed(w, r, p, action, "", "", errBad("request body is required"))
		return
	}
	d, err := openDump(pass, body)
	if err != nil {
		a.failed(w, r, p, action, "", "", err)
		return
	}

	// Serialise with user/grant changes while the whole store is swapped.
	a.userMu.Lock()
	err = a.Store.ReplaceAll(d)
	a.userMu.Unlock()
	if err != nil {
		a.failed(w, r, p, action, "", "", err)
		return
	}

	// Everything the old sessions referred to is gone.
	a.Sessions.Clear()
	if v, ok := d.Settings[settingIdle]; ok {
		if dur, err := parseBounded(settingIdle, v, minIdle, maxIdle); err == nil {
			a.Sessions.SetIdleTimeout(dur)
		}
	}

	n := 0
	for _, items := range d.Items {
		n += len(items)
	}
	// Recorded after the replace, so the event survives in the restored log.
	a.ok(r, p, action, "", "", fmt.Sprintf("workspaces=%d item_versions=%d users=%d tokens=%d", len(d.Workspaces), n, len(d.Users), len(d.Tokens)))
	w.WriteHeader(http.StatusNoContent)
}
