package api

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf16"

	"github.com/kernelv5/envpin/internal/auth"
	"github.com/kernelv5/envpin/internal/dotenv"
	"github.com/kernelv5/envpin/internal/store"
	"github.com/kernelv5/envpin/internal/wire"
)

// Import and export (SPEC 6, 7, 10).
//
//	POST /api/v1/workspaces/{ws}/import?format=env|json&overwrite=true&tag=t&tag=u
//	    Needs write access. The body is a .env file or JSON, at most 16 MiB. The format is
//	    detected when "format" is absent: JSON if the first non-blank byte is '{' or '['.
//	    JSON may be a flat object {"KEY":"value"} (string values only), an array of items in
//	    the item format, or the export/list document {"workspace":..,"items":[..]}. Items
//	    keep type, sensitive, tags, description and expires_at; flat and .env imports create
//	    secrets with sensitive=true. Every "tag" parameter is ADDED to every item.
//	    A UTF-16 body (byte order mark) is converted to UTF-8 first.
//	    Everything is validated before anything is written: one invalid entry answers 400
//	    (naming keys or line numbers, never values) and writes nothing. The write is one
//	    store transaction, so an import is all or nothing. Empty values are left out and
//	    reported in "warnings". Existing keys are skipped unless overwrite=true, which stores
//	    a new version, except that it never changes an item's type (skipped, with a warning)
//	    and leaves an item with the same value and metadata alone ("unchanged"). A flat or
//	    .env overwrite keeps the tags, description, expiry and sensitive flag of an existing
//	    secret. Duplicate keys in the input: the last one wins.
//	GET  /api/v1/workspaces/{ws}/export?format=env|json&tag=&type=
//	    Needs read access (run-only tokens get 403). env (default): the secrets as a .env
//	    file, notes are left out; json: the item list document with real values. Clear text.

const maxImportBody = 16 << 20

// maxListedInvalid caps how many offenders an error message names.
const maxListedInvalid = 20

// importMu serialises imports so "skip if it exists" cannot race with another import.
var importMu sync.Mutex

func init() {
	registerRoutes(func(a *API, mux *http.ServeMux) {
		mux.HandleFunc("POST "+apiPrefix+"workspaces/{ws}/import", a.withAuth(a.importItems))
		mux.HandleFunc("GET "+apiPrefix+"workspaces/{ws}/export", a.withAuth(a.exportItems))
	})
}

// candidate is one parsed entry waiting for validation.
type candidate struct {
	label   string // how to name it in errors: a key or "line N"
	item    store.Item
	invalid string // when set, the import is refused for this reason
}

// importItemIn is one element of the JSON item format. Server-managed fields (version,
// timestamps, updated_by, expired) are accepted and ignored.
type importItemIn struct {
	Key         string     `json:"key"`
	Value       string     `json:"value"`
	Type        string     `json:"type"`
	Sensitive   *bool      `json:"sensitive"`
	Tags        []string   `json:"tags"`
	Description string     `json:"description"`
	ExpiresAt   *time.Time `json:"expires_at"`
	Masked      bool       `json:"masked"`
}

func (in importItemIn) toCandidate(n int) candidate {
	it := store.Item{Key: in.Key, Value: in.Value, Type: in.Type, Sensitive: true, Tags: in.Tags,
		Description: in.Description, ExpiresAt: in.ExpiresAt}
	if it.Type == "" {
		it.Type = store.TypeSecret
	}
	if in.Sensitive != nil {
		it.Sensitive = *in.Sensitive
	}
	label := in.Key
	if label == "" {
		label = fmt.Sprintf("item #%d", n)
	}
	return candidate{label: label, item: it}
}

func (a *API) importItems(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	const action = "import"
	ws := r.PathValue("ws")
	if !a.requireAccess(w, r, p, needWrite, action, ws, "") {
		return
	}
	overwrite, err := boolParam(r, "overwrite")
	if err != nil {
		a.failed(w, r, p, action, ws, "", err)
		return
	}
	q := r.URL.Query()
	format := q.Get("format")
	if format != "" && format != "env" && format != "json" {
		a.failed(w, r, p, action, ws, "", errBad("format must be %q or %q", "env", "json"))
		return
	}
	extra := dedupe(q["tag"])
	if len(extra) > 0 {
		probe := store.Item{Key: "K", Type: store.TypeSecret, Value: "x", Tags: extra}
		if err := store.ValidateItem(probe); err != nil {
			a.failed(w, r, p, action, ws, "", err)
			return
		}
	}
	if r.Body == nil {
		a.failed(w, r, p, action, ws, "", errBad("request body is required"))
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxImportBody))
	if err != nil {
		a.failed(w, r, p, action, ws, "", err)
		return
	}
	if len(body) == 0 {
		a.failed(w, r, p, action, ws, "", errBad("request body is required"))
		return
	}
	if body, err = decodeUTF16(body); err != nil {
		a.failed(w, r, p, action, ws, "", err)
		return
	}
	if format == "" {
		format = detectFormat(body)
	}

	var cands []candidate
	var flat bool
	if format == "json" {
		cands, flat, err = parseImportJSON(body)
	} else {
		cands, err = parseImportEnv(body)
		flat = true
	}
	if err != nil {
		a.failed(w, r, p, action, ws, "", err)
		return
	}

	// Validate everything before the first write. An empty value is not an error: the entry
	// is left out and reported as a warning (the rest of its fields are still checked).
	var (
		bad      []string
		warnings []string
		valid    = make([]candidate, 0, len(cands))
	)
	for _, c := range cands {
		c.item.Tags = dedupe(append(append([]string{}, c.item.Tags...), extra...))
		if c.invalid != "" {
			bad = append(bad, c.label+": "+c.invalid)
			continue
		}
		probe := c.item
		if probe.Value == "" {
			probe.Value = "x"
		}
		if verr := store.ValidateItem(probe); verr != nil {
			_, _, msg := mapStoreError(verr)
			bad = append(bad, c.label+": "+msg)
			continue
		}
		if c.item.Value == "" {
			warnings = append(warnings, c.item.Key+": empty value, skipped")
			continue
		}
		valid = append(valid, c)
	}
	if len(bad) > 0 {
		a.failed(w, r, p, action, ws, "", errBad("nothing was imported; invalid input: %s", listCapped(bad)))
		return
	}

	importMu.Lock()
	defer importMu.Unlock()

	res := wire.ImportResult{Workspace: ws, Imported: []string{}, Updated: []string{}, Skipped: []string{}}
	var (
		toWrite []store.Item
		isNew   []bool
	)
	for _, c := range valid {
		cur, gerr := a.Store.GetItem(ws, c.item.Key)
		switch {
		case gerr == nil:
			if !overwrite {
				res.Skipped = append(res.Skipped, c.item.Key)
				continue
			}
			if cur.Type != c.item.Type {
				// Overwrite never changes what an item is.
				res.Skipped = append(res.Skipped, c.item.Key)
				warnings = append(warnings, fmt.Sprintf("%s exists as a %s; not overwritten", c.item.Key, cur.Type))
				continue
			}
		case errors.Is(gerr, store.ErrNotFound):
			cur = nil
		default:
			a.failed(w, r, p, action, ws, "", gerr)
			return
		}
		it := c.item
		if flat && cur != nil {
			// A plain KEY=value carries no metadata: keep what the secret already has.
			it.Sensitive = cur.Sensitive
			it.Description = cur.Description
			it.ExpiresAt = cur.ExpiresAt
			it.Tags = dedupe(append(append([]string{}, cur.Tags...), it.Tags...))
			if verr := store.ValidateItem(it); verr != nil { // e.g. more than 20 tags together
				it.Tags = cur.Tags
			}
		}
		if cur != nil && sameItem(*cur, it) {
			res.Unchanged = append(res.Unchanged, it.Key)
			continue
		}
		toWrite = append(toWrite, it)
		isNew = append(isNew, cur == nil)
	}
	// One transaction: the import happens completely or not at all.
	if len(toWrite) > 0 {
		if _, perr := a.Store.PutItems(ws, toWrite, p.User.Name); perr != nil {
			a.failed(w, r, p, action, ws, "", perr)
			return
		}
	}
	for i, it := range toWrite {
		if isNew[i] {
			res.Imported = append(res.Imported, it.Key)
		} else {
			res.Updated = append(res.Updated, it.Key)
		}
	}
	sort.Strings(res.Imported)
	sort.Strings(res.Updated)
	sort.Strings(res.Skipped)
	sort.Strings(res.Unchanged)
	sort.Strings(warnings)
	res.Warnings = warnings
	a.ok(r, p, action, ws, "", fmt.Sprintf("format=%s imported=%d updated=%d unchanged=%d skipped=%d warnings=%d overwrite=%t",
		format, len(res.Imported), len(res.Updated), len(res.Unchanged), len(res.Skipped), len(warnings), overwrite))
	writeJSON(w, http.StatusOK, res)
}

// sameItem reports whether storing it would change nothing: same value, type, sensitivity,
// description, expiry and tag set.
func sameItem(cur, it store.Item) bool {
	if cur.Value != it.Value || cur.Type != it.Type || cur.Sensitive != it.Sensitive || cur.Description != it.Description {
		return false
	}
	if (cur.ExpiresAt == nil) != (it.ExpiresAt == nil) || (cur.ExpiresAt != nil && !cur.ExpiresAt.Equal(*it.ExpiresAt)) {
		return false
	}
	a, b := dedupe(cur.Tags), dedupe(it.Tags)
	if len(a) != len(b) {
		return false
	}
	sort.Strings(a)
	sort.Strings(b)
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// decodeUTF16 converts a UTF-16 body (byte order mark FF FE or FE FF, as written by
// PowerShell 5.1's ">") to UTF-8. Other bodies are returned unchanged.
func decodeUTF16(body []byte) ([]byte, error) {
	if len(body) < 2 {
		return body, nil
	}
	var order binary.ByteOrder
	switch {
	case body[0] == 0xFF && body[1] == 0xFE:
		order = binary.LittleEndian
	case body[0] == 0xFE && body[1] == 0xFF:
		order = binary.BigEndian
	default:
		return body, nil
	}
	body = body[2:]
	if len(body)%2 != 0 {
		return nil, errBad("the file looks like UTF-16 but has an odd number of bytes; save it as UTF-8")
	}
	units := make([]uint16, len(body)/2)
	for i := range units {
		units[i] = order.Uint16(body[2*i:])
	}
	return []byte(string(utf16.Decode(units))), nil
}

// detectFormat: JSON when the first non-blank byte (after an optional BOM) is { or [.
func detectFormat(body []byte) string {
	b := bytes.TrimPrefix(body, []byte("\xef\xbb\xbf"))
	b = bytes.TrimLeft(b, " \t\r\n")
	if len(b) > 0 && (b[0] == '{' || b[0] == '[') {
		return "json"
	}
	return "env"
}

func parseImportEnv(body []byte) ([]candidate, error) {
	entries, err := dotenv.Parse(body)
	if err != nil {
		var pe *dotenv.ParseError
		if errors.As(err, &pe) {
			return nil, errBad("nothing was imported; the .env file is not valid: %s", pe.Error())
		}
		return nil, errBad("nothing was imported; the .env file is not valid")
	}
	out := make([]candidate, 0, len(entries))
	for _, e := range entries {
		out = append(out, candidate{
			label: fmt.Sprintf("line %d (%s)", e.Line, e.Key),
			item:  store.Item{Key: e.Key, Value: e.Value, Type: store.TypeSecret, Sensitive: true},
		})
	}
	return out, nil
}

// parseImportJSON reads the three JSON shapes. flat reports a plain {"KEY":"value"} object.
func parseImportJSON(body []byte) (cands []candidate, flat bool, err error) {
	body = bytes.TrimPrefix(body, []byte("\xef\xbb\xbf"))
	trimmed := bytes.TrimLeft(body, " \t\r\n")
	if len(trimmed) == 0 {
		return nil, false, errBad("request body is required")
	}
	badJSON := errBad("the JSON is not valid or has the wrong shape: expected {\"KEY\":\"value\"}, a list of items or an export document")
	if trimmed[0] == '[' {
		items, err := decodeItems(body)
		if err != nil {
			return nil, false, badJSON
		}
		return itemsToCandidates(items), false, nil
	}

	var obj map[string]json.RawMessage
	if err := decodeStrict(body, &obj); err != nil {
		return nil, false, badJSON
	}
	if raw, ok := obj["items"]; ok && isDocument(obj) {
		items, err := decodeItems(raw)
		if err != nil {
			return nil, false, badJSON
		}
		return itemsToCandidates(items), false, nil
	}

	// Flat object: every value must be a string.
	keys := make([]string, 0, len(obj))
	for k := range obj {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var notString []string
	for _, k := range keys {
		var s string
		if err := json.Unmarshal(obj[k], &s); err != nil {
			notString = append(notString, k+": the value must be a string")
			continue
		}
		cands = append(cands, candidate{label: k, item: store.Item{Key: k, Value: s, Type: store.TypeSecret, Sensitive: true}})
	}
	if len(notString) > 0 {
		return nil, false, errBad("nothing was imported; invalid input: %s", listCapped(notString))
	}
	return cands, true, nil
}

// isDocument reports an export/list document: "items" is an array and the other keys are
// the document's own (workspace, count).
func isDocument(obj map[string]json.RawMessage) bool {
	raw := bytes.TrimLeft(obj["items"], " \t\r\n")
	if len(raw) == 0 || raw[0] != '[' {
		return false
	}
	for k := range obj {
		switch k {
		case "items", "workspace", "count":
		default:
			return false
		}
	}
	return true
}

func decodeStrict(data []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	if err := dec.Decode(v); err != nil {
		return err
	}
	if _, err := dec.Token(); err != io.EOF {
		return errors.New("trailing data")
	}
	return nil
}

func decodeItems(data []byte) ([]importItemIn, error) {
	var items []importItemIn
	if err := decodeStrict(data, &items); err != nil {
		return nil, err
	}
	return items, nil
}

// itemsToCandidates turns items into candidates; for a repeated key the last one wins.
func itemsToCandidates(items []importItemIn) []candidate {
	var out []candidate
	pos := map[string]int{}
	for i, in := range items {
		c := in.toCandidate(i + 1)
		if in.Masked {
			// Masked values are placeholders: importing them would destroy the real secret.
			c.invalid = "the value is masked; export again without masking"
		}
		if j, dup := pos[in.Key]; dup && in.Key != "" {
			out[j] = c
			continue
		}
		pos[in.Key] = len(out)
		out = append(out, c)
	}
	return out
}

func dedupe(in []string) []string {
	out := make([]string, 0, len(in))
	seen := map[string]struct{}{}
	for _, s := range in {
		if _, ok := seen[s]; ok {
			continue
		}
		seen[s] = struct{}{}
		out = append(out, s)
	}
	return out
}

func listCapped(items []string) string {
	if len(items) > maxListedInvalid {
		return strings.Join(items[:maxListedInvalid], "; ") + fmt.Sprintf("; and %d more", len(items)-maxListedInvalid)
	}
	return strings.Join(items, "; ")
}

func (a *API) exportItems(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	const action = "export"
	ws := r.PathValue("ws")
	if !a.requireAccess(w, r, p, needRead, action, ws, "") {
		return
	}
	q := r.URL.Query()
	format := q.Get("format")
	if format == "" {
		format = "env"
	}
	if format != "env" && format != "json" {
		a.failed(w, r, p, action, ws, "", errBad("format must be %q or %q", "env", "json"))
		return
	}
	typ := q.Get("type")
	if typ != "" && typ != store.TypeSecret && typ != store.TypeNote {
		a.failed(w, r, p, action, ws, "", errBad("type must be %q or %q", store.TypeSecret, store.TypeNote))
		return
	}
	items, err := a.Store.QueryItems(ws, store.Query{Tags: q["tag"], Type: typ})
	if err != nil {
		a.failed(w, r, p, action, ws, "", err)
		return
	}

	var body []byte
	var ctype string
	count := len(items)
	if format == "json" {
		now := time.Now()
		doc := wire.ItemList{Workspace: ws, Count: len(items), Items: make([]wire.Item, 0, len(items))}
		for _, it := range items {
			doc.Items = append(doc.Items, wireItem(it, false, now))
		}
		body, err = json.MarshalIndent(doc, "", "  ")
		if err != nil {
			a.failed(w, r, p, action, ws, "", err)
			return
		}
		body = append(body, '\n')
		ctype = "application/json"
	} else {
		var entries []dotenv.Entry
		notes := 0
		for _, it := range items {
			if it.Type != store.TypeSecret {
				notes++
				continue
			}
			entries = append(entries, dotenv.Entry{Key: it.Key, Value: it.Value})
		}
		count = len(entries)
		var b bytes.Buffer
		fmt.Fprintf(&b, "# ep export of workspace %q - contains clear-text secrets\n", ws) // ASCII only, so it survives any terminal or shell
		if notes > 0 {
			fmt.Fprintf(&b, "# %d note(s) not exported: the .env format holds secrets only (use --format json)\n", notes)
		}
		b.Write(dotenv.Write(entries))
		body = b.Bytes()
		ctype = "text/plain; charset=utf-8"
	}

	a.ok(r, p, action, ws, "", fmt.Sprintf("format=%s count=%d", format, count))
	h := w.Header()
	h.Set("Content-Type", ctype)
	h.Set("Content-Disposition", fmt.Sprintf(`attachment; filename="envpin-%s.%s"`, ws, format))
	h.Set("Content-Length", fmt.Sprint(len(body)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
}
