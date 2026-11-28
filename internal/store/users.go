package store

import (
	"encoding/json"
	"fmt"
	"sort"
	"time"

	bolt "go.etcd.io/bbolt"
)

func validateUser(u *User) error {
	if err := validUserName(u.Name); err != nil {
		return err
	}
	if u.Role != RoleAdmin && u.Role != RoleUser {
		return invalid("role must be %q or %q", RoleAdmin, RoleUser)
	}
	for ws, g := range u.Grants {
		if g != GrantRead && g != GrantReadWrite {
			return invalid("grant for workspace %q must be %q or %q", ws, GrantRead, GrantReadWrite)
		}
	}
	return nil
}

func decodeUser(raw []byte) (*User, error) {
	var u User
	if err := json.Unmarshal(raw, &u); err != nil {
		return nil, fmt.Errorf("store: corrupt user record: %w", err)
	}
	return &u, nil
}

func putUserTx(tx *bolt.Tx, u *User) error {
	raw, err := json.Marshal(u)
	if err != nil {
		return err
	}
	return tx.Bucket(bUsers).Put([]byte(u.ID), raw)
}

// CreateUser stores a new user. ID ("u_"+16 hex) and CreatedAt are set if empty.
// Names are unique (ErrExists).
func (s *Store) CreateUser(u *User) error {
	if err := validateUser(u); err != nil {
		return err
	}
	id, created := u.ID, u.CreatedAt
	if id == "" {
		h, err := randHex(8)
		if err != nil {
			return err
		}
		id = "u_" + h
	}
	if created.IsZero() {
		created = time.Now().UTC()
	}
	nu := *u
	nu.ID, nu.CreatedAt = id, created.UTC()
	nu.Grants = cloneGrants(u.Grants)
	err := s.db.Update(func(tx *bolt.Tx) error {
		if tx.Bucket(bUsers).Get([]byte(id)) != nil {
			return fmt.Errorf("%w: user id %q", ErrExists, id)
		}
		names := tx.Bucket(bUserNames)
		if names.Get([]byte(nu.Name)) != nil {
			return fmt.Errorf("%w: user %q", ErrExists, nu.Name)
		}
		if err := names.Put([]byte(nu.Name), []byte(id)); err != nil {
			return err
		}
		return putUserTx(tx, &nu)
	})
	if err != nil {
		return err
	}
	u.ID, u.CreatedAt = nu.ID, nu.CreatedAt
	return nil
}

func cloneGrants(g map[string]string) map[string]string {
	if g == nil {
		return nil
	}
	out := make(map[string]string, len(g))
	for k, v := range g {
		out[k] = v
	}
	return out
}

// GetUser returns a user by ID.
func (s *Store) GetUser(id string) (*User, error) {
	var out *User
	err := s.db.View(func(tx *bolt.Tx) error {
		raw := tx.Bucket(bUsers).Get([]byte(id))
		if raw == nil {
			return fmt.Errorf("%w: user", ErrNotFound)
		}
		var err error
		out, err = decodeUser(raw)
		return err
	})
	return out, err
}

// GetUserByName returns a user by name.
func (s *Store) GetUserByName(name string) (*User, error) {
	var out *User
	err := s.db.View(func(tx *bolt.Tx) error {
		id := tx.Bucket(bUserNames).Get([]byte(name))
		if id == nil {
			return fmt.Errorf("%w: user %q", ErrNotFound, name)
		}
		raw := tx.Bucket(bUsers).Get(id)
		if raw == nil {
			return fmt.Errorf("%w: user %q", ErrNotFound, name)
		}
		var err error
		out, err = decodeUser(raw)
		return err
	})
	return out, err
}

// ListUsers returns all users sorted by name.
func (s *Store) ListUsers() ([]User, error) {
	out := []User{}
	err := s.db.View(func(tx *bolt.Tx) error {
		return tx.Bucket(bUsers).ForEach(func(_, v []byte) error {
			u, err := decodeUser(v)
			if err != nil {
				return err
			}
			out = append(out, *u)
			return nil
		})
	})
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, err
}

// UpdateUser overwrites an existing user (matched by ID). CreatedAt is kept.
// A name change keeps the uniqueness index consistent.
func (s *Store) UpdateUser(u *User) error {
	if err := validateUser(u); err != nil {
		return err
	}
	return s.db.Update(func(tx *bolt.Tx) error {
		raw := tx.Bucket(bUsers).Get([]byte(u.ID))
		if raw == nil {
			return fmt.Errorf("%w: user", ErrNotFound)
		}
		old, err := decodeUser(raw)
		if err != nil {
			return err
		}
		names := tx.Bucket(bUserNames)
		if old.Name != u.Name {
			if names.Get([]byte(u.Name)) != nil {
				return fmt.Errorf("%w: user %q", ErrExists, u.Name)
			}
			if err := names.Delete([]byte(old.Name)); err != nil {
				return err
			}
			if err := names.Put([]byte(u.Name), []byte(u.ID)); err != nil {
				return err
			}
		}
		nu := *u
		nu.CreatedAt = old.CreatedAt
		nu.Grants = cloneGrants(u.Grants)
		return putUserTx(tx, &nu)
	})
}

// DeleteUser removes a user and all of the user's tokens.
func (s *Store) DeleteUser(id string) error {
	return s.db.Update(func(tx *bolt.Tx) error {
		ub := tx.Bucket(bUsers)
		raw := ub.Get([]byte(id))
		if raw == nil {
			return fmt.Errorf("%w: user", ErrNotFound)
		}
		u, err := decodeUser(raw)
		if err != nil {
			return err
		}
		toks, err := listTokensTx(tx, id)
		if err != nil {
			return err
		}
		for _, t := range toks {
			if err := deleteTokenTx(tx, &t); err != nil {
				return err
			}
		}
		if err := tx.Bucket(bUserNames).Delete([]byte(u.Name)); err != nil {
			return err
		}
		return ub.Delete([]byte(id))
	})
}

// ---- tokens ----

func decodeToken(raw []byte) (*Token, error) {
	var t Token
	if err := json.Unmarshal(raw, &t); err != nil {
		return nil, fmt.Errorf("store: corrupt token record: %w", err)
	}
	return &t, nil
}

func putTokenTx(tx *bolt.Tx, t *Token) error {
	raw, err := json.Marshal(t)
	if err != nil {
		return err
	}
	return tx.Bucket(bTokens).Put([]byte(t.ID), raw)
}

func listTokensTx(tx *bolt.Tx, userID string) ([]Token, error) {
	out := []Token{}
	err := tx.Bucket(bTokens).ForEach(func(_, v []byte) error {
		t, err := decodeToken(v)
		if err != nil {
			return err
		}
		if userID == "" || t.UserID == userID {
			out = append(out, *t)
		}
		return nil
	})
	sort.Slice(out, func(i, j int) bool {
		if !out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].CreatedAt.Before(out[j].CreatedAt)
		}
		return out[i].ID < out[j].ID
	})
	return out, err
}

func deleteTokenTx(tx *bolt.Tx, t *Token) error {
	if err := tx.Bucket(bTokenHash).Delete([]byte(t.Hash)); err != nil {
		return err
	}
	return tx.Bucket(bTokens).Delete([]byte(t.ID))
}

// CreateToken stores a token. ID ("tok_"+16 hex) and CreatedAt are set if
// empty. The hash must be unique and the owning user must exist.
func (s *Store) CreateToken(t *Token) error {
	if t.Hash == "" {
		return invalid("token hash is required")
	}
	if t.UserID == "" {
		return invalid("token user is required")
	}
	id, created := t.ID, t.CreatedAt
	if id == "" {
		h, err := randHex(8)
		if err != nil {
			return err
		}
		id = "tok_" + h
	}
	if created.IsZero() {
		created = time.Now().UTC()
	}
	nt := *t
	nt.ID, nt.CreatedAt = id, created.UTC()
	nt.Workspaces = append([]string(nil), t.Workspaces...)
	err := s.db.Update(func(tx *bolt.Tx) error {
		if tx.Bucket(bUsers).Get([]byte(nt.UserID)) == nil {
			return fmt.Errorf("%w: user for token", ErrNotFound)
		}
		if tx.Bucket(bTokens).Get([]byte(id)) != nil {
			return fmt.Errorf("%w: token id", ErrExists)
		}
		hb := tx.Bucket(bTokenHash)
		if hb.Get([]byte(nt.Hash)) != nil {
			return fmt.Errorf("%w: token hash", ErrExists)
		}
		if err := hb.Put([]byte(nt.Hash), []byte(id)); err != nil {
			return err
		}
		return putTokenTx(tx, &nt)
	})
	if err != nil {
		return err
	}
	t.ID, t.CreatedAt = nt.ID, nt.CreatedAt
	return nil
}

// GetToken returns a token by ID.
func (s *Store) GetToken(id string) (*Token, error) {
	var out *Token
	err := s.db.View(func(tx *bolt.Tx) error {
		raw := tx.Bucket(bTokens).Get([]byte(id))
		if raw == nil {
			return fmt.Errorf("%w: token", ErrNotFound)
		}
		var err error
		out, err = decodeToken(raw)
		return err
	})
	return out, err
}

// GetTokenByHash looks a token up by the SHA-256 hash of its plain text.
func (s *Store) GetTokenByHash(hash string) (*Token, error) {
	var out *Token
	err := s.db.View(func(tx *bolt.Tx) error {
		id := tx.Bucket(bTokenHash).Get([]byte(hash))
		if id == nil {
			return fmt.Errorf("%w: token", ErrNotFound)
		}
		raw := tx.Bucket(bTokens).Get(id)
		if raw == nil {
			return fmt.Errorf("%w: token", ErrNotFound)
		}
		var err error
		out, err = decodeToken(raw)
		return err
	})
	return out, err
}

// ListTokens returns the tokens of a user ("" = all users), sorted by CreatedAt.
func (s *Store) ListTokens(userID string) ([]Token, error) {
	var out []Token
	err := s.db.View(func(tx *bolt.Tx) error {
		var err error
		out, err = listTokensTx(tx, userID)
		return err
	})
	return out, err
}

// DeleteToken revokes a token.
func (s *Store) DeleteToken(id string) error {
	return s.db.Update(func(tx *bolt.Tx) error {
		raw := tx.Bucket(bTokens).Get([]byte(id))
		if raw == nil {
			return fmt.Errorf("%w: token", ErrNotFound)
		}
		t, err := decodeToken(raw)
		if err != nil {
			return err
		}
		return deleteTokenTx(tx, t)
	})
}

// TouchToken records the last time a token was used.
func (s *Store) TouchToken(id string, at time.Time) error {
	return s.db.Update(func(tx *bolt.Tx) error {
		raw := tx.Bucket(bTokens).Get([]byte(id))
		if raw == nil {
			return fmt.Errorf("%w: token", ErrNotFound)
		}
		t, err := decodeToken(raw)
		if err != nil {
			return err
		}
		at = at.UTC()
		t.LastUsedAt = &at
		return putTokenTx(tx, t)
	})
}
