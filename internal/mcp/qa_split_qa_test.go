package mcp

import (
	"math/rand"
	"strings"
	"testing"
)

// QA: splitCommand must never panic and never produce an empty argv[0]; the allowlist
// must only ever match when argv[0] equals the first allowlist word exactly.
func TestQASplitAndAllowlistRandom(t *testing.T) {
	alphabet := []rune("ab \t\n\r'\"\\;&|$`()<>*?\x00é")
	rng := rand.New(rand.NewSource(13))
	for i := 0; i < 20000; i++ {
		n := rng.Intn(24)
		var sb strings.Builder
		for j := 0; j < n; j++ {
			sb.WriteRune(alphabet[rng.Intn(len(alphabet))])
		}
		for _, posix := range []bool{true, false} {
			argv, err := splitCommand(sb.String(), posix)
			if err != nil {
				continue
			}
			if len(argv) == 0 || argv[0] == "" {
				t.Fatalf("empty argv for %q", sb.String())
			}
			if strings.ContainsRune(sb.String(), 0) {
				t.Fatalf("NUL accepted in %q", sb.String())
			}
			if commandAllowed(argv, []string{"ab"}) && argv[0] != "ab" {
				t.Fatalf("allowlist matched argv[0]=%q for %q", argv[0], sb.String())
			}
		}
	}
}

func TestQAAllowlistMetacharacterWords(t *testing.T) {
	for _, c := range []string{"npm;", "npm&&x", "npm|x", "npm$(x)", "npm`x`", "npmx", "./npm", "/usr/bin/npm", "npm\\;"} {
		argv, err := splitCommand(c+" test", true)
		if err != nil {
			continue
		}
		if commandAllowed(argv, []string{"npm"}) {
			t.Errorf("%q must not match allowlist npm (argv=%q)", c, argv)
		}
	}
	argv, _ := splitCommand("npm test; whoami", true)
	if commandAllowed(argv, []string{"npm test"}) != false {
		// argv = npm, "test;", whoami: second word is "test;" not "test"
		t.Errorf("npm test; whoami matched 'npm test'")
	}
}
