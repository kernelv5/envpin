#!/usr/bin/env bash
# QA T16 on Linux: two servers with separate HOME/data/master keys. Usage: qa_t16_linux.sh /path/to/ep [winDir]
# winDir (optional) holds win.etb + win.token made on Windows (passphrase cross-os-passphrase); a Linux backup is left in winDir/linux.etb
set -u
E=${1:?exe}; WIN=${2:-}
PASS='correct horse battery'
fails=0
ok() { if [ "$2" = 1 ]; then echo "PASS  $1"; else echo "FAIL  $1  ${3-}"; fails=$((fails+1)); fi; }
has() { case $2 in *"$1"*) return 0;; *) return 1;; esac; }
ROOT=$(mktemp -d /tmp/qa16.XXXXXX)
PIDS=()
cleanup() { for p in "${PIDS[@]}"; do kill $p 2>/dev/null; done; sleep 0.5; rm -rf "$ROOT"; }
trap cleanup EXIT
mksrv() { # name port -> sets vars
  local n=$1 port=$2 d=$ROOT/$1; mkdir -p $d/home
  eval "${n}_D=$d; ${n}_PORT=$port; ${n}_URL=http://127.0.0.1:$port"
  ( export HOME=$d/home XDG_CONFIG_HOME=$d/home/.config ENVPIN_CONFIG=$d/server.yaml ENVPIN_CLIENT_CONFIG=$d/client.yaml \
      ENVPIN_STORAGE_DATA_DIR=$d/data ENVPIN_UNLOCK_KEY_FILE=$d/master.key ENVPIN_LISTEN_PORT=$port
    exec $E server >$d/server.out 2>$d/server.err ) &
  PIDS+=($!)
  for i in $(seq 60); do curl -fs http://127.0.0.1:$port/api/v1/health >/dev/null && break; sleep 0.2; done
  eval "${n}_TOK=\$(grep -o 'epk_[A-Za-z0-9_-]*' $d/data/admin-token.txt | head -1)"
  eval "${n}_PW=\$(sed -n 's/^web_password=//p' $d/data/admin-token.txt)"
}
cli() { # srv token args...  (stdin passed through)
  local n=$1 tok=$2; shift 2
  local d=$ROOT/$n; local url; eval "url=\$${n}_URL"
  HOME=$d/home XDG_CONFIG_HOME=$d/home/.config ENVPIN_CONFIG=$d/server.yaml ENVPIN_CLIENT_CONFIG=$d/client.yaml ENVPIN_SERVER=$url ENVPIN_TOKEN=$tok "$E" "$@"
}
api() { # srv token method path [data]
  local n=$1 tok=$2 m=$3 p=$4 data=${5-}; local url; eval "url=\$${n}_URL"
  if [ -n "$data" ]; then curl -s -X $m -H "Authorization: Bearer $tok" -H 'Content-Type: application/json' --data-binary "$data" "$url$p"
  else curl -s -X $m -H "Authorization: Bearer $tok" "$url$p"; fi
}
code() { local n=$1 tok=$2 m=$3 p=$4; shift 4; local url; eval "url=\$${n}_URL"; curl -s -o /dev/null -w '%{http_code}' -X $m -H "Authorization: Bearer $tok" "$@" "$url$p"; }
jget() { python3 -c "import json,sys; d=json.load(sys.stdin); print(eval(sys.argv[1]))" "$1"; }

mkdir -p $ROOT; mksrv A $((20000 + RANDOM % 8000)); mksrv B $((30000 + RANDOM % 8000))
ok "linux servers up" $([ -n "$A_TOK" ] && [ -n "$B_TOK" ] && echo 1 || echo 0)
cmp -s $ROOT/A/master.key $ROOT/B/master.key && ok "different master keys" 0 || ok "different master keys" 1

HOSTILE=$'he said "hi" & \'yo\' `tick` $HOME %PATH% ; rm -rf \\ \\n\nline2secret\r\nline3 \xc3\xbcn\xc3\xaf-\xc3\xa7\xf0\x9f\x98\x80'
put() { python3 - "$@" <<'PY' | curl -s -o /dev/null -w '%{http_code}' -X PUT -H "Authorization: Bearer $TOK" -H 'Content-Type: application/json' --data-binary @- "$URL/api/v1/workspaces/$WS/items/$KEY"
import json,sys,os
d={"value":os.environ["VAL"]}
d.update(json.loads((os.environ.get("EXTRA") or "{}")))
print(json.dumps(d))
PY
}
pp() { TOK=$A_TOK URL=$A_URL WS=$1 KEY=$2 VAL=$3 EXTRA=${4-} put; }
api A $A_TOK POST /api/v1/workspaces '{"name":"proj"}' >/dev/null
pp default SEC_PLAIN 'zzLinuxSecret111' '{"description":"descQAMARK"}' >/dev/null
pp default SEC_HOSTILE "$HOSTILE" >/dev/null
pp default MY_NOTE $'# LNOTEBODY\nline2 $x' '{"type":"note"}' >/dev/null
for n in 1 2 3; do pp default HIST "lhist-v$n" >/dev/null; done
pp proj PROJ_S 'projLinux222' >/dev/null
api A $A_TOK POST /api/v1/users '{"name":"alice","password":"AlicePassw0rd-QA!"}' >/dev/null
AID=$(api A $A_TOK GET /api/v1/users | jget "[u['id'] for u in d['users'] if u['name']=='alice'][0]")
api A $A_TOK POST /api/v1/users/$AID/grants '{"workspace":"proj","access":"read-write"}' >/dev/null
ALICE=$(api A $A_TOK POST /api/v1/tokens '{"user":"alice","label":"alice-cli","ttl":"720h"}' | jget "d['token']")
NARROW=$(api A $A_TOK POST /api/v1/tokens '{"workspaces":["proj"],"label":"narrow"}' | jget "d['token']")
RO=$(api A $A_TOK POST /api/v1/tokens '{"read_only":true,"label":"ro"}' | jget "d['token']")
RUN=$(api A $A_TOK POST /api/v1/tokens '{"run_only":true,"label":"run"}' | jget "d['token']")
api B $B_TOK POST /api/v1/workspaces '{"name":"onlyB"}' >/dev/null
TOK=$B_TOK URL=$B_URL WS=default KEY=B_ONLY VAL=bonly EXTRA= put >/dev/null
api B $B_TOK POST /api/v1/users '{"name":"bob","password":"BobPassw0rd-QA!"}' >/dev/null

# web sessions
BCK=$ROOT/bcookie
curl -s -c $BCK -o /dev/null -X POST -H 'Content-Type: application/json' -d "{\"username\":\"admin\",\"password\":\"$B_PW\"}" $B_URL/api/v1/auth/login
sess() { curl -s -o /dev/null -w '%{http_code}' -b $BCK $B_URL/api/v1/auth/session; }
ok "B session valid before" $([ "$(sess)" = 200 ] && echo 1 || echo 0)

F=$ROOT/a.etb
ENVPIN_BACKUP_PASSPHRASE=$PASS cli A $A_TOK backup -o $F >$ROOT/o 2>$ROOT/e; rc=$?
ok "linux cli backup exit 0" $([ $rc = 0 ] && echo 1 || echo 0) "$(cat $ROOT/e)"
perm=$(stat -c %a $F); ok "backup file mode 600 (got $perm)" $([ "$perm" = 600 ] && echo 1 || echo 0)
ENVPIN_BACKUP_PASSPHRASE=$PASS cli A $A_TOK backup -o $F >/dev/null 2>$ROOT/e; rc=$?
ok "no overwrite w/o --force" $([ $rc != 0 ] && has "already exists" "$(cat $ROOT/e)" && echo 1 || echo 0)
umask 022; ENVPIN_BACKUP_PASSPHRASE=$PASS cli A $A_TOK backup -o $ROOT/a2.etb >/dev/null 2>&1; perm=$(stat -c %a $ROOT/a2.etb); ok "mode 600 even with umask 022 ($perm)" $([ "$perm" = 600 ] && echo 1 || echo 0)
ENVPIN_BACKUP_PASSPHRASE=$PASS cli A $A_TOK backup -o $ROOT/a2.etb --force >/dev/null 2>&1; perm=$(stat -c %a $ROOT/a2.etb); ok "--force keeps/sets 600 ($perm)" $([ "$perm" = 600 ] && echo 1 || echo 0)
chmod 644 $ROOT/a2.etb; ENVPIN_BACKUP_PASSPHRASE=$PASS cli A $A_TOK backup -o $ROOT/a2.etb --force >/dev/null 2>&1; perm=$(stat -c %a $ROOT/a2.etb); ok "--force over a 644 file ends at 600 ($perm)" $([ "$perm" = 600 ] && echo 1 || echo 0)
# symlink target
ln -s $ROOT/victim $ROOT/link.etb; echo keep > $ROOT/victim
ENVPIN_BACKUP_PASSPHRASE=$PASS cli A $A_TOK backup -o $ROOT/link.etb >/dev/null 2>$ROOT/e; echo "symlink output w/o --force: rc=$? $(cat $ROOT/e | head -2)"
ok "backup through dangling/existing symlink w/o --force refused, victim intact" $([ "$(cat $ROOT/victim)" = keep ] && echo 1 || echo 0)
ENVPIN_BACKUP_PASSPHRASE=$PASS cli A $A_TOK backup -o $ROOT/link.etb --force >/dev/null 2>$ROOT/e; echo "symlink output WITH --force: rc=$? ; link now: $(ls -l $ROOT/link.etb | cut -c1-10) victim size $(stat -c %s $ROOT/victim)"

# clear text scan
for n in zzLinuxSecret111 descQAMARK LNOTEBODY lhist projLinux222 epk_ alice AlicePassw0rd argon2 SEC_PLAIN MY_NOTE proj admin default workspace "$ALICE" "$A_PW"; do
  if grep -aqF -- "$n" $F; then ok "no plaintext '$n' in backup" 0; else ok "no plaintext '$n' in backup" 1; fi
done

# authz
for t in alice:$ALICE narrow:$NARROW ro:$RO run:$RUN; do
  nm=${t%%:*}; tk=${t#*:}
  c=$(code A $tk POST /api/v1/backup -H 'Content-Type: application/json' -d '{"passphrase":"abcdefgh1234"}'); ok "backup as $nm -> 403 ($c)" $([ $c = 403 ] && echo 1 || echo 0)
  c=$(code A $tk POST /api/v1/restore -H "X-Backup-Passphrase: $PASS" --data-binary @$F); ok "restore as $nm -> 403 ($c)" $([ $c = 403 ] && echo 1 || echo 0)
done
c=$(code A "" POST /api/v1/backup -H 'Content-Type: application/json' -d '{"passphrase":"abcdefgh1234"}'); ok "backup no auth -> 401 ($c)" $([ $c = 401 ] && echo 1 || echo 0)

state() { api B $B_TOK GET /api/v1/workspaces/default/items | jget "','.join(sorted(i['key'] for i in d['items']))"; }
S0=$(state)
# failure modes
c=$(code B $B_TOK POST /api/v1/restore -H 'X-Backup-Passphrase: wrongwrongwrong' --data-binary @$F); ok "restore wrong passphrase -> 400 ($c)" $([ $c = 400 ] && echo 1 || echo 0)
head -c 1000 $F > $ROOT/trunc.etb; c=$(code B $B_TOK POST /api/v1/restore -H "X-Backup-Passphrase: $PASS" --data-binary @$ROOT/trunc.etb); ok "truncated -> 400 ($c)" $([ $c = 400 ] && echo 1 || echo 0)
python3 - $F $ROOT/tamper.etb <<'PY'
import sys; b=bytearray(open(sys.argv[1],'rb').read()); b[len(b)//2]^=1; open(sys.argv[2],'wb').write(b)
PY
c=$(code B $B_TOK POST /api/v1/restore -H "X-Backup-Passphrase: $PASS" --data-binary @$ROOT/tamper.etb); ok "tampered -> 400 ($c)" $([ $c = 400 ] && echo 1 || echo 0)
head -c 5000 /dev/urandom > $ROOT/rand.etb; ENVPIN_BACKUP_PASSPHRASE=$PASS cli B $B_TOK restore $ROOT/rand.etb --yes 2>$ROOT/e; ok "random file -> cli error 'not an ep backup'" $(has "not an ep backup" "$(cat $ROOT/e)" && echo 1 || echo 0) "$(cat $ROOT/e)"
: > $ROOT/empty.etb; ENVPIN_BACKUP_PASSPHRASE=$PASS cli B $B_TOK restore $ROOT/empty.etb --yes 2>$ROOT/e; rc=$?; ok "empty file -> error" $([ $rc != 0 ] && echo 1 || echo 0) "$(cat $ROOT/e)"
c=$(code B $B_TOK POST /api/v1/restore --data-binary @$F); ok "no passphrase header -> 400 ($c)" $([ $c = 400 ] && echo 1 || echo 0)
ok "state unchanged after failures" $([ "$(state)" = "$S0" ] && echo 1 || echo 0)
# n answer
echo n | ENVPIN_BACKUP_PASSPHRASE=$PASS cli B $B_TOK restore $F 2>$ROOT/e; rc=$?; ok "restore answer n -> rc!=0 and unchanged" $([ $rc != 0 ] && [ "$(state)" = "$S0" ] && has "nothing was changed" "$(cat $ROOT/e)" && echo 1 || echo 0) "$(cat $ROOT/e)"

# ---- cli as non-admin / narrowed on restore (B has no alice yet: use narrow token of B)
BNARROW=$(api B $B_TOK POST /api/v1/tokens '{"workspaces":["default"],"label":"bnarrow"}' | jget "d['token']")
ENVPIN_BACKUP_PASSPHRASE=$PASS cli B $BNARROW restore $F --yes >/dev/null 2>$ROOT/e; rc=$?
ok "cli restore with narrowed token -> friendly admin error, unchanged" $([ $rc != 0 ] && has "administrator" "$(cat $ROOT/e)" && [ "$(state)" = "$S0" ] && echo 1 || echo 0) "$(cat $ROOT/e)"

# ---- real restore on B
echo y | ENVPIN_BACKUP_PASSPHRASE=$PASS cli B $B_TOK restore $F >$ROOT/o 2>$ROOT/e; rc=$?
ok "restore y -> rc 0" $([ $rc = 0 ] && echo 1 || echo 0) "$(cat $ROOT/e)"
ok "restore output has no passphrase" $(! grep -qF -- "$PASS" $ROOT/o $ROOT/e && echo 1 || echo 0)
echo "restore stdout: $(cat $ROOT/o)"
ok "B old admin token invalid after restore" $([ "$(code B $B_TOK GET /api/v1/ping)" = 401 ] && echo 1 || echo 0)
ok "A admin token valid on B" $([ "$(code B $A_TOK GET /api/v1/ping)" = 200 ] && echo 1 || echo 0)
ok "B old web session dead" $([ "$(sess)" = 401 ] && echo 1 || echo 0)
g() { api B $A_TOK GET "$1"; }
ok "B SEC_PLAIN" $([ "$(g /api/v1/workspaces/default/items/SEC_PLAIN | jget "d['value']")" = zzLinuxSecret111 ] && echo 1 || echo 0)
ok "B SEC_PLAIN description" $([ "$(g /api/v1/workspaces/default/items/SEC_PLAIN | jget "d['description']")" = descQAMARK ] && echo 1 || echo 0)
HV=$(g /api/v1/workspaces/default/items/SEC_HOSTILE | python3 -c "import json,sys;sys.stdout.write(json.load(sys.stdin)['value'])")
ok "B hostile value byte-identical" $([ "$HV" = "$HOSTILE" ] && echo 1 || echo 0)
NV=$(g /api/v1/workspaces/default/items/MY_NOTE | python3 -c "import json,sys;d=json.load(sys.stdin);sys.stdout.write(d['type']+'|'+d['value'])")
ok "B note body+type" $([ "$NV" = "note|"$'# LNOTEBODY\nline2 $x' ] && echo 1 || echo 0) "$NV"
ok "B history 3 versions" $([ "$(g /api/v1/workspaces/default/items/HIST/versions | jget "len(d['versions'])")" = 3 ] && echo 1 || echo 0)
ok "B proj item" $([ "$(g /api/v1/workspaces/proj/items/PROJ_S | jget "d['value']")" = projLinux222 ] && echo 1 || echo 0)
ok "B alice token works, reads proj" $([ "$(api B $ALICE GET /api/v1/workspaces/proj/items/PROJ_S | jget "d['value']")" = projLinux222 ] && echo 1 || echo 0)
ok "B alice denied default" $(case "$(code B $ALICE GET /api/v1/workspaces/default/items/SEC_PLAIN)" in 403|404) true;; *) false;; esac && echo 1 || echo 0)
ok "B run-only token cannot read value" $([ "$(code B $RUN GET /api/v1/workspaces/default/items/SEC_PLAIN)" = 403 ] && echo 1 || echo 0)
ok "B read-only token cannot write" $([ "$(code B $RO PUT /api/v1/workspaces/proj/items/X -H 'Content-Type: application/json' -d '{"value":"x"}')" = 403 ] && echo 1 || echo 0)
ok "B bob & onlyB gone" $([ "$(api B $A_TOK GET /api/v1/users | jget "','.join(sorted(u['name'] for u in d['users']))")" = admin,alice ] && echo 1 || echo 0)
ok "B alice web login with password" $([ "$(curl -s -o /dev/null -w '%{http_code}' -X POST -H 'Content-Type: application/json' -d '{"username":"alice","password":"AlicePassw0rd-QA!"}' $B_URL/api/v1/auth/login)" = 200 ] && echo 1 || echo 0)
AU=$(api B $A_TOK GET '/api/v1/audit?limit=500')
ok "B audit has restore event" $(has '"action":"restore","result":"ok"' "$AU" && echo 1 || echo 0)
for n in "$PASS" zzLinuxSecret111 LNOTEBODY wrongwrongwrong abcdefgh1234; do ok "B audit no '$n'" $(has "$n" "$AU" && echo 0 || echo 1); done
for d in A B; do for n in "$PASS" zzLinuxSecret111 LNOTEBODY wrongwrongwrong abcdefgh1234 projLinux222; do
  if grep -aqF -- "$n" $ROOT/$d/server.out $ROOT/$d/server.err; then ok "server $d log no '$n'" 0; else ok "server $d log no '$n'" 1; fi; done; done
if grep -arqF -e zzLinuxSecret111 -e LNOTEBODY -e projLinux222 $ROOT/B/data --exclude=admin-token.txt; then ok "B data dir no clear text" 0; else ok "B data dir no clear text" 1; fi
# permissions of B's data after restore
echo "B data perms: $(stat -c '%a %n' $ROOT/B/data $ROOT/B/data/* | tr '\n' ' ')"

# ---- argv: run a restore in background w/ slow stdin and inspect /proc cmdline
( sleep 3; echo y ) | ENVPIN_BACKUP_PASSPHRASE=$PASS cli B $A_TOK restore $F >/dev/null 2>&1 &
RP=$!
sleep 1; leak=0; for p in /proc/[0-9]*; do tr '\0' ' ' < $p/cmdline 2>/dev/null | grep -qF -- "$PASS" && leak=1; done
ok "passphrase not in any process argv" $([ $leak = 0 ] && echo 1 || echo 0); wait $RP

# ---- passphrase via a pty (real prompts: twice for backup; hidden)
if command -v python3 >/dev/null; then
python3 - "$E" "$ROOT" "$A_URL" "$A_TOK" <<'PY'
import pty, os, sys, time, select, re
exe, root, url, tok = sys.argv[1:5]
env = dict(os.environ, HOME=root+'/A/home', ENVPIN_CONFIG=root+'/A/server.yaml', ENVPIN_CLIENT_CONFIG=root+'/A/client.yaml', ENVPIN_SERVER=url, ENVPIN_TOKEN=tok)
env.pop('ENVPIN_BACKUP_PASSPHRASE', None)
def run(args, answers):
    pid, fd = pty.fork()
    if pid == 0:
        os.execve(exe, [exe]+args, env)
    out = b''; i = 0; t0 = time.time()
    while time.time()-t0 < 60:
        r,_,_ = select.select([fd],[],[],0.5)
        if r:
            try: d = os.read(fd, 4096)
            except OSError: break
            if not d: break
            out += d
            if i < len(answers) and re.search(rb'(:|\]:?)\s*$', out.split(b'\n')[-1]) :
                os.write(fd, answers[i].encode()+b'\r'); i += 1
        else:
            try:
                p, st = os.waitpid(pid, os.WNOHANG)
                if p: return os.WEXITSTATUS(st), out.decode(errors='replace')
            except ChildProcessError: break
    try:
        p, st = os.waitpid(pid, 0); return os.WEXITSTATUS(st), out.decode(errors='replace')
    except Exception: return -1, out.decode(errors='replace')
f = root+'/pty1.etb'
rc, out = run(['backup','-o',f], ['pty-passphrase-1','pty-passphrase-1'])
print('PTY backup rc=%d file=%s echoed=%s' % (rc, os.path.exists(f), 'pty-passphrase-1' in out)); print(out.strip().replace('\r',''))
f = root+'/pty2.etb'
rc, out = run(['backup','-o',f], ['pty-passphrase-1','different-pass-2'])
print('PTY mismatch rc=%d file_exists=%s' % (rc, os.path.exists(f))); print(out.strip().replace('\r',''))
rc, out = run(['restore',root+'/pty1.etb'], ['pty-passphrase-1','n'])
print('PTY restore n rc=%d' % rc); print(out.strip().replace('\r',''))
PY
fi

# ---- cross-OS: restore a Windows-made backup onto Linux B, and leave a Linux backup for Windows
if [ -n "$WIN" ] && [ -f "$WIN/win.etb" ]; then
  WT=$(cat $WIN/win.token)
  ENVPIN_BACKUP_PASSPHRASE=cross-os-passphrase cli B $A_TOK restore "$WIN/win.etb" --yes >$ROOT/o 2>$ROOT/e; rc=$?
  ok "Windows-made backup restores on Linux server" $([ $rc = 0 ] && echo 1 || echo 0) "$(cat $ROOT/e)"
  V=$(api B $WT GET /api/v1/workspaces/default/items/WIN_SECRET | python3 -c "import json,sys;sys.stdout.write(json.load(sys.stdin)['value'])")
  ok "WIN_SECRET value on Linux" $([ "$V" = 'winSecret-'$'\xc3\xbcn\xc3\xaf''-$HOME-"q"' ] && echo 1 || echo 0) "$V"
  ok "WIN_NOTE on Linux" $([ "$(api B $WT GET /api/v1/workspaces/default/items/WIN_NOTE | jget "d['type']")" = note ] && echo 1 || echo 0)
  ok "WIN_HIST 2 versions on Linux" $([ "$(api B $WT GET /api/v1/workspaces/default/items/WIN_HIST/versions | jget "len(d['versions'])")" = 2 ] && echo 1 || echo 0)
  cp $F $WIN/linux.etb; echo "$A_TOK" > $WIN/linux.token
  # keep A running? no: Windows side restores file only
fi
echo "FAILS: $fails"
