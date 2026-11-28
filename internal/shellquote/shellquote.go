// Package shellquote renders environment assignments as shell code that is safe to eval.
// It is the only place that may build code evaluated by the shell hooks.
//
// bash/zsh: values are single-quoted; an embedded ' becomes '\”. Nothing inside
// single quotes is expanded, so $, `, \, ", newlines and globs are literal.
//
// PowerShell: values are emitted as base64 of their UTF-8 bytes and decoded in the
// shell. This avoids PowerShell's five single-quote characters (' ‘ ’ ‚ ‛) and the
// console code page, which would otherwise mangle non-ASCII text in Windows PowerShell 5.1.
package shellquote

import (
	"encoding/base64"
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// Shell identifies a supported shell dialect.
type Shell string

const (
	Bash       Shell = "bash"
	Zsh        Shell = "zsh"
	PowerShell Shell = "powershell"
)

// ParseShell accepts bash, zsh, powershell and pwsh (case-insensitive).
func ParseShell(s string) (Shell, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "bash", "sh":
		return Bash, nil
	case "zsh":
		return Zsh, nil
	case "powershell", "pwsh", "ps":
		return PowerShell, nil
	}
	return "", fmt.Errorf("unsupported shell %q (use bash, zsh or powershell)", s)
}

var keyRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// ValidKey reports whether k is a valid environment variable name.
func ValidKey(k string) bool { return keyRe.MatchString(k) }

// ErrBadKey and ErrNUL are returned for names/values that cannot be exported safely.
var (
	ErrBadKey = errors.New("invalid environment variable name")
	ErrNUL    = errors.New("value contains a NUL byte and cannot be stored in the environment")
)

// Quote returns value as a single shell word for bash/zsh, or a PowerShell expression.
func Quote(sh Shell, value string) string {
	if sh == PowerShell {
		return "[Text.Encoding]::UTF8.GetString([Convert]::FromBase64String('" +
			base64.StdEncoding.EncodeToString([]byte(value)) + "'))"
	}
	return "'" + strings.ReplaceAll(value, "'", `'\''`) + "'"
}

// Export returns one line of shell code that sets key=value in the current session.
func Export(sh Shell, key, value string) (string, error) {
	if !ValidKey(key) {
		return "", ErrBadKey
	}
	if strings.ContainsRune(value, 0) {
		return "", ErrNUL
	}
	if sh == PowerShell {
		return "$env:" + key + " = " + Quote(sh, value), nil
	}
	return "export " + key + "=" + Quote(sh, value), nil
}

// Unset returns one line of shell code that removes key from the current session.
func Unset(sh Shell, key string) (string, error) {
	if !ValidKey(key) {
		return "", ErrBadKey
	}
	if sh == PowerShell {
		return "Remove-Item -LiteralPath Env:" + key + " -ErrorAction SilentlyContinue", nil
	}
	return "unset " + key, nil
}
