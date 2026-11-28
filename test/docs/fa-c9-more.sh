#!/usr/bin/env bash
. "$(dirname "$0")/fa-lib.sh"; fa_init
printf '#!/bin/sh\nif [ -s "$1" ]; then printf "\nedited" >> "$1"; else printf "first body" > "$1"; fi\n' > "$T/bin/fakeed"; chmod +x "$T/bin/fakeed"; export EDITOR=fakeed
fa_start_server
S=http://127.0.0.1:$PORT
setv() { printf '%s\n' "$2" | ep secrets set "$1" "${@:3}" >/dev/null 2>&1; }
setv SEC1 'secretvalue-1' --tag t1
ep notes add "My Note" --tag n1 --desc "nd" 2>&1 | tail -1
ep notes edit "My Note" 2>&1 | tail -1
echo "### notes in show/export/load"
ep show --type note 2>&1
ep export --format env --yes 2>&1 | head -5
ep export --format json --yes 2>&1 | python3 -c "import sys,json; d=json.load(sys.stdin); print(type(d).__name__, [ (i['key'],i['type']) for i in (d if isinstance(d,list) else d.get('items',d))])" 
ep export --type note --yes --format json 2>&1 | head -c 200; echo
echo "### load skips notes"; cat > "$T/l.sh" <<'L'
eval "$(ep shell init bash)"; ep load; echo "keys: ${ENVPIN_LOADED-}"
L
bash "$T/l.sh" 2>&1
echo "### overwrite never turns secret into note"
printf '{"SEC1":"newval-123456"}' > "$T/a.json"; ep import "$T/a.json" 2>&1 | tail -1; ep import "$T/a.json" --overwrite 2>&1 | tail -1
printf '[{"key":"My Note","value":"x","type":"secret"}]' > "$T/b.json"; ep import "$T/b.json" --overwrite 2>&1 | tail -2
echo "### UTF-16 import"
printf 'U16_KEY=utf16value-1\n' | iconv -f UTF-8 -t UTF-16 > "$T/u16.env"; ep import "$T/u16.env" 2>&1 | tail -1
echo "### empty value skipped w/ warning"
printf 'EMPTY_ONE=\nOKK=okvalue-1\n' > "$T/e.env"; ep import "$T/e.env" 2>&1 | tail -3
echo "### import tag applied to all"
ep show --tag imp 2>&1 | head -1; printf 'T_A=aaaa1111\nT_B=bbbb2222\n' > "$T/t.env"; ep import "$T/t.env" --tag imp --tag two 2>&1 | tail -1; ep show --tag imp --tag two | grep -c '^T_'
echo "### users"
ep user add alice --password <<< $'pw-alice-12345\npw-alice-12345' 2>&1 | tail -1
ep user add bot 2>&1 | tail -1
ep user list 2>&1
echo "### user delete asks; deletes tokens"
ep token create --user bot --label bt 2>&1 | head -1
ep user delete bot <<< n 2>&1 | tail -1
ep user delete bot --yes 2>&1 | tail -1; ep token list 2>&1 | grep -c ' bot '
echo "### secrets delete asks"
ep secrets delete SEC1 <<< n 2>&1 | tail -1; ep show --search SEC1 | wc -l
echo "### logout"
ep logout 2>&1; ep ping 2>&1 | head -2; ls "$HOME/.envpin"
echo "### status when logged out"
ep status 2>&1 | head -4
