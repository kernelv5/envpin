package store

import (
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"time"

	bolt "go.etcd.io/bbolt"

	"github.com/kernelv5/envpin/internal/crypto"
)

func aadAudit(id string) []byte { return []byte("audit|" + id) }

// nanos returns t as unix nanoseconds for the sortable audit ID prefix.
//
// UnixNano is undefined outside roughly the years 1678-2262, so t is clamped to the
// representable range [Unix epoch, math.MaxInt64 ns]: a far-future Until means "no upper
// bound" and a far-past Since means "no lower bound".
func nanos(t time.Time) uint64 {
	if !t.After(time.Unix(0, 0)) {
		return 0
	}
	if t.After(time.Unix(0, math.MaxInt64)) {
		return math.MaxInt64
	}
	return uint64(t.UnixNano())
}

// timePrefix is the 16-hex-char sortable prefix of an audit ID for time t.
func timePrefix(n uint64) string {
	var b [8]byte
	binary.BigEndian.PutUint64(b[:], n)
	return hex.EncodeToString(b[:])
}

// newAuditID returns a time-sortable ID: 8-byte big-endian unix nanos + 4 random bytes, hex.
func newAuditID(t time.Time) (string, error) {
	r, err := randHex(4)
	if err != nil {
		return "", err
	}
	return timePrefix(nanos(t)) + r, nil
}

func putAuditTx(tx *bolt.Tx, dek []byte, e AuditEvent) error {
	if e.Time.IsZero() {
		e.Time = time.Now().UTC()
	}
	e.Time = e.Time.UTC()
	if e.ID == "" {
		id, err := newAuditID(e.Time)
		if err != nil {
			return err
		}
		e.ID = id
	}
	raw, err := json.Marshal(e)
	if err != nil {
		return err
	}
	sealed, err := crypto.Seal(dek, raw, aadAudit(e.ID))
	if err != nil {
		return err
	}
	return tx.Bucket(bAudit).Put([]byte(e.ID), sealed)
}

func openAudit(dek []byte, id string, sealed []byte) (AuditEvent, error) {
	var e AuditEvent
	raw, err := crypto.Open(dek, sealed, aadAudit(id))
	if err != nil {
		return e, fmt.Errorf("store: decrypt audit event: %w", err)
	}
	if err := json.Unmarshal(raw, &e); err != nil {
		return e, fmt.Errorf("store: corrupt audit event: %w", err)
	}
	return e, nil
}

// AppendAudit stores an audit event (sealed as a whole). ID and Time are set if empty.
func (s *Store) AppendAudit(e AuditEvent) error {
	dek, release, err := s.acquireDEK()
	if err != nil {
		return err
	}
	defer release()
	return s.db.Update(func(tx *bolt.Tx) error { return putAuditTx(tx, dek, e) })
}

func (f AuditFilter) match(e AuditEvent) bool {
	if !f.Since.IsZero() && e.Time.Before(f.Since) {
		return false
	}
	if !f.Until.IsZero() && e.Time.After(f.Until) {
		return false
	}
	if f.User != "" && e.User != f.User {
		return false
	}
	if f.Token != "" && e.TokenID != f.Token && e.TokenLabel != f.Token {
		return false
	}
	if f.Workspace != "" && e.Workspace != f.Workspace {
		return false
	}
	if f.Key != "" && e.Key != f.Key {
		return false
	}
	if f.Action != "" {
		if p, ok := strings.CutSuffix(f.Action, "*"); ok {
			if !strings.HasPrefix(e.Action, p) {
				return false
			}
		} else if e.Action != f.Action {
			return false
		}
	}
	if f.Result != "" && e.Result != f.Result {
		return false
	}
	return true
}

// QueryAudit returns events matching f, newest first. The time range is
// applied on the sortable ID before decrypting; other filters after.
func (s *Store) QueryAudit(f AuditFilter) ([]AuditEvent, error) {
	dek, release, err := s.acquireDEK()
	if err != nil {
		return nil, err
	}
	defer release()
	limit := f.Limit
	if limit <= 0 {
		limit = defaultAuditMax
	}
	out := []AuditEvent{}
	err = s.db.View(func(tx *bolt.Tx) error {
		c := tx.Bucket(bAudit).Cursor()
		var k, v []byte
		if f.Until.IsZero() {
			k, v = c.Last()
		} else {
			// First key after every ID of time Until, then step back.
			k, _ = c.Seek([]byte(timePrefix(nanos(f.Until) + 1)))
			if k == nil {
				k, v = c.Last()
			} else {
				k, v = c.Prev()
			}
		}
		lower := ""
		if !f.Since.IsZero() {
			lower = timePrefix(nanos(f.Since))
		}
		for ; k != nil && len(out) < limit; k, v = c.Prev() {
			if lower != "" && string(k) < lower {
				break
			}
			e, err := openAudit(dek, string(k), v)
			if err != nil {
				return err
			}
			if f.match(e) {
				out = append(out, e)
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// PruneAudit deletes events older than before and returns how many were removed.
func (s *Store) PruneAudit(before time.Time) (int, error) {
	if err := s.requireUnlocked(); err != nil {
		return 0, err
	}
	limit := timePrefix(nanos(before))
	n := 0
	err := s.db.Update(func(tx *bolt.Tx) error {
		ab := tx.Bucket(bAudit)
		var del [][]byte
		c := ab.Cursor()
		for k, _ := c.First(); k != nil && string(k) < limit; k, _ = c.Next() {
			del = append(del, clone(k))
		}
		for _, k := range del {
			if err := ab.Delete(k); err != nil {
				return err
			}
		}
		n = len(del)
		return nil
	})
	if err != nil {
		return 0, err
	}
	return n, nil
}
