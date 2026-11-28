#!/usr/bin/env bash
# fb: Part C (Linux): docs/api.md curl examples run as written (S, tokens and placeholders substituted), then the live auth matrix (fb-api.py).
# usage (WSL): bash fb-lin-api.sh <envpin-linux> <docs/api.md abs path>
SELF=$(dirname "$(readlink -f "$0")")
. "$SELF/fb-lin-lib.sh" "$1" || exit 9; DOCAPI=$2; [ -n "${T:-}" ] || exit 9; cd "$T" || exit 9
which jq curl python3 | tr '\n' ' '; echo
printf '%s
' '#!/usr/bin/env python3' 'import sys, json' 'args = [a for a in sys.argv[1:] if a != "-r"]' 'd = json.load(sys.stdin)' 'for k in args[0].lstrip(".").split("."): d = d[k]' 'print(d)' > "$T/bin/jq"; chmod +x "$T/bin/jq"  # minimal jq stand-in (jq is not installed in WSL)
fresh api1
export S=http://127.0.0.1:$PORT ENVPIN_TOKEN=$TOK ADMIN_TOKEN=$TOK
WP=$(sed -n 's/^web_password=//p' "$HOME/.envpin/data/admin-token.txt")
ep workspace new dev >/dev/null; ep user add ai-agent >/dev/null
printf 'v1-aaaaaaaaaaaa\n' | ep -w dev secrets set DB_PASSWORD >/dev/null; printf 'v2-bbbbbbbbbbbb\n' | ep -w dev secrets set DB_PASSWORD >/dev/null
ep -w dev secrets set OLD_KEY abcdefghijkl >/dev/null
python3 - "$DOCAPI" "$T/api-examples" "$WP" <<'PY'
import re, sys, os
doc = open(sys.argv[1], encoding="utf-8").read().split("## Examples", 1)[1]
out = sys.argv[2]; os.makedirs(out, exist_ok=True)
n = 0
for m in re.finditer(r"```(\w*)\n(.*?)```", doc, re.S):
    lang, body = m.groups()
    if lang != "sh": continue
    if body.strip().startswith("export S="): continue
    n += 1
    body = body.replace("<web password from admin-token.txt>", sys.argv[3]).replace("<backup passphrase>", "fbpass-12345")
    open(os.path.join(out, "ex%02d.sh" % n), "w").write(body)
print("extracted", n, "sh blocks from Examples")
PY
for f in "$T"/api-examples/ex*.sh; do
  echo; echo "##### $(basename $f)"; mask < "$f" | head -8
  echo "----- output:"
  (cd "$T/work-api1" && bash "$f" 2>&1 | mask | head -c 1500); echo; echo "[rc=${PIPESTATUS[0]}]"
done
echo; echo "##### files created by examples:"; ls -la "$T/work-api1" | awk '{print $1,$5,$NF}'; head -c 60 "$T/work-api1/dev.env" | sed 's/=.*/=<v>/' | head -3
echo; echo "##### PowerShell-form curl.exe example is covered on Windows."
unset ENVPIN_TOKEN ADMIN_TOKEN S; fresh api2; WP=$(sed -n "s/^web_password=//p" "$HOME/.envpin/data/admin-token.txt")
python3 -I "$SELF/fb-api.py" "http://127.0.0.1:$PORT" "$TOK" "$WP" "$DOCAPI" 2>&1 | mask
