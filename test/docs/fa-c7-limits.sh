#!/usr/bin/env bash
. "$(dirname "$0")/fa-lib.sh"; fa_init
fa_start_server
S=http://127.0.0.1:$PORT
mk() { python3 -c "import sys; sys.stdout.write('v'*int(sys.argv[1]))" $1; }
put() { # key len
  mk $2 > "$T/val"; python3 - "$T/val" "$1" "$S" "$TOK" <<'P'
import sys,json,urllib.request
v=open(sys.argv[1]).read()
req=urllib.request.Request(f"{sys.argv[3]}/api/v1/workspaces/default/items/{sys.argv[2]}",data=json.dumps({"value":v}).encode(),method="PUT",headers={"Authorization":"Bearer "+sys.argv[4],"Content-Type":"application/json"})
try: print(sys.argv[2], len(v), urllib.request.urlopen(req).status)
except Exception as e: print(sys.argv[2], len(v), 'ERR', e)
P
}
echo "### per-variable limit: BIG (3 chars): n = 3+len+2"
for L in 131066 131067 131068; do put BIG $L; ENVPIN_X=1 ep run -- sh -c 'echo ok-len=${#BIG}' 2>&1 | head -2 | cut -c1-200; echo "run rc=${PIPESTATUS[0]} (n=$((3+L+2)))"; done
