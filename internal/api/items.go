package api

import (
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/kernelv5/envpin/internal/auth"
	"github.com/kernelv5/envpin/internal/mask"
	"github.com/kernelv5/envpin/internal/store"
	"github.com/kernelv5/envpin/internal/wire"
)

// wireItem converts a stored item. With doMask, a sensitive value is replaced by its
// masked form and Masked is set; non-sensitive values are never masked.
func wireItem(it store.Item, doMask bool, now time.Time) wire.Item {
	v, masked := it.Value, false
	if doMask && it.Sensitive {
		v, masked = mask.Value(it.Value), true
	}
	tags := it.Tags
	if tags == nil {
		tags = []string{}
	}
	return wire.Item{
		Key: it.Key, Value: v, Type: it.Type, Sensitive: it.Sensitive, Tags: tags,
		Description: it.Description, ExpiresAt: it.ExpiresAt, Expired: it.Expired(now),
		Masked: masked, Version: it.Version, CreatedAt: it.CreatedAt, UpdatedAt: it.UpdatedAt,
		UpdatedBy: it.UpdatedBy,
	}
}

func (a *API) listItems(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	const action = "read"
	ws := r.PathValue("ws")
	if !a.requireAccess(w, r, p, needRead, action, ws, "") {
		return
	}
	doMask, err := boolParam(r, "mask")
	if err != nil {
		a.failed(w, r, p, action, ws, "", err)
		return
	}
	q := r.URL.Query()
	typ := q.Get("type")
	if typ != "" && typ != store.TypeSecret && typ != store.TypeNote {
		a.failed(w, r, p, action, ws, "", errBad("type must be %q or %q", store.TypeSecret, store.TypeNote))
		return
	}
	items, err := a.Store.QueryItems(ws, store.Query{Tags: q["tag"], Type: typ, Search: q.Get("search")})
	if err != nil {
		a.failed(w, r, p, action, ws, "", err)
		return
	}
	now := time.Now()
	out := wire.ItemList{Workspace: ws, Count: len(items), Items: make([]wire.Item, 0, len(items))}
	for _, it := range items {
		out.Items = append(out.Items, wireItem(it, doMask, now))
	}
	a.ok(r, p, action, ws, "", fmt.Sprintf("count=%d", len(items)))
	writeJSON(w, http.StatusOK, out)
}

func (a *API) getItem(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	ws, key := r.PathValue("ws"), r.PathValue("key")
	// The audit action must be known before the access check, so a refused reveal is
	// recorded as reveal/denied (an unparsable flag falls back to a plain read).
	action := "read"
	reveal, revealErr := boolParam(r, "reveal")
	if revealErr == nil && reveal {
		action = "reveal"
	}
	if !a.requireAccess(w, r, p, needRead, action, ws, key) {
		return
	}
	doMask, err := boolParam(r, "mask")
	if err == nil {
		err = revealErr
	}
	if err == nil && doMask && reveal {
		err = errBad("mask and reveal cannot be combined")
	}
	if err != nil {
		a.failed(w, r, p, action, ws, key, err)
		return
	}
	it, err := a.Store.GetItem(ws, key)
	if err != nil {
		a.failed(w, r, p, action, ws, key, err)
		return
	}
	a.ok(r, p, action, ws, key, "")
	writeJSON(w, http.StatusOK, wireItem(*it, doMask, time.Now()))
}
func (a *API) putItem(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	const action = "write"
	ws, key := r.PathValue("ws"), r.PathValue("key")
	if !a.requireAccess(w, r, p, needWrite, action, ws, key) {
		return
	}
	doMask, err := boolParam(r, "mask")
	if err != nil {
		a.failed(w, r, p, action, ws, key, err)
		return
	}
	var in wire.PutItem
	if err := decodeJSON(w, r, &in, maxItemBody); err != nil {
		a.failed(w, r, p, action, ws, key, err)
		return
	}
	it := store.Item{
		Key: key, Value: in.Value, Type: in.Type, Sensitive: true, Tags: in.Tags,
		Description: in.Description, ExpiresAt: in.ExpiresAt,
	}
	if it.Type == "" {
		it.Type = store.TypeSecret
	}
	if in.Sensitive != nil {
		it.Sensitive = *in.Sensitive
	}
	_, getErr := a.Store.GetItem(ws, key)
	created := errors.Is(getErr, store.ErrNotFound)
	if getErr != nil && !created {
		a.failed(w, r, p, action, ws, key, getErr)
		return
	}
	saved, err := a.Store.PutItem(ws, it, p.User.Name)
	if err != nil {
		a.failed(w, r, p, action, ws, key, err)
		return
	}
	status, detail := http.StatusOK, fmt.Sprintf("version=%d", saved.Version)
	if created {
		status, detail = http.StatusCreated, "created "+detail
	}
	a.ok(r, p, action, ws, key, detail)
	writeJSON(w, status, wireItem(*saved, doMask, time.Now()))
}

func (a *API) deleteItem(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	const action = "delete"
	ws, key := r.PathValue("ws"), r.PathValue("key")
	if !a.requireAccess(w, r, p, needWrite, action, ws, key) {
		return
	}
	if err := a.Store.DeleteItem(ws, key); err != nil {
		a.failed(w, r, p, action, ws, key, err)
		return
	}
	a.ok(r, p, action, ws, key, "")
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) itemVersions(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	const action = "history"
	ws, key := r.PathValue("ws"), r.PathValue("key")
	if !a.requireAccess(w, r, p, needRead, action, ws, key) {
		return
	}
	doMask, err := boolParam(r, "mask")
	if err != nil {
		a.failed(w, r, p, action, ws, key, err)
		return
	}
	vs, err := a.Store.ItemVersions(ws, key)
	if err != nil {
		a.failed(w, r, p, action, ws, key, err)
		return
	}
	now := time.Now()
	out := wire.Versions{Workspace: ws, Key: key, Versions: make([]wire.Item, 0, len(vs))}
	for _, v := range vs {
		out.Versions = append(out.Versions, wireItem(v, doMask, now))
	}
	a.ok(r, p, action, ws, key, fmt.Sprintf("count=%d", len(vs)))
	writeJSON(w, http.StatusOK, out)
}

func (a *API) rollbackItem(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	const action = "rollback"
	ws, key := r.PathValue("ws"), r.PathValue("key")
	if !a.requireAccess(w, r, p, needWrite, action, ws, key) {
		return
	}
	doMask, err := boolParam(r, "mask")
	if err != nil {
		a.failed(w, r, p, action, ws, key, err)
		return
	}
	var in wire.Rollback
	if err := decodeJSON(w, r, &in, maxJSONBody); err != nil {
		a.failed(w, r, p, action, ws, key, err)
		return
	}
	if in.Version < 1 {
		a.failed(w, r, p, action, ws, key, errBad("version must be 1 or higher"))
		return
	}
	saved, err := a.Store.RollbackItem(ws, key, in.Version, p.User.Name)
	if err != nil {
		a.failed(w, r, p, action, ws, key, err)
		return
	}
	a.ok(r, p, action, ws, key, fmt.Sprintf("from=%d version=%d", in.Version, saved.Version))
	writeJSON(w, http.StatusOK, wireItem(*saved, doMask, time.Now()))
}
