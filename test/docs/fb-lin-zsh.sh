#!/usr/bin/env bash
# fb: zsh -f checks of the doc fences (hook, load/unload/security, completion). usage (WSL): bash fb-lin-zsh.sh <envpin-linux>
SELF=$(dirname "$(readlink -f "$0")")
. "$SELF/fb-lin-lib.sh" "$1" || exit 9; [ -n "${T:-}" ] || exit 9; cd "$T" || exit 9
fresh z
ep secrets set DB_PASSWORD 's3cr3t value $x `y`' --tag backend > /dev/null
ep secrets set LOG_LEVEL debug --plain --tag backend > /dev/null
cat > "$T/z.zsh" <<'ZEOF'
eval "$(ep shell init zsh)"
echo "hook fn: $(whence -w ep)"
ep load --tag backend; echo "DB_PASSWORD=[$DB_PASSWORD] LOG_LEVEL=[$LOG_LEVEL] LOADED=[$ENVPIN_LOADED]"
ep unload; echo "after unload: [${DB_PASSWORD:-unset}] [${LOG_LEVEL:-unset}]"
ep -w default load --verbose; ep unload
ep security; ep security off --yes 2>/dev/null; echo "ENVPIN_SECURITY=[$ENVPIN_SECURITY]"; ep secrets get DB_PASSWORD; ep security on; echo "ENVPIN_SECURITY=[${ENVPIN_SECURITY:-unset}]"
ep security off <<< y 2>/dev/null; echo "here-string form ENVPIN_SECURITY=[$ENVPIN_SECURITY]"; ep security on
echo "n" | ep security off 2>&1 | tail -1; echo "pipe form (zsh runs last element in current shell) ENVPIN_SECURITY=[${ENVPIN_SECURITY:-unset}]"
autoload -Uz compinit && compinit -u -d "$T/zcompdump" 2>/dev/null
source <(ep completion zsh) && echo "completion zsh sourced: $(whence -w _envpin)"
ZEOF
zsh -f "$T/z.zsh" 2>&1 | mask
echo "--- bash pipe form warning (doc: echo y | ep security off in bash runs in a subshell)"
eval "$(ep shell init bash)"
echo y | ep security off 2>&1 | tail -2; echo "ENVPIN_SECURITY=[${ENVPIN_SECURITY:-unset}]"
ep security off <<< y > /dev/null 2>&1; echo "here-string form ENVPIN_SECURITY=[${ENVPIN_SECURITY:-unset}]"
