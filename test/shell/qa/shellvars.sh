#!/bin/bash
# QA (T11 round 3): ENVPIN_SHELLVARS handling. Run: bash shellvars.sh bash|zsh
SH=${1:-bash}
Q=/tmp/qa11
export PATH=$Q/bin:$PATH HOME=$Q/lin/home ENVPIN_CONFIG=$Q/lin/server.yaml ENVPIN_CLIENT_CONFIG=$Q/lin/client.yaml
unset ENVPIN_SECURITY ENVPIN_LOADED
[ "$SH" = zsh ] && setopt sh_word_split 2>/dev/null
eval "$(ep shell init $SH)"
isset() { eval "[ \"\${$1+x}\" = x ]"; }
P=0; F=0; chk() { if [ "$2" = 0 ]; then P=$((P+1)); echo "PASS $1"; else F=$((F+1)); echo "FAIL $1 -- $3"; fi; }
L() { ep -w dev load --tag a --tag b >$Q/o.txt 2>$Q/e.txt; }

# 1. not leaked into the shell or into children
L; ! isset ENVPIN_SHELLVARS; chk "ENVPIN_SHELLVARS not left set in the shell" $? ""
! env | grep -q '^ENVPIN_SHELLVARS='; chk "ENVPIN_SHELLVARS not exported to later children" $? ""
! env | grep -q '^ENVPIN_HOOK='; chk "ENVPIN_HOOK not exported to later children" $? ""
ep unload 2>/dev/null

# 2. a user-exported ENVPIN_SHELLVARS (junk / empty / names of everything) cannot weaken the check: the hook overwrites it
export AB_PCT_UNEXP_PLACEHOLDER=1; unset AB_PCT_UNEXP_PLACEHOLDER
AB_PCT=local-unexported
export ENVPIN_SHELLVARS=""    # attacker-style empty list
L
[ "$AB_PCT" = local-unexported ]; chk "pre-exported empty ENVPIN_SHELLVARS is overridden by the hook (unexported AB_PCT kept)" $? "AB_PCT=$AB_PCT"
isset ENVPIN_SHELLVARS; chk "user's own ENVPIN_SHELLVARS survives (hook sets it for the child only)" $? ""
unset ENVPIN_SHELLVARS; ep unload 2>/dev/null; unset AB_PCT

# 3. running the binary by hand with a forged list (no hook function): only the user can do this
AB_PCT=local-unexported2
out=$(ENVPIN_HOOK=$SH ENVPIN_SHELLVARS="" command ep -w dev load --tag a --tag b 2>/dev/null)
echo "   forged empty list via manual call: script exports AB_PCT = $(printf '%s' "$out" | grep -c '^export AB_PCT=')  (expected 1: only the user can forge it)"
unset AB_PCT

# 4. variable kinds that exist in the shell
AB_PCT=(arr1 arr2) 2>/dev/null
L; case "$(declare -p AB_PCT 2>/dev/null)" in *arr1*) r=0;; *) r=1;; esac; chk "array variable AB_PCT not overwritten" $r "$(declare -p AB_PCT 2>&1 | head -c 80)"
ep unload 2>/dev/null; unset AB_PCT
if [ "$SH" = bash ]; then
  declare AB_PCT; L; echo "   bash declared-but-unset AB_PCT after load: $([ -n "${AB_PCT+x}" ] && echo overwritten || echo kept) (declared-unset is not a set variable)"; r=0; ep unload 2>/dev/null; unset AB_PCT
  readonly AB_PCT=ro 2>/dev/null; L; [ "$AB_PCT" = ro ]; chk "readonly unexported variable not touched, no error under load" $? ""; 
else
  typeset AB_PCT; L; [ -n "${AB_PCT+x}" ] && [ -z "$AB_PCT" ]; chk "zsh typeset AB_PCT (set to empty) kept" $? "AB_PCT=${AB_PCT-<unset>}"; ep unload 2>/dev/null; unset AB_PCT
fi

ep unload 2>/dev/null
# 5. local variable inside a function that calls load
f() { local AB_UNI=fnlocal; ep -w dev load --tag a --tag b >$Q/o.txt 2>$Q/e.txt; echo "   inside function: AB_UNI=$AB_UNI"; }
f; grep -q 'AB_UNI is already set' $Q/e.txt; chk "function-local AB_UNI treated as already set" $? "$(cat $Q/e.txt | head -3)"
ep unload 2>/dev/null

# 6. specials that always exist
for k in UID EUID PPID BASHPID RANDOM SECONDS LINENO OPTIND PWD OLDPWD SHLVL HOME USER LOGNAME SHELL TERM LANG HISTSIZE TMPDIR; do :; done
echo "RESULT $SH: pass=$P fail=$F"
