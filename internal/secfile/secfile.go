// Package secfile writes files and directories readable only by the current user:
// mode 0600/0700 on Unix, a protected DACL granting only the current user on Windows.
package secfile

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// MkdirAll creates dir (and parents) and restricts dir itself to the current user.
func MkdirAll(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return restrictDir(dir)
}

// WriteFile atomically writes data to path with owner-only permissions.
// The parent directory is created (owner-only) if missing.
func WriteFile(path string, data []byte) error {
	dir := filepath.Dir(path)
	if _, err := os.Stat(dir); os.IsNotExist(err) {
		if err := MkdirAll(dir); err != nil {
			return err
		}
	}
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	ok := false
	defer func() {
		if !ok {
			tmp.Close()
			os.Remove(tmpName)
		}
	}()
	// Restrict before any content is written.
	if err := restrictFile(tmpName); err != nil {
		return fmt.Errorf("restrict permissions: %w", err)
	}
	if _, err := tmp.Write(data); err != nil {
		return err
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	ok = true
	return restrictFile(path)
}

// CreateFile writes data to path owner-only, but only if path does not exist yet;
// otherwise it returns an error satisfying errors.Is(err, os.ErrExist). The file
// appears atomically with its full content (hard link of a finished temp file), so
// concurrent creators cannot overwrite each other and readers never see a partial file.
func CreateFile(path string, data []byte) error {
	dir := filepath.Dir(path)
	if _, err := os.Stat(dir); os.IsNotExist(err) {
		if err := MkdirAll(dir); err != nil {
			return err
		}
	}
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := restrictFile(tmpName); err != nil {
		tmp.Close()
		return fmt.Errorf("restrict permissions: %w", err)
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	linkErr := os.Link(tmpName, path)
	if linkErr == nil || errors.Is(linkErr, os.ErrExist) {
		return linkErr
	}
	// File systems without hard links: fall back to an exclusive create.
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if err := restrictFile(path); err != nil {
		f.Close()
		os.Remove(path)
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		os.Remove(path)
		return err
	}
	return f.Close()
}

// Restrict applies owner-only permissions to an existing file.
func Restrict(path string) error { return restrictFile(path) }

// RestrictDir applies owner-only permissions to an existing directory.
func RestrictDir(path string) error { return restrictDir(path) }

// IsPrivate reports whether path is accessible only by the current user (best effort on Windows).
func IsPrivate(path string) (bool, error) { return isPrivate(path) }
