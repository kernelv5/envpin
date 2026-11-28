package mcp

import "testing"

func TestCommandAllowedEmptyEntryNeverMatches(t *testing.T) {
	for _, allow := range [][]string{{""}, {"   "}, {"", "  "}, {"\t"}} {
		if commandAllowed([]string{"whoami"}, allow) {
			t.Errorf("allowlist %q allowed an arbitrary command", allow)
		}
	}
	if !commandAllowed([]string{"npm", "test"}, []string{"", "npm test"}) {
		t.Error("valid entry next to an empty one stopped working")
	}
}
