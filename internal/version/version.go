// Package version holds build metadata and the client/server compatibility rule.
package version

import (
	"fmt"
	"strconv"
	"strings"
)

// Set at build time with -ldflags "-X github.com/kernelv5/envpin/internal/version.Version=...".
var (
	Version = "1.0.0"
	Commit  = "none"
	Date    = "unknown"
)

const (
	// API is the REST API version, also used in the URL path.
	API = "v1"
	// MinCLI is the oldest CLI version this server supports.
	MinCLI = "1.0.0"
)

// Semver is a parsed MAJOR.MINOR.PATCH version. Pre-release and build suffixes are ignored.
type Semver struct{ Major, Minor, Patch int }

func (v Semver) String() string { return fmt.Sprintf("%d.%d.%d", v.Major, v.Minor, v.Patch) }

// Less reports whether v sorts before o.
func (v Semver) Less(o Semver) bool {
	if v.Major != o.Major {
		return v.Major < o.Major
	}
	if v.Minor != o.Minor {
		return v.Minor < o.Minor
	}
	return v.Patch < o.Patch
}

// Parse accepts "1.2.3", "v1.2.3", "1.2.3-rc1" and "1.2.3+meta".
func Parse(s string) (Semver, error) {
	s = strings.TrimPrefix(strings.TrimSpace(s), "v")
	if i := strings.IndexAny(s, "-+"); i >= 0 {
		s = s[:i]
	}
	parts := strings.Split(s, ".")
	if len(parts) != 3 {
		return Semver{}, fmt.Errorf("invalid version %q", s)
	}
	var n [3]int
	for i, p := range parts {
		v, err := strconv.Atoi(p)
		if err != nil || v < 0 {
			return Semver{}, fmt.Errorf("invalid version %q", s)
		}
		n[i] = v
	}
	return Semver{n[0], n[1], n[2]}, nil
}

// Compatible reports whether a CLI at version client can talk to a server at version server
// that requires at least minCLI. The message explains any incompatibility.
func Compatible(client, server, minCLI string) (bool, string) {
	c, err := Parse(client)
	if err != nil {
		return false, "cannot parse client version " + client
	}
	s, err := Parse(server)
	if err != nil {
		return false, "cannot parse server version " + server
	}
	if c.Major != s.Major {
		return false, fmt.Sprintf("client major version %d differs from server major version %d", c.Major, s.Major)
	}
	if minCLI != "" {
		m, err := Parse(minCLI)
		if err != nil {
			return false, "cannot parse server min_cli " + minCLI
		}
		if c.Less(m) {
			return false, fmt.Sprintf("client %s is older than the server's minimum CLI version %s; please upgrade", c, m)
		}
	}
	return true, ""
}
