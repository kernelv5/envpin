// Package store is envpin's encrypted bbolt database: workspaces, items with
// version history, users, tokens, settings and the audit log.
//
// Envelope encryption: a random data key (DEK) seals every item value, item
// description and audit event (AES-256-GCM, with additional authenticated data
// that binds each ciphertext to its location). The master key (KEK) only wraps
// the DEK. Keys, tags, type and timestamps stay in clear text so they can be
// indexed and searched.
package store

import (
	"encoding/hex"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"time"

	bolt "go.etcd.io/bbolt"
	boltErrors "go.etcd.io/bbolt/errors"

	"github.com/kernelv5/envpin/internal/crypto"
	"github.com/kernelv5/envpin/internal/secfile"
)

var (
	bMeta       = []byte("meta")
	bWorkspaces = []byte("workspaces")
	bItems      = []byte("items")
	bHistory    = []byte("history")
	bUsers      = []byte("users")
	bUserNames  = []byte("user_names")
	bTokens     = []byte("tokens")
	bTokenHash  = []byte("token_hashes")
	bSettings   = []byte("settings")
	bAudit      = []byte("audit")

	allBuckets = [][]byte{bMeta, bWorkspaces, bItems, bHistory, bUsers, bUserNames, bTokens, bTokenHash, bSettings, bAudit}

	keyDEK = []byte("dek")
	aadDEK = []byte("envpin-dek-v1")
)

// Store is the encrypted database. It is safe for concurrent use.
type Store struct {
	db *bolt.DB

	mu  sync.RWMutex // guards dek
	dek []byte
}

// Open opens (creating if needed) the database at path. The "default"
// workspace is created on first open. Items and audit events are unavailable
// until Unlock succeeds.
func Open(path string) (*Store, error) {
	if err := secfile.MkdirAll(filepath.Dir(path)); err != nil {
		return nil, fmt.Errorf("store: create data directory: %w", err)
	}
	db, err := bolt.Open(path, 0o600, &bolt.Options{Timeout: time.Second})
	if err != nil {
		if errors.Is(err, boltErrors.ErrTimeout) {
			return nil, fmt.Errorf("store: data file %s is in use by another ep server", path)
		}
		return nil, fmt.Errorf("store: open %s: %w", path, err)
	}
	if err := secfile.Restrict(path); err != nil {
		db.Close()
		return nil, fmt.Errorf("store: restrict permissions on %s: %w", path, err)
	}
	err = db.Update(func(tx *bolt.Tx) error {
		for _, b := range allBuckets {
			if _, err := tx.CreateBucketIfNotExists(b); err != nil {
				return err
			}
		}
		ws := tx.Bucket(bWorkspaces)
		if ws.Get([]byte(DefaultWorkspace)) == nil {
			if err := putWorkspaceTx(tx, DefaultWorkspace, time.Now().UTC()); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		db.Close()
		return nil, fmt.Errorf("store: initialise %s: %w", path, err)
	}
	return &Store{db: db}, nil
}

// Close wipes the in-memory data key and closes the database file.
func (s *Store) Close() error {
	s.mu.Lock()
	crypto.Wipe(s.dek)
	s.dek = nil
	s.mu.Unlock()
	return s.db.Close()
}

// IsInitialized reports whether a data key has been created (Unlock was
// successfully called at least once on this file).
func (s *Store) IsInitialized() (bool, error) {
	var ok bool
	err := s.db.View(func(tx *bolt.Tx) error {
		ok = tx.Bucket(bMeta).Get(keyDEK) != nil
		return nil
	})
	return ok, err
}

func checkKEK(kek []byte) error {
	if len(kek) != crypto.KeySize {
		return invalid("master key must be %d bytes", crypto.KeySize)
	}
	return nil
}

// Unlock unwraps the data key with the master key. On a fresh file it
// generates a random data key and stores it wrapped. A wrong master key
// returns ErrBadMasterKey.
func (s *Store) Unlock(kek []byte) error {
	if err := checkKEK(kek); err != nil {
		return err
	}
	var dek []byte
	err := s.db.Update(func(tx *bolt.Tx) error {
		mb := tx.Bucket(bMeta)
		wrapped := mb.Get(keyDEK)
		if wrapped == nil {
			d, err := crypto.NewKey()
			if err != nil {
				return err
			}
			w, err := crypto.Seal(kek, d, aadDEK)
			if err != nil {
				return err
			}
			if err := mb.Put(keyDEK, w); err != nil {
				return err
			}
			dek = d
			return nil
		}
		d, err := crypto.Open(kek, wrapped, aadDEK)
		if err != nil {
			if errors.Is(err, crypto.ErrDecrypt) {
				return ErrBadMasterKey
			}
			return err
		}
		dek = d
		return nil
	})
	if err != nil {
		return err
	}
	s.mu.Lock()
	crypto.Wipe(s.dek)
	s.dek = dek
	s.mu.Unlock()
	return nil
}

// acquireDEK returns the data key and a release func that must be called when
// the caller is done with it (Close waits for releases before wiping).
func (s *Store) acquireDEK() ([]byte, func(), error) {
	s.mu.RLock()
	if s.dek == nil {
		s.mu.RUnlock()
		return nil, nil, ErrLocked
	}
	return s.dek, s.mu.RUnlock, nil
}

func (s *Store) requireUnlocked() error {
	_, release, err := s.acquireDEK()
	if err != nil {
		return err
	}
	release()
	return nil
}

func reservedMeta(name string) bool { return strings.HasPrefix(name, "dek") }

// Rekey re-wraps the data key under newKEK and writes the given clear-text
// meta entries (for example the password-mode salt) in the same transaction.
// Item data is not re-encrypted. The store must be unlocked.
func (s *Store) Rekey(newKEK []byte, meta map[string][]byte) error {
	if err := checkKEK(newKEK); err != nil {
		return err
	}
	for name := range meta {
		if name == "" || reservedMeta(name) {
			return invalid("meta name %q is not allowed", name)
		}
	}
	dek, release, err := s.acquireDEK()
	if err != nil {
		return err
	}
	defer release()
	wrapped, err := crypto.Seal(newKEK, dek, aadDEK)
	if err != nil {
		return err
	}
	return s.db.Update(func(tx *bolt.Tx) error {
		mb := tx.Bucket(bMeta)
		if err := mb.Put(keyDEK, wrapped); err != nil {
			return err
		}
		for name, v := range meta {
			if err := mb.Put([]byte(name), clone(v)); err != nil {
				return err
			}
		}
		return nil
	})
}

// MetaGet reads a clear-text metadata entry. ErrNotFound if missing.
func (s *Store) MetaGet(name string) ([]byte, error) {
	if name == "" || reservedMeta(name) {
		return nil, ErrNotFound
	}
	var out []byte
	err := s.db.View(func(tx *bolt.Tx) error {
		v := tx.Bucket(bMeta).Get([]byte(name))
		if v == nil {
			return ErrNotFound
		}
		out = clone(v)
		return nil
	})
	return out, err
}

// MetaPut writes a clear-text, non-secret metadata entry. Names starting with
// "dek" are reserved.
func (s *Store) MetaPut(name string, v []byte) error {
	if name == "" || reservedMeta(name) {
		return invalid("meta name %q is not allowed", name)
	}
	return s.db.Update(func(tx *bolt.Tx) error {
		return tx.Bucket(bMeta).Put([]byte(name), clone(v))
	})
}

// GetSetting reads a clear-text setting.
func (s *Store) GetSetting(name string) (string, bool, error) {
	var (
		val string
		ok  bool
	)
	err := s.db.View(func(tx *bolt.Tx) error {
		if v := tx.Bucket(bSettings).Get([]byte(name)); v != nil {
			val, ok = string(v), true
		}
		return nil
	})
	return val, ok, err
}

// SetSetting writes a clear-text, non-secret setting.
func (s *Store) SetSetting(name, value string) error {
	if name == "" {
		return invalid("setting name is required")
	}
	return s.db.Update(func(tx *bolt.Tx) error {
		return tx.Bucket(bSettings).Put([]byte(name), []byte(value))
	})
}

func clone(b []byte) []byte {
	if b == nil {
		return []byte{}
	}
	return append([]byte(nil), b...)
}

func randHex(nBytes int) (string, error) {
	b, err := crypto.RandomBytes(nBytes)
	if err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}
