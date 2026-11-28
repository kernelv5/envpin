package store

import (
	"fmt"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

var (
	wsNameRe    = regexp.MustCompile(`^[a-z0-9-]{1,64}$`)
	secretKeyRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	tagRe       = regexp.MustCompile(`^[a-z0-9_-]{1,64}$`)
	userNameRe  = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)
)

func invalid(format string, a ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, a...))
}

// ValidWorkspaceName checks a workspace name: lowercase letters, digits and '-', 1-64 chars.
func ValidWorkspaceName(name string) error {
	if !wsNameRe.MatchString(name) {
		return invalid("workspace name must be 1-64 characters of lowercase letters, digits and '-'")
	}
	return nil
}

func validUserName(name string) error {
	if !userNameRe.MatchString(name) {
		return invalid("user name must match [a-z0-9][a-z0-9._-]{0,63}")
	}
	return nil
}

// normalizeTags removes duplicates, keeping first-seen order. It never returns nil.
func normalizeTags(tags []string) []string {
	out := make([]string, 0, len(tags))
	seen := make(map[string]struct{}, len(tags))
	for _, t := range tags {
		if _, ok := seen[t]; ok {
			continue
		}
		seen[t] = struct{}{}
		out = append(out, t)
	}
	return out
}

// ValidateItem checks an item against SPEC section 3. The version and timestamps
// are managed by the store and are not checked.
func ValidateItem(it Item) error {
	switch it.Type {
	case TypeSecret:
		if len(it.Key) == 0 || len(it.Key) > 256 || !secretKeyRe.MatchString(it.Key) {
			return invalid("secret key must be a valid environment variable name ([A-Za-z_][A-Za-z0-9_]*, up to 256 characters)")
		}
	case TypeNote:
		n := utf8.RuneCountInString(it.Key)
		if n < 1 || n > 200 {
			return invalid("note title must be 1-200 characters")
		}
		if !utf8.ValidString(it.Key) {
			return invalid("note title must be valid UTF-8")
		}
		if strings.TrimSpace(it.Key) != it.Key {
			return invalid("note title must not start or end with spaces")
		}
		for _, r := range it.Key {
			if r == '/' {
				return invalid("note title must not contain '/'")
			}
			if unicode.IsControl(r) {
				return invalid("note title must not contain control characters")
			}
		}
	default:
		return invalid("type must be %q or %q", TypeSecret, TypeNote)
	}
	if it.Value == "" {
		return invalid("value is required")
	}
	if len(it.Value) > MaxValueBytes {
		return invalid("value exceeds the maximum of %d bytes", MaxValueBytes)
	}
	if it.Type == TypeSecret && strings.IndexByte(it.Value, 0) >= 0 {
		// Environment variables cannot hold NUL bytes, so such a secret could never be loaded or run.
		return invalid("secret value must not contain a NUL byte")
	}
	tags := normalizeTags(it.Tags)
	if len(tags) > MaxTags {
		return invalid("at most %d tags per item", MaxTags)
	}
	for _, t := range tags {
		if !tagRe.MatchString(t) {
			return invalid("tag %q must be 1-64 characters of lowercase letters, digits, '-' and '_'", t)
		}
	}
	if utf8.RuneCountInString(it.Description) > MaxDescription {
		return invalid("description exceeds %d characters", MaxDescription)
	}
	if it.ExpiresAt != nil && (it.ExpiresAt.Year() < 1 || it.ExpiresAt.Year() > 9999) {
		return invalid("expires_at year must be between 1 and 9999")
	}
	return nil
}
