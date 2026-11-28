package store

import (
	"encoding/json"
	"fmt"
	"sort"
	"time"

	bolt "go.etcd.io/bbolt"
)

// Dump returns a complete, decrypted snapshot (one read transaction) for
// encrypted backups. Items include their history, oldest version first per key.
func (s *Store) Dump() (*Dump, error) {
	dek, release, err := s.acquireDEK()
	if err != nil {
		return nil, err
	}
	defer release()
	d := &Dump{
		Format:    dumpFormat,
		CreatedAt: time.Now().UTC(),
		Items:     map[string][]Item{},
		Settings:  map[string]string{},
	}
	err = s.db.View(func(tx *bolt.Tx) error {
		var err error
		if d.Workspaces, err = listWorkspacesTx(tx); err != nil {
			return err
		}
		for _, w := range d.Workspaces {
			items := []Item{}
			ib := tx.Bucket(bItems).Bucket([]byte(w.Name))
			if ib != nil {
				c := ib.Cursor()
				for k, _ := c.First(); k != nil; k, _ = c.Next() {
					recs, err := versionsTx(tx, w.Name, string(k))
					if err != nil {
						return err
					}
					// versionsTx is newest first and capped; emit oldest first.
					for i := len(recs) - 1; i >= 0; i-- {
						it, err := openRec(dek, w.Name, string(k), recs[i])
						if err != nil {
							return err
						}
						items = append(items, it)
					}
				}
			}
			d.Items[w.Name] = items
		}
		if err := tx.Bucket(bUsers).ForEach(func(_, v []byte) error {
			u, err := decodeUser(v)
			if err != nil {
				return err
			}
			d.Users = append(d.Users, *u)
			return nil
		}); err != nil {
			return err
		}
		sort.Slice(d.Users, func(i, j int) bool { return d.Users[i].Name < d.Users[j].Name })
		if d.Tokens, err = listTokensTx(tx, ""); err != nil {
			return err
		}
		if err := tx.Bucket(bSettings).ForEach(func(k, v []byte) error {
			d.Settings[string(k)] = string(v)
			return nil
		}); err != nil {
			return err
		}
		return tx.Bucket(bAudit).ForEach(func(k, v []byte) error {
			e, err := openAudit(dek, string(k), v)
			if err != nil {
				return err
			}
			d.Audit = append(d.Audit, e)
			return nil
		})
	})
	if err != nil {
		return nil, err
	}
	return d, nil
}

// ReplaceAll wipes every record (the wrapped data key and meta entries are
// kept) and writes d, re-encrypted with this store's data key, in one
// transaction. Versions and IDs are preserved. On any error nothing changes.
func (s *Store) ReplaceAll(d *Dump) error {
	if d == nil {
		return invalid("no data to restore")
	}
	if d.Format != dumpFormat {
		return invalid("unsupported backup format %d", d.Format)
	}
	dek, release, err := s.acquireDEK()
	if err != nil {
		return err
	}
	defer release()

	// Validate everything first so a bad dump fails before any write.
	known := map[string]bool{DefaultWorkspace: true}
	for _, w := range d.Workspaces {
		if err := ValidWorkspaceName(w.Name); err != nil {
			return err
		}
		known[w.Name] = true
	}
	groups := map[string]map[string][]Item{}
	for ws, items := range d.Items {
		if !known[ws] {
			return invalid("items refer to unknown workspace %q", ws)
		}
		g := map[string][]Item{}
		for _, it := range items {
			if err := ValidateItem(it); err != nil {
				return fmt.Errorf("item %q in %q: %w", it.Key, ws, err)
			}
			if it.Version < 1 {
				return invalid("item %q in %q has no version", it.Key, ws)
			}
			g[it.Key] = append(g[it.Key], it)
		}
		for k := range g {
			v := g[k]
			sort.SliceStable(v, func(i, j int) bool { return v[i].Version < v[j].Version })
			for i := 1; i < len(v); i++ {
				if v[i].Version == v[i-1].Version {
					return invalid("item %q in %q has duplicate version %d", k, ws, v[i].Version)
				}
			}
			if len(v) > MaxVersions {
				v = v[len(v)-MaxVersions:]
			}
			g[k] = v
		}
		groups[ws] = g
	}
	userIDs := map[string]bool{}
	userNames := map[string]bool{}
	for i := range d.Users {
		u := &d.Users[i]
		if err := validateUser(u); err != nil {
			return err
		}
		if u.ID == "" {
			return invalid("user %q has no id", u.Name)
		}
		if userIDs[u.ID] || userNames[u.Name] {
			return fmt.Errorf("%w: duplicate user %q", ErrExists, u.Name)
		}
		userIDs[u.ID], userNames[u.Name] = true, true
	}
	hashes := map[string]bool{}
	tokIDs := map[string]bool{}
	for _, t := range d.Tokens {
		if t.ID == "" || t.Hash == "" {
			return invalid("token without id or hash")
		}
		if !userIDs[t.UserID] {
			return invalid("token %q refers to an unknown user", t.ID)
		}
		if hashes[t.Hash] || tokIDs[t.ID] {
			return fmt.Errorf("%w: duplicate token %q", ErrExists, t.ID)
		}
		hashes[t.Hash], tokIDs[t.ID] = true, true
	}

	return s.db.Update(func(tx *bolt.Tx) error {
		for _, name := range [][]byte{bWorkspaces, bItems, bHistory, bUsers, bUserNames, bTokens, bTokenHash, bSettings, bAudit} {
			if err := tx.DeleteBucket(name); err != nil {
				return err
			}
			if _, err := tx.CreateBucket(name); err != nil {
				return err
			}
		}
		created := map[string]bool{}
		for _, w := range d.Workspaces {
			if err := putWorkspaceTx(tx, w.Name, w.CreatedAt); err != nil {
				return err
			}
			created[w.Name] = true
		}
		if !created[DefaultWorkspace] {
			if err := putWorkspaceTx(tx, DefaultWorkspace, time.Now()); err != nil {
				return err
			}
		}
		for ws, g := range groups {
			wb := tx.Bucket(bItems).Bucket([]byte(ws))
			hb := tx.Bucket(bHistory)
			for key, vers := range g {
				for i, it := range vers {
					rec, err := sealRec(dek, ws, it)
					if err != nil {
						return err
					}
					raw, err := json.Marshal(rec)
					if err != nil {
						return err
					}
					if i == len(vers)-1 {
						err = wb.Put([]byte(key), raw)
					} else {
						err = hb.Put(histKey(ws, key, it.Version), raw)
					}
					if err != nil {
						return err
					}
				}
			}
		}
		for i := range d.Users {
			u := d.Users[i]
			u.CreatedAt = u.CreatedAt.UTC()
			if err := tx.Bucket(bUserNames).Put([]byte(u.Name), []byte(u.ID)); err != nil {
				return err
			}
			if err := putUserTx(tx, &u); err != nil {
				return err
			}
		}
		for i := range d.Tokens {
			t := d.Tokens[i]
			if err := tx.Bucket(bTokenHash).Put([]byte(t.Hash), []byte(t.ID)); err != nil {
				return err
			}
			if err := putTokenTx(tx, &t); err != nil {
				return err
			}
		}
		for k, v := range d.Settings {
			if err := tx.Bucket(bSettings).Put([]byte(k), []byte(v)); err != nil {
				return err
			}
		}
		for _, e := range d.Audit {
			if err := putAuditTx(tx, dek, e); err != nil {
				return err
			}
		}
		return nil
	})
}
