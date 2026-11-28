package cli

import (
	"strings"
	"testing"

	"github.com/kernelv5/envpin/internal/shellquote"
	"github.com/kernelv5/envpin/internal/wire"
)

// QA (T11 round 2): bypass attempts of the D24 protected-name list, driven through buildLoadScript
// for all three shells and both OS rule sets.
func TestQAProtectedBypassAttempts(t *testing.T) {
	hostile := []string{
		"PATH", "Path", "path", "pAtH", "PATH ", " PATH", "PATH\n", "PATH\x00", "PATH\u200b", "P\u0410TH", "\uff30ATH",
		"\u017fHELLOPTS", "ENVPIN_X", "envpin_x", "Envpin_Server", "ENVPIN_", "ENVPIN-X", "ENVPIN__LOADED",
		"LD_PRELOAD", "ld_preload", "Ld_Library_Path", "DYLD_INSERT_LIBRARIES", "dyld_x",
		"BASH_FUNC_x%%", "BASH_FUNC_x", "bash_func_x", "BASH_FUNC_", "PROMPT_COMMAND", "prompt_command",
		"ComSpec", "COMSPEC", "comspec", "PSModulePath", "PATHEXT", "ps1", "PS4", "ps0", "Ifs", "zdotdir", "FPATH", "fpath", "cdpath",
		"BASH_ENV", "env", "ENV", "HISTFILE", "GLOBIGNORE", "SHELLOPTS", "BASHOPTS",
	}
	for _, goos := range []string{"linux", "windows"} {
		for _, sh := range []shellquote.Shell{shellquote.Bash, shellquote.Zsh, shellquote.PowerShell} {
			var vars []wire.EnvVar
			for _, k := range hostile {
				vars = append(vars, wire.EnvVar{Key: k, Value: "SECRETVALUE-" + k})
			}
			vars = append(vars, wire.EnvVar{Key: "OK_ONE", Value: "fine"})
			env := loadEnv{lookup: func(string) (string, bool) { return "", false }, goos: goos}
			script, keys, warns := buildLoadScript(sh, &wire.EnvResponse{Vars: vars, Script: "touch /tmp/x"}, "", env)
			if len(keys) != 1 || keys[0] != "OK_ONE" {
				t.Errorf("%s/%s: exported %v, want only OK_ONE", goos, sh, keys)
			}
			if strings.Contains(script, "SECRETVALUE") || strings.Contains(script, "touch") {
				t.Errorf("%s/%s: script carries a protected value or the server script:\n%s", goos, sh, script)
			}
			for _, w := range warns {
				if strings.Contains(w, "SECRETVALUE") {
					t.Errorf("%s/%s: warning leaks a value: %q", goos, sh, w)
				}
			}
			if len(warns) != len(hostile) {
				t.Errorf("%s/%s: %d warnings, want %d (one per skipped key)", goos, sh, len(warns), len(hostile))
			}
		}
	}
}

// Near misses that are legitimate secrets must still load (no over-blocking of ordinary names).
func TestQAProtectedNoOverblocking(t *testing.T) {
	for _, k := range []string{"PATHS", "MYPATH", "PATH_TO_KEY", "ENVPINS", "ENVPINX", "ENV_NAME", "LD", "LDAP_PASSWORD", "DYLD", "PSQL_PASSWORD", "PS5", "PROMPTS", "ENVIRONMENT", "IFS2", "HISTFILESIZE", "BASH_FUNCTION"} {
		if shellquote.ProtectedEnvName(k) {
			t.Errorf("%s is wrongly protected", k)
		}
	}
}

// ENVPIN_LOADED naming a protected or pre-existing variable must not let load overwrite it: only
// names that a hostile/spoofed server cannot add (they are protected) can be in it.
func TestQALoadedListCannotUnlockProtected(t *testing.T) {
	env := loadEnv{lookup: func(k string) (string, bool) { return "x", k == "HOME" }, goos: "linux"}
	vars := []wire.EnvVar{{Key: "PATH", Value: "/evil"}, {Key: "HOME", Value: "/evil"}, {Key: "ENVPIN_SERVER", Value: "http://evil"}}
	_, keys, warns := buildLoadScript(shellquote.Bash, &wire.EnvResponse{Vars: vars}, "PATH,ENVPIN_SERVER", env)
	if len(keys) != 0 {
		t.Fatalf("loaded %v despite protected/pre-existing; warns=%v", keys, warns)
	}
}
