package crypto

import (
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/kernelv5/envpin/internal/secfile"
)

// LoadOrCreateKeyFile reads the master key at path, or creates a new random
// 256-bit key there (hex, owner-only permissions) if the file does not exist.
func LoadOrCreateKeyFile(path string) (key []byte, created bool, err error) {
	if _, statErr := os.Stat(path); statErr == nil {
		k, err := ReadKeyFile(path)
		return k, false, err
	} else if !errors.Is(statErr, os.ErrNotExist) {
		return nil, false, statErr
	}
	k, err := NewKey()
	if err != nil {
		return nil, false, err
	}
	data := []byte(hex.EncodeToString(k) + "\n")
	defer Wipe(data)
	if err := secfile.CreateFile(path, data); err != nil {
		Wipe(k)
		if errors.Is(err, os.ErrExist) {
			// Another process created it first: use theirs.
			existing, err := ReadKeyFile(path)
			return existing, false, err
		}
		return nil, false, err
	}
	return k, true, nil
}

// WriteKeyFile stores key as 64 hex characters with owner-only permissions.
func WriteKeyFile(path string, key []byte) error {
	if len(key) != KeySize {
		return fmt.Errorf("key must be %d bytes", KeySize)
	}
	data := []byte(hex.EncodeToString(key) + "\n")
	defer Wipe(data)
	return secfile.WriteFile(path, data)
}

// ReadKeyFile reads a 256-bit key stored as exactly 32 raw bytes, 64 hex characters,
// or base64 (standard or URL alphabet, padded or not) of 32 bytes.
func ReadKeyFile(path string) ([]byte, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	defer Wipe(raw)
	return ParseKey(raw)
}

// ParseKey decodes key material in any format accepted by ReadKeyFile.
func ParseKey(raw []byte) ([]byte, error) {
	if len(raw) == KeySize {
		k := make([]byte, KeySize)
		copy(k, raw)
		return k, nil
	}
	s := strings.TrimSpace(string(raw))
	if len(s) == 2*KeySize {
		if k, err := hex.DecodeString(s); err == nil {
			return k, nil
		}
	}
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		if k, err := enc.DecodeString(s); err == nil && len(k) == KeySize {
			return k, nil
		}
	}
	return nil, errors.New("key file must contain a 256-bit key: 32 raw bytes, 64 hex characters, or base64")
}
