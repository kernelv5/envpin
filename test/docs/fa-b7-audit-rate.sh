#!/usr/bin/env bash
. "$(dirname "$0")/fa-lib.sh"; fa_init
fa_start_server
S=http://127.0.0.1:$PORT; H="Authorization: Bearer $TOK"
PW=$(sed -n 's/^web_password=//p' $HOME/.envpin/data/admin-token.txt)
printf 'audit-secret-val-1\n' | ep secrets set AU >/dev/null 2>&1
ep secrets get AU >/dev/null 2>&1
curl -s -H "$H" "$S/api/v1/workspaces/default/items/AU?reveal=true" -o /dev/null
ep run -- true >/dev/null 2>&1
export ENVPIN_BACKUP_PASSPHRASE=audit-pass-phrase-1
ep backup -o $T/a.etb >/dev/null 2>&1
ep restore $T/a.etb --yes >/dev/null 2>&1
curl -s -X POST -H 'Content-Type: application/json' -d "{\"username\":\"admin\",\"password\":\"$PW\"}" $S/api/v1/auth/login -o /dev/null -c $T/cj
curl -s -X POST -H 'Content-Type: application/json' -d '{"username":"admin","password":"wrong"}' $S/api/v1/auth/login -o /dev/null
ep secrets delete AU --yes >/dev/null 2>&1
echo "### distinct audit actions / results"
curl -s -H "$H" "$S/api/v1/audit?limit=1000" | python3 -c "
import sys,json,collections
ev=json.load(sys.stdin)['events']
c=collections.Counter((e['action'],e['result']) for e in ev); print(sorted(c.items()))
print('sample keys:', sorted(ev[0].keys()))
print('any AU value in audit:', any('audit-secret-val' in json.dumps(e) for e in ev))"
echo "### rate limit: what counts"
echo "bad cookie x15:"; for i in $(seq 1 15); do printf '%s ' $(curl -s -o /dev/null -w '%{http_code}' -H 'Cookie: envpin_session=nonexistentsession' $S/api/v1/auth/session); done; echo
echo "CSRF errors x15:"; for i in $(seq 1 15); do printf '%s ' $(curl -s -o /dev/null -w '%{http_code}' -b $T/cj -X POST -H 'Content-Type: application/json' -d '{"name":"zz"}' $S/api/v1/workspaces); done; echo
echo "valid token still ok: $(curl -s -o /dev/null -w '%{http_code}' -H "$H" $S/api/v1/ping)"
echo "wrong passwords x12:"; for i in $(seq 1 12); do printf '%s ' $(curl -s -o /dev/null -w '%{http_code}' -X POST -H 'Content-Type: application/json' -d '{"username":"admin","password":"bad"}' $S/api/v1/auth/login); done; echo
echo "valid token now: $(curl -s -o /dev/null -w '%{http_code}' -H "$H" $S/api/v1/ping)"
