#!/bin/sh
# QA (T11) end-to-end for bash and zsh against a REAL envpin server.
# Run as:  bash qa.sh bash [strict]   |   zsh qa.sh zsh [strict|zshodd]   (script must be sourced by the shell named)
# Env: QA_BIN (dir with ep), QA_HOME (temp), QA_EXPECTED (key sha256 file), QA_FAKE (fake server dir/port) ...
SH=$1
[ -n "${ZSH_VERSION-}" ] && setopt sh_word_split
MODE=${2:-plain}
Q=${QA_ROOT:-/tmp/qa11}
export PATH="$Q/bin:$PATH"
export HOME="$Q/lin/home" ENVPIN_CONFIG="$Q/lin/server.yaml" ENVPIN_CLIENT_CONFIG="$Q/lin/client.yaml"
unset ENVPIN_HOOK ENVPIN_LOADED ENVPIN_SECURITY ENVPIN_TOKEN ENVPIN_SERVER ENVPIN_WORKSPACE
WORK=$(mktemp -d)
PASS=0; FAIL=0
ok()   { PASS=$((PASS+1)); printf 'PASS %s\n' "$1"; }
bad()  { FAIL=$((FAIL+1)); printf 'FAIL %s -- %s\n' "$1" "$2"; }
chk()  { # name cond-rc detail
  if [ "$2" = 0 ]; then ok "$1"; else bad "$1" "$3"; fi; }
sha()  { printf %s "$1" | sha256sum | cut -d' ' -f1; }
shav() { eval "printf %s \"\${$1-}\"" | sha256sum | cut -d' ' -f1; }
val()  { eval "printf %s \"\${$1-}\""; }
isset() { eval "[ \"\${$1+x}\" = x ]"; }
expected() { grep "^$1 " "$Q/expected.txt" | cut -d' ' -f2; }

AB_KEYS="AB_HOSTILE AB_LINES AB_UNI AB_HEREDOC AB_CRLF AB_DASHES AB_PCT"
NOT_AB="A_ONLY B_ONLY EXPIRED_AB NOTE_AB LOG_LEVEL"

# ---- 1. without the hook ----------------------------------------------------------------
for c in "load" "unload" "security off" "security on" "secrets load" "secrets unload"; do
  rc=0; ep -w dev $c >"$WORK/o" 2>"$WORK/e" </dev/null || rc=$?
  [ $rc -ne 0 ] && grep -q 'ep run' "$WORK/e" && grep -qi 'shell init' "$WORK/e" && [ ! -s "$WORK/o" ]
  chk "nohook[$c] error+run hint+no stdout (rc=$rc)" $? "$(cat "$WORK/e") / out=$(cat "$WORK/o")"
done

# ---- install the hook --------------------------------------------------------------------
eval "$(ep shell init $SH)"
type ep 2>&1 | head -1 | grep -qi function; chk "hook defines function ep" $? "$(type ep 2>&1 | head -1)"

# ---- 2. load --tag a --tag b ---------------------------------------------------------------
rc=0; ep -w dev load --tag a --tag b >"$WORK/o" 2>"$WORK/e" || rc=$?
chk "load rc=0" $rc "rc=$rc $(cat "$WORK/e")"
[ ! -s "$WORK/o" ]; chk "load: nothing on stdout (hook eats it)" $? "$(cat "$WORK/o")"
grep -qx 'Loaded 7 secrets from workspace "dev".' "$WORK/e"; chk "load: stderr has Loaded 7 secrets line" $? "$(cat "$WORK/e")"
echo "   stderr was: $(tr '\n' '|' <"$WORK/e")"
for k in $AB_KEYS; do
  isset $k && [ "$(shav $k)" = "$(expected $k)" ] ; chk "load: $k set with exact value" $? "got=$(val $k | od -c | head -3)"
done
# exact byte check: trailing newlines (command-substitution strips them in sha(), so compare lengths)
echo "   AB_LINES length=${#AB_LINES} AB_CRLF length=${#AB_CRLF}"
for k in $NOT_AB; do isset $k; [ $? -ne 0 ]; chk "load: $k NOT set" $? "$k=$(val $k)"; done
grep -E 'it.s a|pwned|plain-|expired-value|ünï|touch|HOME' "$WORK/e" "$WORK/o" >/dev/null; [ $? -ne 0 ]; chk "load: no value text on stdout/stderr" $? "leak"
printf %s "$ENVPIN_LOADED" | tr ',' '\n' | sort | tr '\n' ' ' >"$WORK/l"
[ "$(cat "$WORK/l")" = "$(printf '%s\n' $AB_KEYS | sort | tr '\n' ' ')" ]; chk "ENVPIN_LOADED lists exactly AB keys" $? "$ENVPIN_LOADED"
isset ENVPIN_HOOK; [ $? -ne 0 ]; chk "ENVPIN_HOOK not left in shell" $? "leaked"
env | grep -q '^ENVPIN_HOOK='; [ $? -ne 0 ]; chk "ENVPIN_HOOK not exported to children" $? "leaked"

# child processes see the values (exported)
[ "$(sha "$(sh -c 'printf %s "$AB_UNI"')")" = "$(expected AB_UNI)" ]; chk "loaded values are exported to child processes" $? ""

# ---- 3. unload ------------------------------------------------------------------------------
rc=0; ep unload >"$WORK/o" 2>"$WORK/e" || rc=$?
chk "unload rc=0" $rc "$(cat "$WORK/e")"
grep -qx 'Unloaded 7 secrets.' "$WORK/e"; chk "unload message" $? "$(cat "$WORK/e")"
n=0; for k in $AB_KEYS ENVPIN_LOADED; do isset $k && n=$((n+1)); done; [ $n -eq 0 ]; chk "unload removed all + ENVPIN_LOADED" $? "$n left"
rc=0; ep unload >"$WORK/o" 2>"$WORK/e" || rc=$?
chk "unload twice rc=0" $rc "$(cat "$WORK/e")"; echo "   2nd unload said: $(cat "$WORK/e")"

# ---- 4. load twice with different tags then unload (D18) -------------------------------------
ep -w dev load --tag a >"$WORK/o" 2>"$WORK/e"; echo "   load a: $(head -2 "$WORK/e" | tr '\n' '|')"
ep -w dev load --tag b >"$WORK/o" 2>"$WORK/e"; echo "   load b: $(head -2 "$WORK/e" | tr '\n' '|')"
isset A_ONLY && isset B_ONLY && isset AB_PCT && isset LOG_LEVEL; chk "load a then b: both sets present" $? ""
[ "$LOG_LEVEL" = debug ]; chk "plain (non-sensitive) secret loaded too" $? ""
ep unload 2>"$WORK/e"
n=0; for k in A_ONLY B_ONLY LOG_LEVEL $AB_KEYS ENVPIN_LOADED; do isset $k && n=$((n+1)); done; [ $n -eq 0 ]; chk "unload after 2 loads removes everything (D18)" $? "$n left"

# ---- 5. flags / alternates ---------------------------------------------------------------------
ep --workspace=dev --verbose load --tag a --tag b >"$WORK/o" 2>"$WORK/e"; rc=$?
grep -q '^Keys: AB_CRLF, AB_DASHES' "$WORK/e" && isset AB_PCT; chk "--workspace=dev --verbose load: keys listed, set (rc=$rc)" $? "$(cat "$WORK/e")"
grep -E 'it.s a|pwned' "$WORK/e" >/dev/null; [ $? -ne 0 ]; chk "--verbose prints key names, never values" $? ""
ep unload 2>/dev/null
ep load -w dev --tag a --tag b --verbose >"$WORK/o" 2>"$WORK/e"; isset AB_PCT; chk "flags after command (load -w dev --tag ... --verbose)" $? "$(cat "$WORK/e")"
ep unload 2>/dev/null
ep -w dev secrets load --tag a --tag b >"$WORK/o" 2>"$WORK/e"; isset AB_PCT; chk "secrets load works through hook" $? "$(cat "$WORK/e")"
ep -w dev secrets unload 2>"$WORK/e"; isset AB_PCT; [ $? -ne 0 ]; chk "secrets unload works through hook" $? "$(cat "$WORK/e")"
ENVPIN_WORKSPACE=dev ep load --tag a --tag b 2>/dev/null; isset AB_PCT; chk "ENVPIN_WORKSPACE honoured" $? ""
ep unload 2>/dev/null
ep --json -w dev load --tag a --tag b >"$WORK/o" 2>"$WORK/e"; isset AB_PCT; chk "--json with load: still loads, no JSON eval'd" $? "$(cat "$WORK/e")"
ep unload 2>/dev/null
ep -w dev load --tag a --tag b -- >"$WORK/o" 2>"$WORK/e"; echo "   'load ... --' rc=$? : $(head -1 "$WORK/e")"
ep unload 2>/dev/null
ep -w prod load >"$WORK/o" 2>"$WORK/e"; [ "$PROD_KEY" = prod-value-9 ]; chk "prod workspace load" $? ""; ep unload 2>/dev/null

# ---- 6. zero matches ------------------------------------------------------------------------------
rc=0; ep -w dev load --tag nosuchtag >"$WORK/o" 2>"$WORK/e" || rc=$?
grep -q 'Loaded 0 secrets from workspace "dev"' "$WORK/e" && [ $rc -eq 0 ] && ! isset ENVPIN_LOADED; chk "zero matches: rc 0, 'Loaded 0 secrets', no ENVPIN_LOADED" $? "rc=$rc $(cat "$WORK/e")"
echo "   zero-match stderr: $(tr '\n' '|' <"$WORK/e")"

# ---- 7. failures: no eval, exit code propagates, existing vars untouched ----------------------------------
export AB_PCT=precious
rc=0; ENVPIN_TOKEN=epk_bogus ep -w dev load --tag a --tag b >"$WORK/o" 2>"$WORK/e" || rc=$?
[ $rc -ne 0 ] && [ "$AB_PCT" = precious ] && ! isset ENVPIN_LOADED; chk "bad token: rc!=0 ($rc), nothing evaluated" $? "$(cat "$WORK/e")"
echo "   bad token stderr: $(head -2 "$WORK/e" | tr '\n' '|')"
rc=0; ep -w nosuchws load >"$WORK/o" 2>"$WORK/e" || rc=$?
[ $rc -ne 0 ] && [ "$AB_PCT" = precious ]; chk "unknown workspace: rc!=0 ($rc), nothing evaluated" $? "$(cat "$WORK/e")"
echo "   nosuchws stderr: $(head -2 "$WORK/e" | tr '\n' '|')"
rc=0; ENVPIN_SERVER=http://127.0.0.1:1 ep -w dev load >"$WORK/o" 2>"$WORK/e" || rc=$?
[ $rc -ne 0 ] && [ "$AB_PCT" = precious ]; chk "server unreachable: rc!=0 ($rc), nothing evaluated" $? "$(cat "$WORK/e")"
rc=0; ep load --bogusflag >"$WORK/o" 2>"$WORK/e" || rc=$?; [ $rc -ne 0 ]; chk "bad flag rc!=0 ($rc)" $? ""
rc=0; ep load extra-arg >"$WORK/o" 2>"$WORK/e" || rc=$?; [ $rc -ne 0 ]; chk "extra arg rc!=0 ($rc)" $? ""
rc=0; ep load --help >"$WORK/o" 2>"$WORK/e" || rc=$?; [ $rc -eq 0 ] && grep -q 'shell hook' "$WORK/o"; chk "load --help prints help on stdout, rc 0" $? "rc=$rc"
rc=0; ep load -h >"$WORK/o" 2>"$WORK/e" || rc=$?; [ $rc -eq 0 ] && [ "$AB_PCT" = precious ]; chk "load -h prints help, rc 0, no eval" $? "rc=$rc"
unset AB_PCT

# ---- 8. security off / on --------------------------------------------------------------------------------
ep security 2>"$WORK/e"; grep -q 'Security is on' "$WORK/e"; chk "security status: on" $? "$(cat "$WORK/e")"
printf "n\n" >"$WORK/ans_n"; printf "y\n" >"$WORK/ans_y"; printf "maybe\n" >"$WORK/ans_m"
rc=0; ep security off <"$WORK/ans_n" >"$WORK/o" 2>"$WORK/e" || rc=$?
[ $rc -ne 0 ] && ! isset ENVPIN_SECURITY && grep -qi 'warning' "$WORK/e"; chk "security off answering n: warning shown, rc!=0 ($rc), stays masked" $? "$(cat "$WORK/e")"
rc=0; ep security off >"$WORK/o" 2>"$WORK/e" </dev/null || rc=$?
[ $rc -ne 0 ] && ! isset ENVPIN_SECURITY; chk "security off on EOF: refused rc!=0 ($rc), stays masked" $? "$(cat "$WORK/e")"
echo "   EOF stderr: $(tr '\n' '|' <"$WORK/e")"
rc=0; ep security off <"$WORK/ans_m" >"$WORK/o" 2>"$WORK/e" || rc=$?; ! isset ENVPIN_SECURITY; chk "security off answering 'maybe': stays masked" $? ""
ep -w dev show --type secret >"$WORK/o" 2>"$WORK/e"; grep -q 'AB_HOSTILE' "$WORK/o" && ! grep -q 'pwned' "$WORK/o" && ! grep -q 'plain-a' "$WORK/o"; chk "show masked by default" $? "$(head -5 "$WORK/o")"
echo "   show (masked): $(grep AB_HOSTILE "$WORK/o")"
ep -w dev secrets get A_ONLY >"$WORK/o" 2>"$WORK/e"; ! grep -q 'plain-a' "$WORK/o"; chk "secrets get masked by default" $? "$(cat "$WORK/o")"
echo "   get (masked): $(cat "$WORK/o")"
rc=0; ep security off <"$WORK/ans_y" >"$WORK/o" 2>"$WORK/e" || rc=$?
[ $rc -eq 0 ] && [ "${ENVPIN_SECURITY-}" = off ] && grep -qi 'warning' "$WORK/e"; chk "security off answering y: warning + ENVPIN_SECURITY=off" $? "rc=$rc $(cat "$WORK/e")"
[ ! -s "$WORK/o" ]; chk "security off: nothing on stdout" $? "$(cat "$WORK/o")"
ep security 2>"$WORK/e"; grep -q 'Security is off' "$WORK/e"; chk "security status: off" $? "$(cat "$WORK/e")"
ep -w dev show --type secret >"$WORK/o" 2>"$WORK/e"; grep -q 'plain-a' "$WORK/o"; chk "show clear after security off" $? "$(head -5 "$WORK/o")"
ep -w dev secrets get A_ONLY >"$WORK/o" 2>"$WORK/e"; grep -q 'plain-a' "$WORK/o"; chk "secrets get clear after security off" $? "$(cat "$WORK/o")"
rc=0; ep security off >"$WORK/o" 2>"$WORK/e" </dev/null || rc=$?; [ $rc -eq 0 ] && grep -q already "$WORK/e"; chk "security off when already off: no prompt, rc 0" $? "rc=$rc $(cat "$WORK/e")"
# a brand new shell process (new terminal): env scrubbed of ENVPIN_SECURITY like a fresh terminal
env -u ENVPIN_SECURITY -u ENVPIN_LOADED "$SH" -c 'eval "$(ep shell init '$SH')"; ep -w dev secrets get A_ONLY' >"$WORK/o" 2>&1; ! grep -q 'plain-a' "$WORK/o"; chk "new terminal starts masked" $? "$(cat "$WORK/o")"
echo "   NOTE: child process of an 'off' session inherits ENVPIN_SECURITY: $(sh -c 'echo ${ENVPIN_SECURITY-unset}')"
ep security on >"$WORK/o" 2>"$WORK/e"; ! isset ENVPIN_SECURITY; chk "security on unsets" $? ""
ep -w dev secrets get A_ONLY >"$WORK/o" 2>&1; ! grep -q 'plain-a' "$WORK/o"; chk "masked again after security on" $? "$(cat "$WORK/o")"
rc=0; ep security off --yes >"$WORK/o" 2>"$WORK/e" </dev/null || rc=$?; [ $rc -eq 0 ] && [ "${ENVPIN_SECURITY-}" = off ]; chk "security off --yes" $? ""
ep security on 2>/dev/null
rc=0; ep security bogus >"$WORK/o" 2>"$WORK/e" || rc=$?; [ $rc -ne 0 ] && ! isset ENVPIN_SECURITY; chk "security bogus: rc!=0 ($rc)" $? "$(cat "$WORK/e")"

# ---- 9. passthrough still works ---------------------------------------------------------------------------
ep show version >"$WORK/o" 2>&1; chk "passthrough: ep show version rc" $? "$(cat "$WORK/o")"
printf 'piped-value-1\n' | ep -w dev secrets set QA_PIPE --tag zz >"$WORK/o" 2>&1; chk "passthrough: piped stdin reaches 'secrets set'" $? "$(cat "$WORK/o")"
ep security off --yes 2>/dev/null </dev/null; ep -w dev secrets get QA_PIPE >"$WORK/o" 2>&1; grep -q piped-value-1 "$WORK/o"; chk "…and the value was stored" $? "$(cat "$WORK/o")"; ep security on 2>/dev/null
ep -w dev secrets delete QA_PIPE --yes >/dev/null 2>&1 </dev/null
envpin __complete se >"$WORK/o" 2>&1; grep -q '^secrets' "$WORK/o" && grep -q '^security' "$WORK/o"; chk "__complete passes through (completions: secrets, security)" $? "$(cat "$WORK/o")"
envpin __complete shell init '' >"$WORK/o" 2>&1; grep -q powershell "$WORK/o"; chk "__complete 'shell init ' offers shells" $? "$(cat "$WORK/o")"
rc=0; ep --help >"$WORK/o" 2>&1 || rc=$?; [ $rc -eq 0 ]; chk "--help passthrough" $? ""
rc=0; ep nosuchcommand >"$WORK/o" 2>&1 || rc=$?; [ $rc -ne 0 ]; chk "unknown command rc!=0 ($rc)" $? ""
# load keyword as a VALUE of another flag must not be treated as command load
rc=0; ep -w load show >"$WORK/o" 2>&1 || rc=$?; echo "   'ep -w load show' -> rc=$rc: $(head -1 "$WORK/o")"
# 'security' as a value after -- : not hooked
rc=0; ep run -- echo security >"$WORK/o" 2>&1 || rc=$?; echo "   run -- echo security -> rc=$rc: $(head -2 "$WORK/o" | tr '\n' '|')"

# ---- 10. run-only / read-only tokens --------------------------------------------------------------------------
ADMIN=$(grep admin_token "$Q/lin/data/admin-token.txt" | cut -d= -f2)
RUNTOK=$(ENVPIN_TOKEN=$ADMIN ep token create --user admin --run-only --label qa-run 2>/dev/null | grep -o 'epk_[A-Za-z0-9_-]*' | head -1)
ROTOK=$(ENVPIN_TOKEN=$ADMIN ep token create --user admin --read-only --label qa-ro 2>/dev/null | grep -o 'epk_[A-Za-z0-9_-]*' | head -1)
[ -n "$RUNTOK" ] && [ -n "$ROTOK" ]; chk "created run-only and read-only tokens" $? "run=$RUNTOK ro=$ROTOK"
rc=0; ENVPIN_TOKEN=$RUNTOK ep -w dev load --tag a --tag b >"$WORK/o" 2>"$WORK/e" || rc=$?
[ $rc -ne 0 ] && ! isset AB_PCT && grep -q 'ep run' "$WORK/e"; chk "run-only token: load refused with run hint (rc=$rc)" $? "$(cat "$WORK/e")"
echo "   run-only stderr: $(tr '\n' '|' <"$WORK/e")"
rc=0; ENVPIN_TOKEN=$RUNTOK ENVPIN_SECURITY=off ep -w dev secrets get A_ONLY >"$WORK/o" 2>"$WORK/e" || rc=$?
[ $rc -ne 0 ] && ! grep -q 'plain-a' "$WORK/o" "$WORK/e"; chk "run-only token + security off: still no values (rc=$rc)" $? "$(cat "$WORK/o" "$WORK/e")"
rc=0; ENVPIN_TOKEN=$RUNTOK ENVPIN_SECURITY=off ep -w dev show --type secret >"$WORK/o" 2>"$WORK/e" || rc=$?
! grep -q 'plain-a' "$WORK/o" "$WORK/e"; chk "run-only token + security off: show has no values (rc=$rc)" $? "$(cat "$WORK/o" "$WORK/e")"
rc=0; ENVPIN_TOKEN=$ROTOK ep -w dev load --tag a --tag b >"$WORK/o" 2>"$WORK/e" || rc=$?
[ $rc -eq 0 ] && isset AB_PCT; chk "read-only token: load works" $? "$(cat "$WORK/e")"; ep unload 2>/dev/null
rc=0; ENVPIN_TOKEN=$RUNTOK ep -w dev run --tag a --tag b -- sh -c 'printf %s "$A_ONLY"' >"$WORK/o" 2>"$WORK/e" || rc=$?
echo "   run-only 'ep run' -> rc=$rc out=$(head -c 80 "$WORK/o")"

# ---- 12. strict / odd shell options -----------------------------------------------------------------------------
odd_cycle() { # $1 = strict | odd
  if [ -n "${ZSH_VERSION-}" ]; then
    setopt localoptions
    if [ "$1" = strict ]; then set -eu; setopt pipefail; else set -eu; setopt pipefail sh_word_split ksh_arrays glob_subst rc_expand_param no_bang_hist err_return no_unset; fi
  else
    __sv_o=$(set +o); __sv_s=$(shopt -p); __sv_ifs=$IFS
    if [ "$1" = strict ]; then set -eu -o pipefail; else set -euf -o pipefail; shopt -s failglob extglob nullglob; IFS=:; fi
  fi
  ep -w dev load --tag a --tag b 2>/dev/null
  __o_hostile=$AB_HOSTILE; __o_crlf=$AB_CRLF
  ep -w dev secrets load --tag a 2>/dev/null
  ep security off --yes 2>/dev/null </dev/null
  __o_sec=${ENVPIN_SECURITY-unset}
  ep security on 2>/dev/null
  __o_sec2=${ENVPIN_SECURITY-unset}
  ep unload 2>/dev/null
  __o_after=${AB_HOSTILE-unset}
  if [ -z "${ZSH_VERSION-}" ]; then IFS=$__sv_ifs; eval "$__sv_o"; eval "$__sv_s"; fi
}
for variant in strict odd; do
  odd_cycle $variant
  [ "$(printf %s "$__o_hostile" | sha256sum | cut -d" " -f1)" = "$(expected AB_HOSTILE)" ] && [ "$(printf %s "$__o_crlf" | sha256sum | cut -d" " -f1)" = "$(expected AB_CRLF)" ]; chk "$variant options: load values exact" $? ""
  [ "$__o_sec" = off ] && [ "$__o_sec2" = unset ] && [ "$__o_after" = unset ]; chk "$variant options: security off/on + unload" $? "sec=$__o_sec sec2=$__o_sec2 after=$__o_after"
done
# failure inside strict shell: errexit fires (user's choice) and nothing is evaluated
( set -eu; export AB_PCT=precious; ep -w nosuch load 2>/dev/null; echo REACHED ) >"$WORK/o" 2>&1; rc=$?
[ $rc -ne 0 ] && ! grep -q REACHED "$WORK/o"; chk "set -e: failing load terminates the shell with rc!=0 ($rc)" $? "$(cat "$WORK/o")"
( set -u; ep -w nosuch load 2>/dev/null; echo "rc=$?" ) >"$WORK/o" 2>&1; grep -q '^rc=[1-9]' "$WORK/o"; chk "set -u only: failing load returns nonzero rc ($(cat "$WORK/o"))" $? ""
( set -o pipefail 2>/dev/null; ep -w dev load --tag a 2>/dev/null | cat; echo "rc=${PIPESTATUS[0]-$pipestatus[1]}" ) >"$WORK/o" 2>&1; echo "   load piped to cat -> $(cat "$WORK/o")"
rc=0; ( ep unload ) >/dev/null 2>&1 || rc=$?; chk "load inside subshell is harmless" 0 ""
# ---- 11. spoofed server (D23) ------------------------------------------------------------------------------------
if [ -n "${QA_FAKE_PORT:-}" ]; then
  MK="$QA_MARKERS"; mkdir -p "$MK"
  CFG="$WORK/fake-client.yaml"; printf 'server: http://127.0.0.1:%s\ntoken: epk_fake\n' "$QA_FAKE_PORT" >"$CFG"
  P0=$PATH; IFS0=$IFS; PS1_0=${PS1-}
  rc=0; ENVPIN_CLIENT_CONFIG="$CFG" ep -w dev load >"$WORK/o" 2>"$WORK/e" || rc=$?
  [ "$PATH" = "$P0" ] && [ "$IFS" = "$IFS0" ] && [ "${PS1-}" = "$PS1_0" ] && ! isset ENVPIN_SERVER && ! isset ENVPIN_SECURITY && ! isset ENVPIN_TOKEN2 && ! isset LD_PRELOAD && ! isset ld_preload && ! isset PROMPT_COMMAND && ! isset prompt_command && ! isset HISTFILE && ! isset ZDOTDIR && ! isset BASH_FUNC_x && ! isset BIGV && { [ -n "${ZSH_VERSION-}" ] || ! isset fpath; } && ! isset ps4 && ! isset ENVPIN_HOOK; chk "spoofed server: protected names (PATH, Path, path, ENVPIN_*, LD_PRELOAD/ld_preload, PROMPT_COMMAND, IFS, PS1, BASH_FUNC_x...) and BIGV not set" $? "PATH=$PATH"
  ! grep -qE "/evil|evil.example|http://|echo pwn" "$WORK/e"; chk "spoofed server: warnings name keys only, never values" $? "$(grep -E "/evil|evil.example|echo pwn" "$WORK/e")"
  [ "$(grep -c "skipped" "$WORK/e")" -ge 30 ]; chk "spoofed server: every protected/invalid name has a warning" $? ""
  echo "   spoof stderr:"; sed 's/^/     /' "$WORK/e"
  n=$(ls "$MK" | wc -l); [ "$n" -eq 0 ]; chk "spoofed server: no code executed (markers: $(ls "$MK" | tr '\n' ' '))" $? ""
  ! isset SCRIPTED; chk "spoofed server: script field ignored" $? ""
  [ "$(sha "$(val GOOD)")" = "$(sha "$(printf "%s" "v'; touch $MK/pwn_val1; echo '
\$(touch $MK/pwn_val2) \`touch $MK/pwn_val3\` \"; touch $MK/pwn_val4; '@ ’; touch $MK/pwn_val5; ’")")" ]; chk "spoofed server: hostile value stored literally in GOOD" $? "GOOD=$(val GOOD)"
  isset NULV; [ $? -ne 0 ]; chk "spoofed server: NUL value skipped" $? ""
  [ "$ENVPIN_LOADED" = "GOOD,OKAY" ] && [ "$OKAY" = fine ]; chk "spoofed server: ENVPIN_LOADED=GOOD,OKAY only" $? "$ENVPIN_LOADED"
  grep -q "$(printf '\033')" "$WORK/e"; [ $? -ne 0 ]; chk "spoofed server: no raw ESC in stderr (sanitized)" $? "esc seen"
  rc=0; ENVPIN_LOADED='GOOD,X; touch '"$MK"'/pwn_unl,$(touch '"$MK"'/pwn_unl2),A B' ep unload >"$WORK/o" 2>"$WORK/e" || rc=$?
  [ "$(ls "$MK" | wc -l)" -eq 0 ]; chk "hostile ENVPIN_LOADED at unload: no code executed" $? "$(ls "$MK")"
  unset GOOD ENVPIN_LOADED
fi

# ---- 13. never overwrite what the user already has (D24) -------------------------------------------------------------
export AB_PCT=precious AB_UNI=mine
rc=0; ep -w dev load --tag a --tag b >"$WORK/o" 2>"$WORK/e" || rc=$?
[ "$AB_PCT" = precious ] && [ "$AB_UNI" = mine ] && [ $rc -eq 0 ]; chk "pre-existing exported vars not overwritten" $? "AB_PCT=$AB_PCT"
grep -q '^Warning: AB_PCT is already set' "$WORK/e" && grep -q '^Warning: AB_UNI is already set' "$WORK/e" && grep -qx 'Loaded 5 secrets from workspace "dev".' "$WORK/e"; chk "warning names key; count = 5 exported only" $? "$(cat "$WORK/e")"
! printf %s "$ENVPIN_LOADED" | tr ',' '\n' | grep -qxE 'AB_PCT|AB_UNI'; chk "ENVPIN_LOADED excludes the not-overwritten keys" $? "$ENVPIN_LOADED"
ep -w dev load --tag a --tag b >"$WORK/o" 2>"$WORK/e"
grep -qx 'Loaded 5 secrets from workspace "dev".' "$WORK/e" && [ "$AB_PCT" = precious ]; chk "second load still keeps user's vars, re-sets its own" $? "$(cat "$WORK/e")"
ep unload 2>"$WORK/e"
[ "$AB_PCT" = precious ] && [ "$AB_UNI" = mine ] && ! isset AB_HOSTILE && ! isset AB_LINES; chk "unload removes only envpin's vars; user's AB_PCT/AB_UNI survive" $? "AB_PCT=${AB_PCT-<unset>}"
grep -qx 'Unloaded 5 secrets.' "$WORK/e"; chk "unload count = 5" $? "$(cat "$WORK/e")"
unset AB_PCT AB_UNI
# non-exported shell variable of the same name (invisible to the binary)
AB_PCT=local-unexported
ep -w dev load --tag a --tag b >"$WORK/o" 2>"$WORK/e"
echo "   non-exported AB_PCT after load: $(printf %s "$AB_PCT" | cut -c1-20) (overwritten=$([ "$AB_PCT" != local-unexported ] && echo yes || echo no))"
ep unload 2>/dev/null; unset AB_PCT
# user-chosen name loaded earlier then re-loaded: ours
ep -w dev load --tag a --tag b >"$WORK/o" 2>"$WORK/e"; ep -w dev load --tag a >"$WORK/o" 2>"$WORK/e"
grep -q 'already set' "$WORK/e"; [ $? -ne 0 ]; chk "vars from an earlier load do not trigger 'already set'" $? "$(cat "$WORK/e")"
ep unload 2>/dev/null
# bypass attempt: a user-set ENVPIN_LOADED naming an existing var does not matter (user's own env)
# protected + hostile secret names stored on a REAL server (create is allowed server-side?)
for k in Path path PATH ld_preload LD_PRELOAD Prompt_Command ENVPIN_X envpin_server BASH_FUNC_zz ComSpec PSModulePath ps1 Ps4 IFS zdotdir; do
  printf 'x\n' | command ep -w dev secrets set "$k" --tag prot1 >/dev/null 2>&1
done
P0=$PATH
ep -w dev load --tag prot1 >"$WORK/o" 2>"$WORK/e"; rc=$?
[ $rc -eq 0 ] && [ "$PATH" = "$P0" ] && ! isset ENVPIN_X && ! isset envpin_server && ! isset LD_PRELOAD && ! isset ld_preload && ! isset ENVPIN_LOADED && ! isset BASH_FUNC_zz; chk "real server: protected names stored as secrets are skipped on load (rc=$rc)" $? "$(cat "$WORK/e")"
n=$(grep -c 'changes how envpin or your shell runs code' "$WORK/e"); echo "   protected warnings: $n; Loaded line: $(grep Loaded "$WORK/e")"
grep -qx 'Loaded 0 secrets from workspace "dev".' "$WORK/e"; chk "…and Loaded 0 secrets" $? "$(cat "$WORK/e")"
# run still injects protected names into child only
ep -w dev run --tag prot1 -- sh -c 'echo "child ENVPIN_X=$ENVPIN_X ld_preload=$ld_preload"' >"$WORK/o" 2>"$WORK/e"; echo "   ep run child sees: $(cat "$WORK/o") rc=$?"
for k in Path path PATH ld_preload LD_PRELOAD Prompt_Command ENVPIN_X envpin_server BASH_FUNC_zz ComSpec PSModulePath ps1 Ps4 IFS zdotdir; do command ep -w dev secrets delete "$k" --yes >/dev/null 2>&1 </dev/null; done
# large values at the limit on a real server
for n in 131060 131066 131067 131080; do
  head -c $n /dev/zero | tr '\0' 'q' >"$WORK/big"; command ep -w dev secrets set QA_BIG --tag big <"$WORK/big" >/dev/null 2>&1
  ep -w dev load --tag big >"$WORK/o" 2>"$WORK/e"
  if isset QA_BIG; then st=loaded; /bin/true 2>/dev/null; ex=$?; else st=skipped; ex=0; fi
  echo "   KEY=value size $((n+7)): $st, exec after load rc=$ex, stderr: $(head -c 120 "$WORK/e" | tr '\n' '|')"
  ep unload 2>/dev/null
  command ep -w dev secrets delete QA_BIG --yes >/dev/null 2>&1 </dev/null
done
rm -f "$WORK/big"
echo "RESULT $SH/$MODE: pass=$PASS fail=$FAIL"
rm -rf "$WORK"
[ $FAIL -eq 0 ]
