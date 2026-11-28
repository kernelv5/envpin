#!/usr/bin/env bash
# T24 docs QA part C (2): the curl examples of docs/api.md executed as written. usage: api_check2.sh <url> <admin-token> <workdir>
S=$1; ADMIN_TOKEN=$2; ENVPIN_TOKEN=$2; W=$3; mkdir -p "$W"; cd "$W"
c() { curl -s -o "$W/body" -D "$W/hdr" -w '%{http_code}' "$@"; }
show() { echo "status=$1"; head -c ${2:-250} "$W/body"; echo; }
echo "-- list tags"; show $(c -H "Authorization: Bearer $ENVPIN_TOKEN" "$S/api/v1/workspaces/dev/items?tag=backend&tag=postgres&type=secret&mask=true")
echo "-- put doc example"; show $(c -X PUT -H "Authorization: Bearer $ENVPIN_TOKEN" -H "Content-Type: application/json" -d '{"value":"s3cr3t-value","type":"secret","sensitive":true,"tags":["backend","postgres"],"description":"Main Postgres"}' "$S/api/v1/workspaces/dev/items/DB_PASSWORD")
echo "-- put again (200)"; show $(c -X PUT -H "Authorization: Bearer $ENVPIN_TOKEN" -H "Content-Type: application/json" -d '{"value":"s3cr3t-value2","type":"secret","sensitive":true,"tags":["backend","postgres"],"description":"Main Postgres"}' "$S/api/v1/workspaces/dev/items/DB_PASSWORD") 60
echo "-- versions mask"; show $(c -H "Authorization: Bearer $ENVPIN_TOKEN" "$S/api/v1/workspaces/dev/items/DB_PASSWORD/versions?mask=true") 400
echo "-- rollback"; show $(c -X POST -H "Authorization: Bearer $ENVPIN_TOKEN" -H "Content-Type: application/json" -d '{"version":2}' "$S/api/v1/workspaces/dev/items/DB_PASSWORD/rollback") 120
echo "-- put OLD_KEY then delete"; c -X PUT -H "Authorization: Bearer $ENVPIN_TOKEN" -H "Content-Type: application/json" -d '{"value":"abcdefghijk","type":"secret","sensitive":true}' "$S/api/v1/workspaces/dev/items/OLD_KEY" >/dev/null
show $(c -X DELETE -H "Authorization: Bearer $ENVPIN_TOKEN" "$S/api/v1/workspaces/dev/items/OLD_KEY")
echo "-- note key with space"; c -X PUT -H "Authorization: Bearer $ENVPIN_TOKEN" -H "Content-Type: application/json" -d '{"value":"note text","type":"note","sensitive":true}' "$S/api/v1/workspaces/dev/items/Prod%20runbook" ; echo; show $(c -H "Authorization: Bearer $ENVPIN_TOKEN" "$S/api/v1/workspaces/dev/items/Prod%20runbook") 150
echo "-- token create run-only per doc"; show $(c -X POST -H "Authorization: Bearer $ADMIN_TOKEN" -H "Content-Type: application/json" -d '{"user":"ai-agent","workspaces":["dev"],"run_only":true,"ttl":"24h","label":"claude-code laptop"}' "$S/api/v1/tokens") 400 | sed 's/epk_[A-Za-z0-9_-]*/epk_<r>/'
TID=$(sed -n 's/.*"id":"\(tok_[a-z0-9]*\)".*/\1/p' body | head -1); echo "id=$TID"
echo "-- token list (keys)"; show $(c -H "Authorization: Bearer $ADMIN_TOKEN" "$S/api/v1/tokens") 300
echo "-- revoke"; show $(c -X DELETE -H "Authorization: Bearer $ADMIN_TOKEN" "$S/api/v1/tokens/$TID")
echo "-- audit examples"; show $(c -H "Authorization: Bearer $ADMIN_TOKEN" "$S/api/v1/audit?action=read&result=ok&limit=50") 150; show $(c -H "Authorization: Bearer $ADMIN_TOKEN" "$S/api/v1/audit?user=ai-agent&since=2026-11-25T00:00:00Z") 200
echo "-- export"; show $(c -H "Authorization: Bearer $ENVPIN_TOKEN" "$S/api/v1/workspaces/dev/export?format=env" -o dev.env) 0; head -3 dev.env
echo "-- backup/restore"; show $(c -X POST -H "Authorization: Bearer $ADMIN_TOKEN" -H "Content-Type: application/json" -d '{"passphrase":"backup passphrase"}' "$S/api/v1/backup" -o envpin.etb) 0; ls -l envpin.etb
show $(c -X POST -H "Authorization: Bearer $ADMIN_TOKEN" -H "X-Backup-Passphrase: wrong passphrase" -H "Content-Type: application/octet-stream" --data-binary "@envpin.etb" "$S/api/v1/restore") 150
echo "-- import w/ params"; show $(c -X POST -H "Authorization: Bearer $ADMIN_TOKEN" -H "Content-Type: text/plain" --data-binary $'Q_ONE=qqqqqqqq\n' "$S/api/v1/workspaces/dev/import?overwrite=true&tag=x&format=env") 200
echo "-- settings/server"; show $(c -H "Authorization: Bearer $ADMIN_TOKEN" "$S/api/v1/settings") 300; show $(c -H "Authorization: Bearer $ADMIN_TOKEN" "$S/api/v1/server") 300
echo "-- workspace delete force"; c -X POST -H "Authorization: Bearer $ADMIN_TOKEN" -H "Content-Type: application/json" -d '{"name":"tmpws"}' "$S/api/v1/workspaces" >/dev/null; c -X PUT -H "Authorization: Bearer $ADMIN_TOKEN" -H "Content-Type: application/json" -d '{"value":"abcdefghijk","type":"secret","sensitive":true}' "$S/api/v1/workspaces/tmpws/items/K1" >/dev/null
show $(c -X DELETE -H "Authorization: Bearer $ADMIN_TOKEN" "$S/api/v1/workspaces/tmpws"); show $(c -X DELETE -H "Authorization: Bearer $ADMIN_TOKEN" "$S/api/v1/workspaces/tmpws?force=true")
echo "-- HEAD authenticated"; curl -s -I -H "Authorization: Bearer $ADMIN_TOKEN" "$S/api/v1/workspaces" | head -3
echo "-- users + grants + password"; show $(c -H "Authorization: Bearer $ADMIN_TOKEN" "$S/api/v1/users") 200
