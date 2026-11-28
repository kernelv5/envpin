#!/usr/bin/env bash
# T24 docs QA part C: checks statements of docs/api.md against a live server.
# usage: api_check.sh <base-url> <admin-token> <runonly-token-file> <workdir>
S=$1; AT=$2; RO=$(cat "$3"); W=$4
mkdir -p "$W"; cd "$W" || exit 1
H() { echo "== $*"; }
c() { curl -s -o "$W/body" -D "$W/hdr" -w '%{http_code}' "$@"; }
show() { echo "status=$1"; head -c ${2:-300} "$W/body"; echo; }
A=(-H "Authorization: Bearer $AT")
J=(-H "Content-Type: application/json")
H "health/version/openapi/ping"
show $(c "$S/api/v1/health")
show $(c "$S/api/v1/version")
show $(c "$S/api/v1/openapi.yaml") 60
grep -i -E '^(x-envpin-version|content-security-policy|x-frame-options|x-content-type-options|referrer-policy|cache-control|strict-transport)' hdr
show $(c "${A[@]}" "$S/api/v1/ping")
H "HEAD on GET"
curl -s -I "$S/api/v1/health" | head -5
H "405 method_not_allowed with Allow"
show $(c -X DELETE "$S/api/v1/health"); grep -i '^allow' hdr
show $(c -X PATCH "${A[@]}" "$S/api/v1/workspaces"); grep -i '^allow' hdr
H "401 missing / invalid token"
show $(c "$S/api/v1/workspaces")
show $(c -H "Authorization: Bearer epk_bad" "$S/api/v1/workspaces")
H "login: wrong pw / empty / unknown field / bad json"
show $(c -X POST "${J[@]}" -d '{"username":"admin","password":"wrong"}' "$S/api/v1/auth/login")
show $(c -X POST "${J[@]}" -d '{"username":"","password":""}' "$S/api/v1/auth/login")
show $(c -X POST "${J[@]}" -d '{"username":"admin","password":"x","extra":1}' "$S/api/v1/auth/login")
show $(c -X POST "${J[@]}" -d '{bad' "$S/api/v1/auth/login")
H "token on /auth/logout, /auth/session"
show $(c -X POST "${A[@]}" "$S/api/v1/auth/logout")
show $(c "${A[@]}" "$S/api/v1/auth/session")
H "session login"
PW=$(grep '^web_password=' "$5" | cut -d= -f2-)
show $(c -c cj.txt -X POST "${J[@]}" -d "{\"username\":\"admin\",\"password\":\"$PW\"}" "$S/api/v1/auth/login") 200
grep -i '^set-cookie' hdr | sed 's/=[^;]*;/=<v>;/'
CSRF=$(curl -s -b cj.txt "$S/api/v1/auth/session" | sed -n 's/.*"csrf_token":"\([^"]*\)".*/\1/p')
curl -s -b cj.txt "$S/api/v1/auth/session"; echo
echo "-- PUT without CSRF"; show $(c -X PUT -b cj.txt "${J[@]}" -d '{"value":"abcdefgh12345","type":"secret","sensitive":true}' "$S/api/v1/workspaces/dev/items/API_TOKEN")
echo "-- PUT with CSRF"; show $(c -X PUT -b cj.txt -H "X-CSRF-Token: $CSRF" "${J[@]}" -d '{"value":"abcdefgh12345","type":"secret","sensitive":true}' "$S/api/v1/workspaces/dev/items/API_TOKEN")
echo "-- PUT update (200)"; show $(c -X PUT "${A[@]}" "${J[@]}" -d '{"value":"abcdefgh12346","type":"secret","sensitive":true}' "$S/api/v1/workspaces/dev/items/API_TOKEN")
echo "-- logout"; show $(c -X POST -b cj.txt -H "X-CSRF-Token: $CSRF" "$S/api/v1/auth/logout")
echo "-- session after logout"; show $(c -b cj.txt "$S/api/v1/auth/session")
H "who can call what: run-only"
show $(c -H "Authorization: Bearer $RO" "$S/api/v1/workspaces/ai-agent/items")
show $(c -H "Authorization: Bearer $RO" "$S/api/v1/workspaces/ai-agent/items?mask=true")
show $(c -H "Authorization: Bearer $RO" "$S/api/v1/workspaces/ai-agent/items/DB_PASSWORD")
show $(c -H "Authorization: Bearer $RO" "$S/api/v1/workspaces/ai-agent/items/DB_PASSWORD/versions?mask=true")
show $(c -H "Authorization: Bearer $RO" "$S/api/v1/workspaces/ai-agent/export?format=env")
show $(c -X POST -H "Authorization: Bearer $RO" "${J[@]}" -d '{"workspace":"ai-agent","tags":[],"shell":"json","purpose":"run"}' "$S/api/v1/env") 120
show $(c -X POST -H "Authorization: Bearer $RO" "${J[@]}" -d '{"workspace":"ai-agent","shell":"bash","purpose":"run"}' "$S/api/v1/env")
show $(c -X POST -H "Authorization: Bearer $RO" "${J[@]}" -d '{"workspace":"ai-agent","shell":"json","purpose":"load"}' "$S/api/v1/env")
echo "-- run-only: other workspace (404?)"; show $(c -H "Authorization: Bearer $RO" "$S/api/v1/workspaces/dev/items")
echo "-- run-only workspaces"; show $(c -H "Authorization: Bearer $RO" "$S/api/v1/workspaces")
echo "-- run-only users (admin only)"; show $(c -H "Authorization: Bearer $RO" "$S/api/v1/users")
H "env admin: bash script field & vars"
show $(c -X POST "${A[@]}" "${J[@]}" -d '{"workspace":"dev","tags":["backend"],"shell":"bash"}' "$S/api/v1/env") 250
show $(c -X POST "${A[@]}" "${J[@]}" -d '{"workspace":"dev","tags":["backend"],"shell":"json","purpose":"run"}' "$S/api/v1/env") 120 | sed 's/"value":"[^"]*"/"value":"<v>"/g'
H "reveal / mask"
show $(c "${A[@]}" "$S/api/v1/workspaces/dev/items/DB_PASSWORD") 200
show $(c "${A[@]}" "$S/api/v1/workspaces/dev/items/DB_PASSWORD?mask=true") 200
show $(c "${A[@]}" "$S/api/v1/workspaces/dev/items/DB_PASSWORD?reveal=true") 200
show $(c "${A[@]}" "$S/api/v1/audit?action=reveal&limit=3") 400
H "limits"
python -I - <<PY
import os
w=os.environ.get('W') or r'$W'
def wr(n,s): open(os.path.join(w,n),'wb').write(s)
wr('v1m.json', b'{"value":"'+b'a'*(1048576+1)+b'","type":"secret","sensitive":true}')
wr('v1m_ok.json', b'{"value":"'+b'a'*(1048576)+b'","type":"secret","sensitive":true}')
wr('put8m.json', b'{"value":"'+b'a'*(8*1048576)+b'","type":"secret","sensitive":true}')
wr('json64k.json', b'{"name":"'+b'a'*(65536)+b'"}')
wr('imp16m.env', b'A=b\n'*(4*1048576+10))
wr('rest64m.bin', b'x'*(64*1048576+10))
PY
echo "-- value 1MiB+1 (400)"; show $(c -X PUT "${A[@]}" "${J[@]}" --data-binary @v1m.json "$S/api/v1/workspaces/dev/items/BIGV")
echo "-- value exactly 1MiB (200/201)"; show $(c -X PUT "${A[@]}" "${J[@]}" --data-binary @v1m_ok.json "$S/api/v1/workspaces/dev/items/BIGV") 120
echo "-- PUT body >8MiB (413)"; show $(c -X PUT "${A[@]}" "${J[@]}" --data-binary @put8m.json "$S/api/v1/workspaces/dev/items/BIGV2") 120
echo "-- JSON body >64KiB on POST /workspaces (413)"; show $(c -X POST "${A[@]}" "${J[@]}" --data-binary @json64k.json "$S/api/v1/workspaces") 120
echo "-- JSON body >64KiB on login (413?)"; show $(c -X POST "${J[@]}" --data-binary @json64k.json "$S/api/v1/auth/login") 120
echo "-- import >16MiB (413)"; show $(c -X POST "${A[@]}" -H "Content-Type: text/plain" --data-binary @imp16m.env "$S/api/v1/workspaces/dev/import") 120
echo "-- restore >64MiB (413)"; show $(c -X POST "${A[@]}" -H "X-Backup-Passphrase: backup-pass-1" -H "Content-Type: application/octet-stream" --data-binary @rest64m.bin "$S/api/v1/restore") 120
H "backup passphrase rules"
for p in "short77" "$(printf 'a%.0s' $(seq 1 1025))" " leadspace1" "trailspace1 " "okpassphrase" "$(printf 'a%.0s' $(seq 1 1024))" "bad\u0001ctrl12"; do
  printf '{"passphrase":"%s"}' "$p" > pp.json
  code=$(c -X POST "${A[@]}" "${J[@]}" --data-binary @pp.json "$S/api/v1/backup" -o /dev/null); echo "len=${#p} -> $code $(head -c 120 "$W/body" | tr -d '\0' | head -c 120)"
done
H "audit limit"
for l in "" 5 1000 1001 99999 0 -1 abc; do
  code=$(c "${A[@]}" "$S/api/v1/audit${l:+?limit=$l}"); echo "limit=[$l] -> $code count=$(grep -o '"action"' body | wc -l)  $(head -c 100 body | tr -d '\n')"
done
H "invisible workspace 404"
show $(c "${A[@]}" "$S/api/v1/workspaces/nope/items")
