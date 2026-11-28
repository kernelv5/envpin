#!/usr/bin/env bash
# fb: Part C matrix only. usage (WSL): bash fb-lin-api2.sh <envpin-linux> <docs/api.md>
SELF=$(dirname "$(readlink -f "$0")")
. "$SELF/fb-lin-lib.sh" "$1" || exit 9; DOCAPI=$2; [ -n "${T:-}" ] || exit 9; cd "$T" || exit 9
fresh api2
WP=$(sed -n 's/^web_password=//p' "$HOME/.envpin/data/admin-token.txt")
ep user add alice >/dev/null; ep token create --user alice --json 2>&1 | head -c 300 | mask; echo
python3 -I "$SELF/fb-api.py" "http://127.0.0.1:$PORT" "$TOK" "$WP" "$DOCAPI" 2>&1 | mask
