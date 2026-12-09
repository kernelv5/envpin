#!/bin/bash
# QA extras for install.sh: cosign handling, interrupt cleanup, redirect/https policy.
REL=${QA_REL:-/tmp/qa21/rel}; PORT=${QA_PORT:-18992}; HERE=$(cd "$(dirname "$0")" && pwd)
W=$(mktemp -d /tmp/qa21-x.XXXXXX)
python3 "$HERE/server.py" "$REL" "$PORT" 2> "$W/server.log" & SRV=$!
trap 'kill $SRV 2>/dev/null; rm -rf "$W"' EXIT; sleep 1
pass=0; fail=0
ok(){ pass=$((pass+1)); echo "ok   - $1"; }; bad(){ fail=$((fail+1)); echo "FAIL - $1 ${2:-}"; }
BASE=http://127.0.0.1:$PORT/download
mkdir -p "$W/cs" "$W/t" "$W/h"
# fake cosign: logs args, exit code from file
cat > "$W/cs/cosign" <<'EOF'
#!/bin/sh
echo "$@" >> "$COSIGN_LOG"
echo "Flag --certificate has been deprecated, please use --bundle" >&2
[ "${COSIGN_RC:-0}" = 0 ] && echo "Verified OK" >&2 || echo "Error: none of the expected identities matched" >&2
exit ${COSIGN_RC:-0}
EOF
chmod +x "$W/cs/cosign"
inst() { curl -fsSL http://127.0.0.1:$PORT/install.sh | env HOME="$W/h" TMPDIR="$W/t" ENVPIN_DOWNLOAD_BASE="$BASE" ENVPIN_INSTALL_DIR="$W/i" PATH="$W/cs:$PATH" COSIGN_LOG="$W/cosign.log" "$@" sh 2>&1; }
# .sig/.pem do not exist in my release -> cosign present => download of .sig 404 => fail closed
rm -rf "$W/i"; out=$(inst ENVPIN_VERSION=1.0.0); rc=$?
[ $rc -ne 0 ] && [ ! -e "$W/i/ep" ] && ok "cosign on PATH but .sig missing: fails closed ($(echo "$out"|tail -n1))" || bad "cosign+missing sig installed?" "$out"
for v in 1.0.0; do touch "$REL/download/v$v/envpin_${v}_checksums.txt.sig" "$REL/download/v$v/envpin_${v}_checksums.txt.pem"; done
rm -rf "$W/i"; : > "$W/cosign.log"; out=$(inst ENVPIN_VERSION=1.0.0 COSIGN_RC=0); rc=$?
[ $rc -eq 0 ] && [ -x "$W/i/ep" ] && ok "cosign ok => install" || bad "cosign ok" "$out"
case "$out" in *deprecated*|*"Verified OK"*) bad "cosign noise shown on success" "$out" ;; *"Signature OK (cosign)."*) ok "cosign success: one clean line, no cosign noise" ;; *) bad "no Signature OK line" "$out" ;; esac
cat "$W/cosign.log"
grep -q -- "--certificate-oidc-issuer https://token.actions.githubusercontent.com" "$W/cosign.log" && grep -q -- "--certificate-identity-regexp" "$W/cosign.log" && ok "cosign pins issuer + identity regexp" || bad "cosign args"
rm -rf "$W/i"; out=$(inst ENVPIN_VERSION=1.0.0 COSIGN_RC=1); rc=$?
[ $rc -ne 0 ] && [ ! -e "$W/i/ep" ] && ok "cosign fails => nothing installed" || bad "cosign fail installed" "$out"
case "$out" in *"none of the expected identities"*) ok "cosign failure: its own error is shown" ;; *) bad "cosign error hidden on failure" "$out" ;; esac
# cosign OK but archive tampered => still SHA fail
for v in 1.0.1; do touch "$REL/download/v$v/envpin_${v}_checksums.txt.sig" "$REL/download/v$v/envpin_${v}_checksums.txt.pem"; done
rm -rf "$W/i"; out=$(inst ENVPIN_VERSION=1.0.1 COSIGN_RC=0); rc=$?
[ $rc -ne 0 ] && [ ! -e "$W/i/ep" ] && ok "cosign ok + tampered archive still rejected" || bad "cosign ok bypassed sha" "$out"
rm -f "$REL"/download/v1.0.*/*.sig "$REL"/download/v1.0.*/*.pem

# interrupt: slow server for archive
cat > "$W/slow.py" <<'EOF'
import http.server, time, sys
class H(http.server.BaseHTTPRequestHandler):
    def do_GET(self):
        self.send_response(200); self.send_header("Content-Length","1000000"); self.end_headers()
        self.wfile.write(b"x"*1000); self.wfile.flush(); time.sleep(30)
    def log_message(self,*a): pass
http.server.ThreadingHTTPServer(("127.0.0.1", int(sys.argv[1])), H).serve_forever()
EOF
python3 "$W/slow.py" 18993 & SLOW=$!; sleep 1
rm -rf "$W/t"; mkdir "$W/t"
cp "$HERE/../../scripts/install.sh" "$W/install.sh"
env HOME="$W/h" TMPDIR="$W/t" ENVPIN_DOWNLOAD_BASE=http://127.0.0.1:18993 ENVPIN_VERSION=1.0.0 ENVPIN_INSTALL_DIR="$W/i2" sh "$W/install.sh" >"$W/int.out" 2>&1 & IP=$!
sleep 2
[ -n "$(ls -A "$W/t")" ] && echo "      (temp dir present while running: $(ls $W/t))"
kill -INT $IP; wait $IP 2>/dev/null; rc=$?
sleep 1
[ -z "$(ls -A "$W/t")" ] && ok "SIGINT during download: temp dir cleaned (rc=$rc)" || bad "SIGINT leftovers" "$(ls -A $W/t)"
pgrep -f "127.0.0.1:18993" | grep -q . && echo "      (note: child curl still alive after SIGINT)"
env HOME="$W/h" TMPDIR="$W/t" ENVPIN_DOWNLOAD_BASE=http://127.0.0.1:18993 ENVPIN_VERSION=1.0.0 ENVPIN_INSTALL_DIR="$W/i2" sh "$W/install.sh" >"$W/int.out" 2>&1 & IP=$!
sleep 2; kill -TERM $IP; wait $IP 2>/dev/null; sleep 1
[ -z "$(ls -A "$W/t")" ] && ok "SIGTERM during download: temp dir cleaned" || bad "SIGTERM leftovers"
kill $SLOW 2>/dev/null
# temp dir private
cat > "$W/cs/cosign" <<'EOF'
#!/bin/sh
for a in "$@"; do last=$a; done; stat -c '%a' "$(dirname "$last")" > "$COSIGN_LOG"; exit 0
EOF
touch "$REL/download/v1.0.0/envpin_1.0.0_checksums.txt.sig" "$REL/download/v1.0.0/envpin_1.0.0_checksums.txt.pem"
inst ENVPIN_VERSION=1.0.0 >/dev/null; m=$(cat "$W/cosign.log"); [ "$m" = 700 ] && ok "temp dir mode 700" || bad "temp dir mode $m"
rm -f "$REL"/download/v1.0.0/*.sig "$REL"/download/v1.0.0/*.pem
# explicit TLS: default URLs are https
grep -n 'http://' "$HERE/../../scripts/install.sh" | grep -v '^.*#' ; echo "(above: any non-comment http:// literal in install.sh)"
grep -nE 'eval|sudo|sh -c|\| *sh|bash -c' "$HERE/../../scripts/install.sh" | grep -v '^[0-9]*:#' 
echo "$pass passed, $fail failed"
