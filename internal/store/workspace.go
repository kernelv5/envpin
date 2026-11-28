package store

import (
	"encoding/json"
	"fmt"
	"time"

	bolt "go.etcd.io/bbolt"
)

type wsRec struct {
	CreatedAt time.Time `json:"created_at"`
}

// putWorkspaceTx registers a workspace and creates its item bucket.
func putWorkspaceTx(tx *bolt.Tx, name string, created time.Time) error {
	raw, err := json.Marshal(wsRec{CreatedAt: created.UTC()})
	if err != nil {
		return err
	}
	if err := tx.Bucket(bWorkspaces).Put([]byte(name), raw); err != nil {
		return err
	}
	_, err = tx.Bucket(bItems).CreateBucketIfNotExists([]byte(name))
	return err
}

func countKeys(b *bolt.Bucket) int {
	n := 0
	if b == nil {
		return 0
	}
	c := b.Cursor()
	for k, _ := c.First(); k != nil; k, _ = c.Next() {
		n++
	}
	return n
}

func listWorkspacesTx(tx *bolt.Tx) ([]Workspace, error) {
	var out []Workspace
	wb := tx.Bucket(bWorkspaces)
	ib := tx.Bucket(bItems)
	err := wb.ForEach(func(k, v []byte) error {
		var r wsRec
		if err := json.Unmarshal(v, &r); err != nil {
			return fmt.Errorf("store: corrupt workspace record: %w", err)
		}
		out = append(out, Workspace{Name: string(k), CreatedAt: r.CreatedAt, ItemCount: countKeys(ib.Bucket(k))})
		return nil
	})
	return out, err // bbolt iterates in byte order, i.e. sorted by name
}

// ListWorkspaces returns all workspaces sorted by name, with item counts.
func (s *Store) ListWorkspaces() ([]Workspace, error) {
	var out []Workspace
	err := s.db.View(func(tx *bolt.Tx) error {
		var err error
		out, err = listWorkspacesTx(tx)
		return err
	})
	return out, err
}

// WorkspaceExists reports whether a workspace exists.
func (s *Store) WorkspaceExists(name string) (bool, error) {
	var ok bool
	err := s.db.View(func(tx *bolt.Tx) error {
		ok = tx.Bucket(bWorkspaces).Get([]byte(name)) != nil
		return nil
	})
	return ok, err
}

// CreateWorkspace creates a workspace. ErrExists if it is already there.
func (s *Store) CreateWorkspace(name string) error {
	if err := ValidWorkspaceName(name); err != nil {
		return err
	}
	return s.db.Update(func(tx *bolt.Tx) error {
		if tx.Bucket(bWorkspaces).Get([]byte(name)) != nil {
			return fmt.Errorf("%w: workspace %q", ErrExists, name)
		}
		return putWorkspaceTx(tx, name, time.Now())
	})
}

// DeleteWorkspace removes a workspace. "default" cannot be deleted; a
// non-empty workspace needs force. The workspace's grant is removed from every user.
func (s *Store) DeleteWorkspace(name string, force bool) error {
	if name == DefaultWorkspace {
		return invalid("the %q workspace cannot be deleted", DefaultWorkspace)
	}
	return s.db.Update(func(tx *bolt.Tx) error {
		wb := tx.Bucket(bWorkspaces)
		if wb.Get([]byte(name)) == nil {
			return fmt.Errorf("%w: workspace %q", ErrNotFound, name)
		}
		ib := tx.Bucket(bItems)
		if countKeys(ib.Bucket([]byte(name))) > 0 && !force {
			return fmt.Errorf("%w: %q (use force to delete it with its items)", ErrNotEmpty, name)
		}
		if ib.Bucket([]byte(name)) != nil {
			if err := ib.DeleteBucket([]byte(name)); err != nil {
				return err
			}
		}
		if err := deleteHistoryPrefix(tx.Bucket(bHistory), []byte(name+"\x00")); err != nil {
			return err
		}
		if err := wb.Delete([]byte(name)); err != nil {
			return err
		}
		// Remove the grant from every user.
		ub := tx.Bucket(bUsers)
		type upd struct {
			k, v []byte
		}
		var updates []upd
		err := ub.ForEach(func(k, v []byte) error {
			var u User
			if err := json.Unmarshal(v, &u); err != nil {
				return fmt.Errorf("store: corrupt user record: %w", err)
			}
			if _, ok := u.Grants[name]; !ok {
				return nil
			}
			delete(u.Grants, name)
			raw, err := json.Marshal(u)
			if err != nil {
				return err
			}
			updates = append(updates, upd{clone(k), raw})
			return nil
		})
		if err != nil {
			return err
		}
		for _, u := range updates {
			if err := ub.Put(u.k, u.v); err != nil {
				return err
			}
		}
		return nil
	})
}

func deleteHistoryPrefix(hb *bolt.Bucket, prefix []byte) error {
	var keys [][]byte
	c := hb.Cursor()
	for k, _ := c.Seek(prefix); k != nil && hasPrefix(k, prefix); k, _ = c.Next() {
		keys = append(keys, clone(k))
	}
	for _, k := range keys {
		if err := hb.Delete(k); err != nil {
			return err
		}
	}
	return nil
}

func hasPrefix(b, p []byte) bool {
	return len(b) >= len(p) && string(b[:len(p)]) == string(p)
}
