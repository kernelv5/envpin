// Package unlock derives the master key (KEK) from the configured unlock mode,
// unlocks the store, and re-keys it (`ep server rekey`).
package unlock

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/kernelv5/envpin/internal/config"
	"github.com/kernelv5/envpin/internal/crypto"
	"github.com/kernelv5/envpin/internal/secfile"
	"github.com/kernelv5/envpin/internal/store"
)

// PasswordEnv supplies the master password non-interactively.
const PasswordEnv = "ENVPIN_MASTER_PASSWORD"

// NewPasswordEnv supplies the new master password for rekey non-interactively.
const NewPasswordEnv = "ENVPIN_NEW_MASTER_PASSWORD"

// Metadata names (clear text, non-secret) in the store's meta bucket.
const (
	metaSalt   = "kdf_salt"
	metaParams = "kdf_params"
)

// MinPasswordLength for a new master password.
const MinPasswordLength = 8

// Prompter reads a secret from the user. confirm asks twice and requires a match.
type Prompter func(label string, confirm bool) ([]byte, error)

// Options for Unlock and Rekey.
type Options struct {
	Prompt Prompter  // nil = non-interactive (env var only)
	Warn   io.Writer // warnings (e.g. key file permissions); may be nil
}

func (o Options) warnf(format string, a ...any) {
	if o.Warn != nil {
		fmt.Fprintf(o.Warn, "warning: "+format+"\n", a...)
	}
}

// DBPath returns the data file path for a server config.
func DBPath(cfg *config.Server) string { return filepath.Join(cfg.Storage.DataDir, "envpin.db") }

// Unlock derives the KEK for cfg's unlock mode and unlocks st.
func Unlock(st *store.Store, cfg *config.Server, o Options) error {
	kek, err := deriveKEK(st, cfg, o)
	if err != nil {
		return err
	}
	defer crypto.Wipe(kek)
	if err := st.Unlock(kek); err != nil {
		if errors.Is(err, store.ErrBadMasterKey) {
			if cfg.Unlock.Mode == config.UnlockPassword {
				return errors.New("wrong master password")
			}
			msg := fmt.Sprintf("master key in %s does not match the data in %s", cfg.Unlock.KeyFile, cfg.Storage.DataDir)
			if _, err := os.Stat(cfg.Unlock.KeyFile + ".new"); err == nil {
				msg += fmt.Sprintf(" (a re-key was interrupted: %s.new probably holds the right key; move it over %s)", cfg.Unlock.KeyFile, cfg.Unlock.KeyFile)
			}
			return errors.New(msg)
		}
		return err
	}
	return nil
}

func deriveKEK(st *store.Store, cfg *config.Server, o Options) ([]byte, error) {
	initialized, err := st.IsInitialized()
	if err != nil {
		return nil, err
	}
	switch cfg.Unlock.Mode {
	case config.UnlockKeyfile:
		path := cfg.Unlock.KeyFile
		if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) && initialized {
			// Never generate a fresh key over existing data: it could not decrypt it.
			return nil, fmt.Errorf("master key file %s is missing, but %s already holds encrypted data; restore the key file or point unlock.key_file at it", path, cfg.Storage.DataDir)
		}
		k, created, err := crypto.LoadOrCreateKeyFile(path)
		if err != nil {
			return nil, fmt.Errorf("master key file %s: %w", path, err)
		}
		if created {
			o.warnf("generated a new master key at %s (owner-only). Back it up: without it the data cannot be decrypted", path)
		} else if ok, err := secfile.IsPrivate(path); err == nil && !ok {
			o.warnf("master key file %s is readable by other users; restrict it to the owner", path)
		}
		return k, nil
	case config.UnlockPassword:
		var salt []byte
		params := crypto.DefaultKDF
		if initialized {
			salt, err = st.MetaGet(metaSalt)
			if err != nil {
				return nil, errors.New("password mode: no key-derivation salt in the data file (was it created in keyfile mode? use `ep server rekey --to password`)")
			}
			if raw, err := st.MetaGet(metaParams); err == nil {
				if err := json.Unmarshal(raw, &params); err != nil {
					return nil, fmt.Errorf("password mode: bad kdf parameters: %w", err)
				}
			}
			if err := params.Validate(); err != nil {
				return nil, fmt.Errorf("password mode: data file holds %w", err)
			}
		} else {
			if salt, err = crypto.NewSalt(); err != nil {
				return nil, err
			}
		}
		pw, err := readPassword(o, PasswordEnv, "Master password: ", !initialized)
		if err != nil {
			return nil, err
		}
		defer crypto.Wipe(pw)
		if !initialized {
			// Persist the salt before the data key exists, so a crash cannot leave data without its salt.
			if err := st.MetaPut(metaSalt, salt); err != nil {
				return nil, err
			}
			pj, _ := json.Marshal(params)
			if err := st.MetaPut(metaParams, pj); err != nil {
				return nil, err
			}
		}
		return crypto.DeriveKey(pw, salt, params), nil
	}
	return nil, fmt.Errorf("unknown unlock mode %q", cfg.Unlock.Mode)
}

func readPassword(o Options, env, label string, confirm bool) ([]byte, error) {
	if v := os.Getenv(env); v != "" {
		if confirm && len(v) < MinPasswordLength {
			return nil, fmt.Errorf("%s must be at least %d characters", env, MinPasswordLength)
		}
		return []byte(v), nil
	}
	if o.Prompt == nil {
		return nil, fmt.Errorf("master password required: set %s or run interactively", env)
	}
	pw, err := o.Prompt(label, confirm)
	if err != nil {
		return nil, err
	}
	if len(pw) == 0 {
		return nil, errors.New("empty password")
	}
	if confirm && len(pw) < MinPasswordLength {
		return nil, fmt.Errorf("password must be at least %d characters", MinPasswordLength)
	}
	return pw, nil
}

// RekeyRequest describes the target unlock mode.
type RekeyRequest struct {
	To      string // config.UnlockKeyfile or config.UnlockPassword
	KeyFile string // keyfile mode: existing key file to use, or where to create a new one (default: cfg.Unlock.KeyFile)
}

// Rekey unlocks st with the current settings, re-wraps only the data key under a new
// master key, and updates the config file. The server must not be running.
func Rekey(st *store.Store, cfg *config.Server, req RekeyRequest, o Options) (string, error) {
	if err := Unlock(st, cfg, o); err != nil {
		return "", err
	}
	switch req.To {
	case config.UnlockPassword:
		salt, err := crypto.NewSalt()
		if err != nil {
			return "", err
		}
		pw, err := readPassword(o, NewPasswordEnv, "New master password: ", true)
		if err != nil {
			return "", err
		}
		defer crypto.Wipe(pw)
		params := crypto.DefaultKDF
		kek := crypto.DeriveKey(pw, salt, params)
		defer crypto.Wipe(kek)
		pj, _ := json.Marshal(params)
		if err := st.Rekey(kek, map[string][]byte{metaSalt: salt, metaParams: pj}); err != nil {
			return "", err
		}
		cfg.Unlock.Mode = config.UnlockPassword
		if err := config.UpdateUnlock(cfg.Path, config.UnlockPassword, ""); err != nil {
			return "", fmt.Errorf("data re-keyed, but saving %s failed (set unlock.mode: password by hand): %w", cfg.Path, err)
		}
		return "Master key changed: unlock mode is now password. Start the server with the new password (or ENVPIN_MASTER_PASSWORD).", nil

	case config.UnlockKeyfile:
		target := req.KeyFile
		if target == "" {
			target = cfg.Unlock.KeyFile
		}
		target = config.ExpandHome(target)
		var kek []byte
		var err error
		useExisting := false
		if _, statErr := os.Stat(target); statErr == nil && req.KeyFile != "" {
			// The user brought their own key file.
			if kek, err = crypto.ReadKeyFile(target); err != nil {
				return "", err
			}
			useExisting = true
		} else if kek, err = crypto.NewKey(); err != nil {
			return "", err
		}
		defer crypto.Wipe(kek)
		pending := target
		if !useExisting {
			// Write the new key next to the target first; only replace the target after the data is re-keyed.
			pending = target + ".new"
			if err := crypto.WriteKeyFile(pending, kek); err != nil {
				return "", err
			}
		}
		if err := st.Rekey(kek, nil); err != nil {
			if !useExisting {
				os.Remove(pending)
			}
			return "", err
		}
		if !useExisting {
			if err := os.Rename(pending, target); err != nil {
				return "", fmt.Errorf("data re-keyed; the new key is in %s but could not be moved to %s: %w", pending, target, err)
			}
			_ = secfile.Restrict(target)
		}
		cfg.Unlock.Mode = config.UnlockKeyfile
		cfg.Unlock.KeyFile = target
		if err := config.UpdateUnlock(cfg.Path, config.UnlockKeyfile, target); err != nil {
			return "", fmt.Errorf("data re-keyed with %s, but saving %s failed: %w", target, cfg.Path, err)
		}
		return fmt.Sprintf("Master key changed: unlock mode is now keyfile (%s). Back up this file.", target), nil
	}
	return "", fmt.Errorf("--to must be %q or %q", config.UnlockKeyfile, config.UnlockPassword)
}
