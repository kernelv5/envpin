package shellquote

import "testing"

func TestProtectedEnvName(t *testing.T) {
	tests := []struct {
		name string
		want bool
	}{
		// protected
		{"PATH", true}, {"path", true}, {"Path", true}, {"PATHEXT", true}, {"ComSpec", true}, {"COMSPEC", true},
		{"PSModulePath", true}, {"PROMPT_COMMAND", true}, {"PROMPT", true}, {"BASH_ENV", true}, {"ENV", true},
		{"IFS", true}, {"SHELLOPTS", true}, {"BASHOPTS", true},
		{"PS0", true}, {"PS1", true}, {"PS2", true}, {"PS3", true}, {"PS4", true},
		{"ZDOTDIR", true}, {"FPATH", true}, {"fpath", true}, {"CDPATH", true}, {"cdpath", true},
		{"GLOBIGNORE", true}, {"HISTFILE", true},
		{"ENVPIN_SECURITY", true}, {"ENVPIN_SERVER", true}, {"ENVPIN_TOKEN", true}, {"ENVPIN_LOADED", true},
		{"ENVPIN_HOOK", true}, {"envpin_server", true}, {"EnvPin_Anything", true}, {"ENVPIN_", true},
		{"LD_PRELOAD", true}, {"LD_LIBRARY_PATH", true}, {"ld_preload", true}, {"LD_", true},
		{"DYLD_INSERT_LIBRARIES", true}, {"DYLD_LIBRARY_PATH", true},
		{"BASH_FUNC_foo", true}, {"BASH_FUNC_x%%", true},
		// shell variables that execute code or end the session
		{"MAIL", true}, {"MAILPATH", true}, {"mailpath", true}, {"MAILCHECK", true}, {"RPROMPT", true}, {"RPROMPT2", true},
		{"RPS1", true}, {"RPS2", true}, {"PROMPT2", true}, {"PROMPT3", true}, {"PROMPT4", true}, {"SPROMPT", true},
		{"TIMEFMT", true}, {"WATCHFMT", true}, {"PROMPT_EOL_MARK", true}, {"POSTEDIT", true}, {"TMOUT", true},
		{"NULLCMD", true}, {"READNULLCMD", true}, {"rprompt", true},
		// not protected (tool-level variables are loaded as-is)
		{"EDITOR", false}, {"GIT_SSH_COMMAND", false}, {"NODE_OPTIONS", false}, {"HISTCONTROL", false}, {"MAILER", false}, {"MAIL_FROM", false},
		{"TMOUT2", false}, {"RPS3", false},
		{"", false}, {"DB_PASSWORD", false}, {"API_KEY", false}, {"ENVPINS", false}, {"ENVPIN", false},
		{"MYPATH", false}, {"PATH2", false}, {"PS5", false}, {"PS10", false}, {"PS", false}, {"ENVIRONMENT", false},
		{"ENV_NAME", false}, {"LDAP_URL", false}, {"LD", false}, {"DYLD", false}, {"BASH", false},
		{"BASH_FUNCTION", false}, {"HISTSIZE", false}, {"IFS2", false}, {"PROMPTS", false}, {"HOME", false},
	}
	for _, tt := range tests {
		if got := ProtectedEnvName(tt.name); got != tt.want {
			t.Errorf("ProtectedEnvName(%q) = %v, want %v", tt.name, got, tt.want)
		}
	}
}
