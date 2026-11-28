// Package auth implements tokens, password logins, sessions, permissions,
// failed-auth rate limiting and first-run bootstrap.
package auth

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"regexp"

	"github.com/kernelv5/envpin/internal/crypto"
)

// TokenPrefix starts every API token.
const TokenPrefix = "epk_"

const tokenRandomBytes = 32

var tokenRe = regexp.MustCompile(`^epk_[A-Za-z0-9_-]{43}$`)

// NewToken returns a new token ("epk_" + base64url of 32 random bytes) and its SHA-256 hash.
// Only the hash may be stored; the plain token is shown once.
func NewToken() (plain, hash string, err error) {
	b, err := crypto.RandomBytes(tokenRandomBytes)
	if err != nil {
		return "", "", err
	}
	plain = TokenPrefix + base64.RawURLEncoding.EncodeToString(b)
	return plain, HashToken(plain), nil
}

// HashToken returns the hex SHA-256 of a token. Tokens carry 256 bits of entropy,
// so an unsalted fast hash is appropriate.
func HashToken(plain string) string {
	sum := sha256.Sum256([]byte(plain))
	return hex.EncodeToString(sum[:])
}

// LooksLikeToken reports whether s has the token format.
func LooksLikeToken(s string) bool { return tokenRe.MatchString(s) }
