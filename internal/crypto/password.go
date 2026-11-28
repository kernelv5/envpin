package crypto

import (
	"crypto/rand"
	"errors"
	"math/big"
	"strings"
)

// Character sets for GeneratePassword.
const (
	Letters = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ"
	Digits  = "0123456789"
	Symbols = "!@#$%^&*()-_=+[]{};:,.<>?/~"
)

// Password length bounds (SPEC 10).
const (
	MinPasswordLength = 8
	MaxPasswordLength = 128
)

// GeneratePassword returns a uniformly random password from the enabled character
// classes, guaranteeing at least one character of every enabled class.
func GeneratePassword(length int, letters, digits, symbols bool) (string, error) {
	if length < MinPasswordLength || length > MaxPasswordLength {
		return "", errors.New("password length must be between 8 and 128")
	}
	var classes []string
	if letters {
		classes = append(classes, Letters)
	}
	if digits {
		classes = append(classes, Digits)
	}
	if symbols {
		classes = append(classes, Symbols)
	}
	if len(classes) == 0 {
		return "", errors.New("enable at least one of letters, digits or symbols")
	}
	alphabet := strings.Join(classes, "")
	n := big.NewInt(int64(len(alphabet)))
	buf := make([]byte, length)
	// Rejection sampling keeps the distribution uniform over valid passwords.
	for attempt := 0; attempt < 1000; attempt++ {
		for i := range buf {
			r, err := rand.Int(rand.Reader, n)
			if err != nil {
				return "", err
			}
			buf[i] = alphabet[r.Int64()]
		}
		ok := true
		for _, c := range classes {
			if !strings.ContainsAny(string(buf), c) {
				ok = false
				break
			}
		}
		if ok {
			return string(buf), nil
		}
	}
	return "", errors.New("could not generate password")
}
