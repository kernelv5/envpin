#!/usr/bin/env bash
. "$(dirname "$0")/fa-lib.sh"; fa_init
fa_start_server
setv() { printf '%s\n' "$2" | ep secrets set "$1" "${@:3}" >/dev/null 2>&1; }
for i in $(seq 1 13); do setv HIST "histvalue-$i-xxxx"; done
echo "history rows: $(ep secrets history HIST | grep -c '^[0-9]')"; ep secrets history HIST | tail -2
echo "### workspace delete non-empty"
ep workspace new old >/dev/null; setv X1 'xvalue-12345' -w old; ep -w old secrets set X2 zzzzzzzz >/dev/null 2>&1
ep workspace delete old 2>&1 | tail -1; ep workspace delete old --force 2>&1 | tail -1
echo "### rollback creates new version"
ep secrets rollback HIST --version 5 2>&1; ep secrets history HIST | head -3
echo "### export/import/notes rules"
setv E1 'ev-1-123456' --tag t; 
ep export --format env -o "$T/o.env" --yes 2>&1; stat -c %a "$T/o.env"; ep export --format env -o "$T/o.env" --yes 2>&1 | tail -1; ep export --format env -o "$T/o.env" --yes --force 2>&1 | tail -1
ep export 2>&1 </dev/null | tail -1
cat > "$T/i.env" <<'E'
# c
export A_ONE="one value"
B_TWO='two'
EMPTY=
bad line
E
ep import "$T/i.env" 2>&1 | tail -3
printf 'A_ONE=1\nB_TWO=2\n' > "$T/j.env"; ep import "$T/j.env" 2>&1 | tail -2; ep import "$T/j.env" --overwrite 2>&1 | tail -2
echo "### notes without terminal, default editor"
ep notes add "My note" </dev/null 2>&1 | tail -2
echo "### secrets get piped"
printf 'pipedval-1234567\nsecond\n' | ep secrets set PIPED >/dev/null 2>&1; ep security off --yes 2>&1 | head -2
echo "### backup passphrase rules"
ENVPIN_BACKUP_PASSPHRASE='short' ep backup -o "$T/b0.etb" 2>&1 | tail -1
ENVPIN_BACKUP_PASSPHRASE=' leading-space-pass' ep backup -o "$T/b0.etb" 2>&1 | tail -1
ENVPIN_BACKUP_PASSPHRASE='good-passphrase-1' ep backup -o "$T/b1.etb" 2>&1 | tail -1; stat -c %a "$T/b1.etb"
ENVPIN_BACKUP_PASSPHRASE='good-passphrase-1' ep backup -o "$T/b1.etb" 2>&1 | tail -1
ENVPIN_BACKUP_PASSPHRASE='wrong-passphrase-1' ep restore "$T/b1.etb" --yes 2>&1 | tail -1
echo "items after wrong-pass restore: $(ep show --json | python3 -c 'import sys,json; print(len(json.load(sys.stdin)["items"]))')"
grep -a -c 'E1\|ev-1-123456' "$T/b1.etb"
echo "### restore on a fresh server with different master key"
ep secrets set GONE gonevalue-1234 >/dev/null 2>&1; 
ENVPIN_BACKUP_PASSPHRASE='good-passphrase-1' ep restore "$T/b1.etb" --yes 2>&1 | tail -2
echo "GONE after restore: $(ep show --json 2>&1| grep -c GONE)"
echo "current token after restore:"; ep ping 2>&1 | tail -2
echo "### token create ttl defaults"
ep user add u1 >/dev/null 2>&1
echo "(login again)"; ENVPIN_TOKEN=$TOK ep login 2>&1 | tail -1
ep user add u2 >/dev/null 2>&1; ep user grant u2 default --read-write >/dev/null 2>&1
ep token create --user u2 --label plain 2>&1 | head -1; ep token create --user u2 --label ro --run-only 2>&1 | head -1; ep token create --user u2 --label zero --ttl 0 2>&1 | head -1; ep token create --user u2 --label zerorun --run-only --ttl 0 2>&1 | head -1
ep token list 2>&1 | sed 's/epk_[A-Za-z0-9_-]*/epk_RED/'
