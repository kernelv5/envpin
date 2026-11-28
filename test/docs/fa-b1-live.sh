#!/usr/bin/env bash
# B: live security claim checks (loopback server, keyfile mode)
. "$(dirname "$0")/fa-lib.sh"; fa_init
fa_start_server
S=http://127.0.0.1:$PORT
D=$HOME/.envpin/data
echo "### B1 file permissions (stat %a)"
for f in "$HOME/.envpin" "$D" "$D/envpin.db" "$D/admin-token.txt" "$HOME/.envpin/master.key" "$HOME/.envpin/envpin-server.yaml" "$HOME/.envpin/config.yaml"; do echo "$(stat -c %a "$f") $f" | sed "s#$HOME#~#"; done
echo "master.key size: $(stat -c %s "$HOME/.envpin/master.key") bytes"
echo "### B2 token format"
echo "admin token length=${#TOK} prefix=${TOK:0:4}; base64url part decodes to: $(printf '%s' "${TOK:4}" | tr '_-' '/+' | sed 's/$/=/' | base64 -d 2>/dev/null | wc -c) bytes"
echo "### B3 clear/ciphertext content of envpin.db"
ep workspace new wsnamevisible >/dev/null
printf 'SECRETVALUE-aaaa-1111\n' | ep -w wsnamevisible secrets set MY_KEYNAME --tag tagvisible --desc "DESCRIPTION-needle-xyz" >/dev/null 2>&1
curl -s -X PUT -H "Authorization: Bearer $TOK" -H 'Content-Type: application/json' -d '{"value":"NOTEBODY-needle-777","type":"note","tags":["nt"]}' $S/api/v1/workspaces/wsnamevisible/items/mynotetitle -o /dev/null -w "put note %{http_code}\n"
ep user add labeluser >/dev/null
OUT=$(ep token create --user labeluser --label tokenlabelvisible --ttl 1h 2>&1); UT=$(echo "$OUT" | grep -o 'epk_[A-Za-z0-9_-]*'|head -1)
sleep 0.5
for n in SECRETVALUE-aaaa DESCRIPTION-needle NOTEBODY-needle MY_KEYNAME tagvisible wsnamevisible tokenlabelvisible labeluser mynotetitle '$argon2id$' "$(printf '%s' "$UT" | sha256sum | cut -d' ' -f1)" "$UT" "$TOK" "$(grep -o 'web_password=.*' $D/admin-token.txt | cut -d= -f2)"; do
  c=$(grep -a -c -F -- "$n" "$D/envpin.db"); echo "occurrences($(echo "$n"|cut -c1-24)...)=$c"
done
echo "### B4 audit content: never values/tokens; fields"
curl -s -H "Authorization: Bearer $TOK" "$S/api/v1/audit?limit=5" | head -c 900; echo
curl -s -H "Authorization: Bearer $TOK" "$S/api/v1/audit?limit=1000" > "$T/audit.json"
for n in SECRETVALUE NOTEBODY "$UT" "$TOK"; do echo "audit contains $(echo $n|cut -c1-14): $(grep -c -F -- "$n" "$T/audit.json")"; done
echo "### B5 headers (plain HTTP)"
curl -s -D - -o /dev/null $S/api/v1/version | tr -d '\r'
echo "--- /api with auth"; curl -s -D - -o /dev/null -H "Authorization: Bearer $TOK" $S/api/v1/ping | tr -d '\r' | grep -i "cache-control\|strict"
echo "--- UI root"; curl -s -D - -o /dev/null $S/ | tr -d '\r' | head -12
echo "### B6 cookie attrs (login)"
PW=$(sed -n 's/^web_password=//p' $D/admin-token.txt)
curl -s -D - -o /dev/null -X POST -H 'Content-Type: application/json' -d "{\"username\":\"admin\",\"password\":\"$PW\"}" $S/api/v1/auth/login | tr -d '\r' | grep -i "set-cookie\|HTTP/" | sed 's/=[A-Za-z0-9_-]\{20,\};/=<sid>;/'
echo "### B7 CSRF: cookie write without header"
curl -s -c "$T/cj" -o /dev/null -X POST -H 'Content-Type: application/json' -d "{\"username\":\"admin\",\"password\":\"$PW\"}" $S/api/v1/auth/login
curl -s -b "$T/cj" -X POST -H 'Content-Type: application/json' -d '{"name":"csrfws"}' $S/api/v1/workspaces -w " code=%{http_code}\n"
echo "### B9 revocation next request"
ID=$(echo "$OUT" | grep -o 'tok_[a-z0-9]*'|head -1)
echo "before: $(curl -s -o /dev/null -w '%{http_code}' -H "Authorization: Bearer $UT" $S/api/v1/ping)"
ep token revoke $ID >/dev/null
echo "after revoke: $(curl -s -o /dev/null -w '%{http_code}' -H "Authorization: Bearer $UT" $S/api/v1/ping)"
echo "### B10 narrowed token is never admin"
ep user add narrowadm --admin >/dev/null
ep workspace new nw >/dev/null
NT=$(ep token create --user narrowadm --workspace nw --label narrow 2>&1 | grep -o 'epk_[A-Za-z0-9_-]*'|head -1)
echo "narrow admin-user token: create token -> $(curl -s -o /dev/null -w '%{http_code}' -X POST -H "Authorization: Bearer $NT" -H 'Content-Type: application/json' -d '{"user":"narrowadm"}' $S/api/v1/tokens)  list users -> $(curl -s -o /dev/null -w '%{http_code}' -H "Authorization: Bearer $NT" $S/api/v1/users) audit -> $(curl -s -o /dev/null -w '%{http_code}' -H "Authorization: Bearer $NT" $S/api/v1/audit) backup-> $(curl -s -o /dev/null -w '%{http_code}' -X POST -H "Authorization: Bearer $NT" $S/api/v1/backup)"
echo "### B11 run-only token: every value endpoint"
ep user add ro >/dev/null; ep user grant ro wsnamevisible --read >/dev/null
RT=$(ep token create --user ro --workspace wsnamevisible --run-only --label runonly 2>&1 | grep -o 'epk_[A-Za-z0-9_-]*'|head -1)
H="Authorization: Bearer $RT"
W=$S/api/v1/workspaces/wsnamevisible
for u in "GET $W/items" "GET $W/items/MY_KEYNAME" "GET $W/items/MY_KEYNAME?reveal=true" "GET $W/items/MY_KEYNAME/versions" "GET $W/items/MY_KEYNAME/versions?reveal=true" "GET $W/items/mynotetitle?reveal=true" "GET $S/api/v1/export?workspace=wsnamevisible" "GET $S/api/v1/workspaces/wsnamevisible/export" "POST $S/api/v1/env"; do
  m=${u%% *}; url=${u#* }
  body=""; [ $m = POST ] && body='-H Content-Type:application/json -d {"workspace":"wsnamevisible","shell":"json","purpose":"load"}'
  echo "$m ${url#$S} -> $(curl -s -X $m -H "$H" $body -o "$T/r" -w '%{http_code}' "$url") $(head -c 110 "$T/r" | tr '
' ' ')"
done
echo "run-only env purpose=run:"; curl -s -X POST -H "$H" -H 'Content-Type: application/json' -d '{"workspace":"wsnamevisible","shell":"json","purpose":"run"}' $S/api/v1/env | head -c 200; echo
echo "### B12 ports: server listens only on loopback"
ss -ltn 2>/dev/null | grep ":$PORT " 
echo "### B13 server log content"
grep -c -F "$TOK" "$T/s.out"; grep -c -F "SECRETVALUE" "$T/s.out"; grep -c "$PW" "$T/s.out"
echo "### B8 rate limit (last: blocks loopback for a minute)"
for i in $(seq 1 12); do printf '%s ' "$(curl -s -o /dev/null -w '%{http_code}' -H 'Authorization: Bearer epk_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa' $S/api/v1/ping)"; done; echo
echo "valid token after 10 failures (same IP): $(curl -s -o /dev/null -w '%{http_code}' -H "Authorization: Bearer $TOK" $S/api/v1/ping)"
curl -s -D - -o /dev/null -H "Authorization: Bearer $TOK" $S/api/v1/ping | tr -d '' | head -8
echo "wait 62s; valid again?"; sleep 62
echo "valid token after window: $(curl -s -o /dev/null -w '%{http_code}' -H "Authorization: Bearer $TOK" $S/api/v1/ping)"
