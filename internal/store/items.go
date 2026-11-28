package store

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	bolt "go.etcd.io/bbolt"

	"github.com/kernelv5/envpin/internal/crypto"
)

// itemRec is the stored form of one item version. Value and Desc are sealed.
type itemRec struct {
	Key       string     `json:"key"`
	Type      string     `json:"type"`
	Sensitive bool       `json:"sensitive"`
	Tags      []string   `json:"tags"`
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
	Version   int        `json:"version"`
	CreatedAt time.Time  `json:"created_at"`
	UpdatedAt time.Time  `json:"updated_at"`
	UpdatedBy string     `json:"updated_by"`
	Value     []byte     `json:"value"`
	Desc      []byte     `json:"desc"`
}

// recMeta is the clear metadata that is authenticated (not encrypted): it is
// part of the AAD of the sealed value and description, so editing any of it in
// the raw file makes decryption fail.
type recMeta struct {
	Type      string   `json:"t"`
	Sensitive bool     `json:"s"`
	Tags      []string `json:"g"`
	ExpiresAt *string  `json:"e"`
	CreatedAt string   `json:"c"`
	UpdatedAt string   `json:"u"`
	UpdatedBy string   `json:"b"`
}

func fmtTime(t time.Time) string { return t.UTC().Format(time.RFC3339Nano) }

// canonMeta is a deterministic encoding (fixed field order, tags in stored order).
func canonMeta(typ string, sensitive bool, tags []string, exp *time.Time, created, updated time.Time, by string) string {
	m := recMeta{Type: typ, Sensitive: sensitive, Tags: tags, CreatedAt: fmtTime(created), UpdatedAt: fmtTime(updated), UpdatedBy: by}
	if m.Tags == nil {
		m.Tags = []string{}
	}
	if exp != nil {
		s := fmtTime(*exp)
		m.ExpiresAt = &s
	}
	raw, _ := json.Marshal(m) // cannot fail for these types
	return string(raw)
}

// aadItem binds a sealed field to its location (workspace, key, version) and
// to the record's clear metadata. kind is "item-value" or "item-desc".
func aadItem(kind, ws, key string, version int, meta string) []byte {
	return []byte(fmt.Sprintf("%s|%s|%s|%d|%s", kind, ws, key, version, meta))
}

func (r itemRec) meta() string {
	return canonMeta(r.Type, r.Sensitive, r.Tags, r.ExpiresAt, r.CreatedAt, r.UpdatedAt, r.UpdatedBy)
}

func errCorrupt(ws, key string) error {
	return fmt.Errorf("store: corrupt record for %q in workspace %q: %w", key, ws, crypto.ErrDecrypt)
}
func histKey(ws, key string, version int) []byte {
	b := make([]byte, 0, len(ws)+len(key)+10)
	b = append(b, ws...)
	b = append(b, 0)
	b = append(b, key...)
	b = append(b, 0)
	var v [8]byte
	binary.BigEndian.PutUint64(v[:], uint64(version)) //nolint:gosec // G115: versions are store-assigned counters starting at 1, never negative
	return append(b, v[:]...)
}

func histPrefix(ws, key string) []byte { return []byte(ws + "\x00" + key + "\x00") }

// sealRec encrypts the value and description of it into a new record.
func sealRec(dek []byte, ws string, it Item) (itemRec, error) {
	it.Tags = normalizeTags(it.Tags)
	it.CreatedAt, it.UpdatedAt = it.CreatedAt.UTC(), it.UpdatedAt.UTC()
	meta := canonMeta(it.Type, it.Sensitive, it.Tags, it.ExpiresAt, it.CreatedAt, it.UpdatedAt, it.UpdatedBy)
	v, err := crypto.Seal(dek, []byte(it.Value), aadItem("item-value", ws, it.Key, it.Version, meta))
	if err != nil {
		return itemRec{}, err
	}
	d, err := crypto.Seal(dek, []byte(it.Description), aadItem("item-desc", ws, it.Key, it.Version, meta))
	if err != nil {
		return itemRec{}, err
	}
	return itemRec{
		Key: it.Key, Type: it.Type, Sensitive: it.Sensitive, Tags: normalizeTags(it.Tags),
		ExpiresAt: it.ExpiresAt, Version: it.Version, CreatedAt: it.CreatedAt.UTC(),
		UpdatedAt: it.UpdatedAt.UTC(), UpdatedBy: it.UpdatedBy, Value: v, Desc: d,
	}, nil
}

func (r itemRec) item() Item {
	tags := make([]string, len(r.Tags))
	copy(tags, r.Tags)
	return Item{
		Key: r.Key, Type: r.Type, Sensitive: r.Sensitive, Tags: tags,
		ExpiresAt: r.ExpiresAt, Version: r.Version, CreatedAt: r.CreatedAt,
		UpdatedAt: r.UpdatedAt, UpdatedBy: r.UpdatedBy,
	}
}

func openDesc(dek []byte, ws, key string, r itemRec) (string, error) {
	if r.Key != key {
		return "", errCorrupt(ws, key)
	}
	d, err := crypto.Open(dek, r.Desc, aadItem("item-desc", ws, key, r.Version, r.meta()))
	if err != nil {
		return "", errCorrupt(ws, key)
	}
	return string(d), nil
}

func openValue(dek []byte, ws, key string, r itemRec) (string, error) {
	if r.Key != key {
		return "", errCorrupt(ws, key)
	}
	v, err := crypto.Open(dek, r.Value, aadItem("item-value", ws, key, r.Version, r.meta()))
	if err != nil {
		return "", errCorrupt(ws, key)
	}
	return string(v), nil
}

// openRec decrypts a record into a full Item. ws and key are the LOCATION the
// record was read from (never taken from the record); a record stored under
// another key, workspace or version, or with edited metadata, fails to open.
func openRec(dek []byte, ws, key string, r itemRec) (Item, error) {
	it := r.item()
	var err error
	if it.Value, err = openValue(dek, ws, key, r); err != nil {
		return Item{}, err
	}
	if it.Description, err = openDesc(dek, ws, key, r); err != nil {
		return Item{}, err
	}
	return it, nil
}

func decodeRec(raw []byte) (itemRec, error) {
	var r itemRec
	if err := json.Unmarshal(raw, &r); err != nil {
		return r, fmt.Errorf("store: corrupt item record: %w", err)
	}
	return r, nil
}

// decodeRecAt decodes a record read from location (ws, key) and checks that the
// record's own key matches that location.
func decodeRecAt(raw []byte, ws, key string) (itemRec, error) {
	r, err := decodeRec(raw)
	if err != nil {
		return r, err
	}
	if r.Key != key || r.Version < 1 {
		return r, errCorrupt(ws, key)
	}
	return r, nil
}
func wsBucket(tx *bolt.Tx, ws string) (*bolt.Bucket, error) {
	b := tx.Bucket(bItems).Bucket([]byte(ws))
	if b == nil {
		return nil, fmt.Errorf("%w: workspace %q", ErrNotFound, ws)
	}
	return b, nil
}

func errItemNotFound(ws, key string) error {
	return fmt.Errorf("%w: item %q in workspace %q", ErrNotFound, key, ws)
}

// GetItem returns the current version of an item, decrypted.
func (s *Store) GetItem(ws, key string) (*Item, error) {
	dek, release, err := s.acquireDEK()
	if err != nil {
		return nil, err
	}
	defer release()
	var out Item
	err = s.db.View(func(tx *bolt.Tx) error {
		b, err := wsBucket(tx, ws)
		if err != nil {
			return err
		}
		raw := b.Get([]byte(key))
		if raw == nil {
			return errItemNotFound(ws, key)
		}
		r, err := decodeRecAt(raw, ws, key)
		if err != nil {
			return err
		}
		out, err = openRec(dek, ws, key, r)
		return err
	})
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// QueryItems lists items of a workspace sorted by key. Tags are ANDed, Type
// is exact, Search is a case-insensitive substring of key, any tag or
// description. Values are never searched.
func (s *Store) QueryItems(ws string, q Query) ([]Item, error) {
	dek, release, err := s.acquireDEK()
	if err != nil {
		return nil, err
	}
	defer release()
	search := strings.ToLower(q.Search)
	out := []Item{}
	err = s.db.View(func(tx *bolt.Tx) error {
		b, err := wsBucket(tx, ws)
		if err != nil {
			return err
		}
		c := b.Cursor()
		for k, raw := c.First(); k != nil; k, raw = c.Next() {
			key := string(k)
			r, err := decodeRecAt(raw, ws, key)
			if err != nil {
				return err
			}
			if q.Type != "" && r.Type != q.Type {
				continue
			}
			if !hasAllTags(r.Tags, q.Tags) {
				continue
			}
			if search != "" && !strings.Contains(strings.ToLower(key), search) && !anyTagContains(r.Tags, search) {
				desc, err := openDesc(dek, ws, key, r)
				if err != nil {
					return err
				}
				if !strings.Contains(strings.ToLower(desc), search) {
					continue
				}
			}
			it, err := openRec(dek, ws, key, r)
			if err != nil {
				return err
			}
			out = append(out, it)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

func hasAllTags(have, want []string) bool {
	for _, w := range want {
		found := false
		for _, h := range have {
			if h == w {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

func anyTagContains(tags []string, sub string) bool {
	for _, t := range tags {
		if strings.Contains(strings.ToLower(t), sub) {
			return true
		}
	}
	return false
}

// putTx writes it as the next version of its key. The caller has validated it.
func putTx(tx *bolt.Tx, dek []byte, ws string, it Item, by string, now time.Time) (Item, error) {
	b, err := wsBucket(tx, ws)
	if err != nil {
		return Item{}, err
	}
	hb := tx.Bucket(bHistory)
	it.Tags = normalizeTags(it.Tags)
	it.Version = 1
	it.CreatedAt = now
	if old := b.Get([]byte(it.Key)); old != nil {
		r, err := decodeRecAt(old, ws, it.Key)
		if err != nil {
			return Item{}, err
		}
		// Authenticate the old record (location + metadata) via its small
		// description before it is moved into history or its version is trusted.
		if _, err := openDesc(dek, ws, it.Key, r); err != nil {
			return Item{}, err
		}
		it.Version = r.Version + 1
		it.CreatedAt = r.CreatedAt
		// The old record keeps its version, so its AAD stays valid as-is.
		if err := hb.Put(histKey(ws, it.Key, r.Version), clone(old)); err != nil {
			return Item{}, err
		}
		if err := pruneHistory(hb, ws, it.Key, it.Version-MaxVersions); err != nil {
			return Item{}, err
		}
	}
	it.UpdatedAt = now
	it.UpdatedBy = by
	rec, err := sealRec(dek, ws, it)
	if err != nil {
		return Item{}, err
	}
	raw, err := json.Marshal(rec)
	if err != nil {
		return Item{}, err
	}
	if err := b.Put([]byte(it.Key), raw); err != nil {
		return Item{}, err
	}
	return it, nil
}

// pruneHistory deletes history versions <= maxPruned.
func pruneHistory(hb *bolt.Bucket, ws, key string, maxPruned int) error {
	if maxPruned < 1 {
		return nil
	}
	prefix := histPrefix(ws, key)
	var del [][]byte
	c := hb.Cursor()
	for k, _ := c.Seek(prefix); k != nil && hasPrefix(k, prefix); k, _ = c.Next() {
		if len(k) != len(prefix)+8 {
			continue
		}
		u := binary.BigEndian.Uint64(k[len(prefix):])
		if u > math.MaxInt { // larger than any maxPruned
			continue
		}
		if int(u) <= maxPruned {
			del = append(del, clone(k))
		}
	}
	for _, k := range del {
		if err := hb.Delete(k); err != nil {
			return err
		}
	}
	return nil
}

// PutItem creates an item (version 1) or updates it (version+1, CreatedAt kept).
// The version and timestamps in it are ignored. The last MaxVersions versions
// (current included) are kept.
func (s *Store) PutItem(ws string, it Item, by string) (*Item, error) {
	if err := ValidateItem(it); err != nil {
		return nil, err
	}
	dek, release, err := s.acquireDEK()
	if err != nil {
		return nil, err
	}
	defer release()
	var out Item
	err = s.db.Update(func(tx *bolt.Tx) error {
		var err error
		out, err = putTx(tx, dek, ws, it, by, time.Now().UTC())
		return err
	})
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// DeleteItem removes an item and its version history.
func (s *Store) DeleteItem(ws, key string) error {
	if err := s.requireUnlocked(); err != nil {
		return err
	}
	return s.db.Update(func(tx *bolt.Tx) error {
		b, err := wsBucket(tx, ws)
		if err != nil {
			return err
		}
		if b.Get([]byte(key)) == nil {
			return errItemNotFound(ws, key)
		}
		if err := b.Delete([]byte(key)); err != nil {
			return err
		}
		return deleteHistoryPrefix(tx.Bucket(bHistory), histPrefix(ws, key))
	})
}

// versionsTx returns all stored versions of an item, newest first.
func versionsTx(tx *bolt.Tx, ws, key string) ([]itemRec, error) {
	b, err := wsBucket(tx, ws)
	if err != nil {
		return nil, err
	}
	cur := b.Get([]byte(key))
	if cur == nil {
		return nil, errItemNotFound(ws, key)
	}
	r, err := decodeRecAt(cur, ws, key)
	if err != nil {
		return nil, err
	}
	recs := []itemRec{r}
	prefix := histPrefix(ws, key)
	c := tx.Bucket(bHistory).Cursor()
	for k, v := c.Seek(prefix); k != nil && hasPrefix(k, prefix); k, v = c.Next() {
		if len(k) != len(prefix)+8 {
			return nil, errCorrupt(ws, key)
		}
		u := binary.BigEndian.Uint64(k[len(prefix):])
		if u > math.MaxInt {
			return nil, errCorrupt(ws, key)
		}
		ver := int(u)
		hr, err := decodeRecAt(v, ws, key)
		if err != nil {
			return nil, err
		}
		// A history record must sit under its own version, below the current one.
		if hr.Version != ver || hr.Version >= r.Version {
			return nil, errCorrupt(ws, key)
		}
		recs = append(recs, hr)
	}
	sort.Slice(recs, func(i, j int) bool { return recs[i].Version > recs[j].Version })
	if len(recs) > MaxVersions {
		recs = recs[:MaxVersions]
	}
	return recs, nil
}

// ItemVersions returns the stored versions of an item, newest first, current included.
func (s *Store) ItemVersions(ws, key string) ([]Item, error) {
	dek, release, err := s.acquireDEK()
	if err != nil {
		return nil, err
	}
	defer release()
	var out []Item
	err = s.db.View(func(tx *bolt.Tx) error {
		recs, err := versionsTx(tx, ws, key)
		if err != nil {
			return err
		}
		for _, r := range recs {
			it, err := openRec(dek, ws, key, r)
			if err != nil {
				return err
			}
			out = append(out, it)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// RollbackItem copies the content of an old version into a new version.
// An unknown or pruned version returns ErrNotFound.
func (s *Store) RollbackItem(ws, key string, version int, by string) (*Item, error) {
	dek, release, err := s.acquireDEK()
	if err != nil {
		return nil, err
	}
	defer release()
	var out Item
	err = s.db.Update(func(tx *bolt.Tx) error {
		recs, err := versionsTx(tx, ws, key)
		if err != nil {
			return err
		}
		for _, r := range recs {
			if r.Version != version {
				continue
			}
			// Decrypt and re-seal under the new version's AAD (never copy ciphertext).
			it, err := openRec(dek, ws, key, r)
			if err != nil {
				return err
			}
			it.Key = key // always the requested key, never the record's
			if err := ValidateItem(it); err != nil {
				return err
			}
			out, err = putTx(tx, dek, ws, it, by, time.Now().UTC())
			return err
		}
		return fmt.Errorf("%w: version %d of item %q in workspace %q", ErrNotFound, version, key, ws)
	})
	if err != nil {
		return nil, err
	}
	return &out, nil
}
