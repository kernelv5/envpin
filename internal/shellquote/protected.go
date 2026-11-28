package shellquote

import "strings"

// protectedNames are variable names (upper case) that a shell itself evaluates or uses to run
// code or to end the session, or that change how the dynamic loader or envpin runs. A secret
// loaded into the user's own shell must never set one of them; `ep run`, which only affects
// the child process, may.
//
// Criteria for this list: the variable is read by the shell or loader (not by some other
// program) and doing so can execute code, redirect where code is found, or kill the session:
//   - search paths and startup files: PATH, PATHEXT, COMSPEC, PSMODULEPATH, ENV, BASH_ENV, ZDOTDIR,
//     FPATH, CDPATH, HISTFILE, ENVPIN_*, LD_*, DYLD_*, BASH_FUNC_*
//   - prompts, which run command substitutions: PS0-PS4, PROMPT, PROMPT2-4, PROMPT_COMMAND, RPROMPT, RPROMPT2,
//     RPS1, RPS2, SPROMPT, PROMPT_EOL_MARK, POSTEDIT, TIMEFMT, WATCHFMT
//   - mail checks, which expand $(...) in MAILPATH at the next prompt: MAIL, MAILPATH, MAILCHECK
//   - behaviour: IFS, SHELLOPTS, BASHOPTS, GLOBIGNORE, NULLCMD and READNULLCMD (zsh runs these for
//     `< file`), TMOUT (ends the session)
//
// Variables read by other programs (EDITOR, GIT_SSH_COMMAND, NODE_OPTIONS, ...) are NOT listed:
// blocking them would break legitimate secrets, so `ep load --help` says to load only
// secrets from workspaces you trust.
var protectedNames = map[string]bool{
	"PATH": true, "PATHEXT": true, "COMSPEC": true, "PSMODULEPATH": true,
	"ENV": true, "BASH_ENV": true, "ZDOTDIR": true, "FPATH": true, "CDPATH": true, "HISTFILE": true,
	"PROMPT_COMMAND": true, "PROMPT": true, "PS0": true, "PS1": true, "PS2": true, "PS3": true, "PS4": true,
	"PROMPT2": true, "PROMPT3": true, "PROMPT4": true, "RPROMPT": true, "RPROMPT2": true, "RPS1": true, "RPS2": true,
	"SPROMPT": true, "PROMPT_EOL_MARK": true, "POSTEDIT": true, "TIMEFMT": true, "WATCHFMT": true,
	"MAIL": true, "MAILPATH": true, "MAILCHECK": true,
	"IFS": true, "SHELLOPTS": true, "BASHOPTS": true, "GLOBIGNORE": true,
	"NULLCMD": true, "READNULLCMD": true, "TMOUT": true,
}

// protectedPrefixes are name prefixes (upper case) that are protected.
var protectedPrefixes = []string{"ENVPIN_", "LD_", "DYLD_", "BASH_FUNC_"}

// ProtectedEnvName reports whether name is a variable that must not be set in the user's shell
// by loading secrets (the list and its criteria are documented on protectedNames):
// ENVPIN_*, PATH, PATHEXT, ComSpec, PSModulePath, LD_*, DYLD_*, PROMPT_COMMAND, PROMPT, BASH_ENV,
// ENV, IFS, SHELLOPTS, BASHOPTS, PS0..PS4, ZDOTDIR, FPATH, CDPATH, GLOBIGNORE, HISTFILE,
// BASH_FUNC_*, MAIL, MAILPATH, MAILCHECK, RPROMPT, RPROMPT2, RPS1, RPS2, PROMPT2..4, SPROMPT,
// TIMEFMT, WATCHFMT, PROMPT_EOL_MARK, POSTEDIT, NULLCMD, READNULLCMD and TMOUT.
//
// The match is case-insensitive on every OS: Windows variable names are case-insensitive, and
// zsh ties the lower-case arrays path, fpath and cdpath to PATH, FPATH and CDPATH.
func ProtectedEnvName(name string) bool {
	u := strings.ToUpper(name)
	if protectedNames[u] {
		return true
	}
	for _, p := range protectedPrefixes {
		if strings.HasPrefix(u, p) {
			return true
		}
	}
	return false
}
