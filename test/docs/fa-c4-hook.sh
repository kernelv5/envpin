#!/usr/bin/env bash
# hook claims: README quick start, L10 pipeline warning (bash vs zsh), load safety (bash and zsh)
. "$(dirname "$0")/fa-lib.sh"; fa_init
fa_start_server
setv() { printf '%s\n' "$2" | ep secrets set "$1" "${@:3}" >/dev/null 2>&1; }
setv DB_PASSWORD "p@ss \"q\" \$HOME \`id\` it's-1" --tag backend
setv PATH 'evil-path-value' --tag unsafe
setv BASH_ENV '/tmp/evil' --tag unsafe
setv LD_PRELOAD '/tmp/evil.so' --tag unsafe
setv IFS 'zzzz' --tag unsafe
setv PS1 'pwned> ' --tag unsafe
setv PROMPT_COMMAND 'echo pwned' --tag unsafe
setv ENVPIN_SECURITY 'off-value' --tag unsafe
setv ALREADY_SET 'newvalue-1234' --tag unsafe
setv FINE_ONE 'fine-value-1234' --tag unsafe
cat > "$T/hook-test.sh" <<'H'
eval "$(ep shell init $1)"
export ALREADY_SET=mine
ORIGPATH=$PATH
ep load --tag backend; echo "DB_PASSWORD=[$DB_PASSWORD]"
ep load --tag unsafe 2>&1
echo "PATH unchanged: $([ "$PATH" = "$ORIGPATH" ] && echo yes || echo NO)  BASH_ENV=[${BASH_ENV-}] LD_PRELOAD=[${LD_PRELOAD-}] IFS-default=[$(printf %s "$IFS" | od -An -c | head -1)] PS1=[${PS1-}] ENVPIN_SECURITY=[${ENVPIN_SECURITY-}] ALREADY_SET=$ALREADY_SET FINE_ONE=$FINE_ONE"
ep unload; echo "after unload: DB_PASSWORD=[${DB_PASSWORD-}] ALREADY_SET=$ALREADY_SET FINE_ONE=[${FINE_ONE-}]"
echo "--- L10: pipe into security off / load / \$(...)"
echo y | ep security off 2>&1; echo "security state: $(ep security 2>&1 | head -1)"
v=$(ep load --tag backend 2>&1); echo "dollar-paren: DB_PASSWORD=[${DB_PASSWORD-}]"
echo y | ep security off 2>&1 >/dev/null; ep security 2>&1 | head -1
ep security off <<< y 2>&1 | tail -1; ep security 2>&1 | head -1
ep security on 2>&1 | tail -1
ep security off --yes 2>&1 | tail -1; ep security 2>&1|head -1; ep secrets get DB_PASSWORD 2>&1
ep security on >/dev/null 2>&1
echo "--- ENVPIN_* set by user cannot be overwritten; json flag ignored with hook:"
ep load --json --tag backend 2>&1; ep unload >/dev/null 2>&1
H
for sh in bash zsh; do echo "=========== $sh"; $sh "$T/hook-test.sh" $sh 2>&1 | sed 's/epk_[A-Za-z0-9_-]*/epk_RED/'; done
