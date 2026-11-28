package store

import (
	"strings"
	"time"

	bolt "go.etcd.io/bbolt"
)

// PutItems writes many items to one workspace in a single transaction: either all of them
// are stored or, on any error, none. Every item is validated first. Each item follows the
// rules of PutItem (new version, history kept, timestamps and version managed by the store).
// If a key appears more than once, the entries are applied in order, so the last one wins
// and each takes a version. The returned items are in the order given.
func (s *Store) PutItems(ws string, items []Item, by string) ([]*Item, error) {
	for i, it := range items {
		if err := ValidateItem(it); err != nil {
			return nil, invalid("item %d (%s): %s", i+1, it.Key, strings.TrimPrefix(err.Error(), ErrInvalid.Error()+": "))
		}
	}
	dek, release, err := s.acquireDEK()
	if err != nil {
		return nil, err
	}
	defer release()
	out := make([]*Item, 0, len(items))
	err = s.db.Update(func(tx *bolt.Tx) error {
		now := time.Now().UTC()
		for _, it := range items {
			saved, err := putTx(tx, dek, ws, it, by, now)
			if err != nil {
				return err
			}
			out = append(out, &saved)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}
