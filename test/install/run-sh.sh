#!/bin/bash
# QA harness for scripts/install.sh (T21). Run inside WSL/Linux:
#   bash test/install/run-sh.sh [shell-under-test, default sh]
# Expects /tmp/qa21/rel (mkrelease.py output) and /tmp/qa21/bin; serves it itself.
SH=${1:-sh}
REL=${QA_REL:-/tmp/qa21/rel}
PORT=${QA_PORT:-18991}
HERE=$(cd "$(dirname "$0")" && pwd)
BASE=http://127.0.0.1:$PORT/download
W=$(mktemp -d /tmp/qa21-run.XXXXXX)
cp "$HERE/../../scripts/install.sh" "$REL/install.sh"
python3 "$HERE/server.py" "$REL" "$PORT" 2> "$W/server.log" &
SRV=$!
trap 'kill $SRV 2>/dev/null; rm -rf "$W"' EXIT
sleep 1
pass=0; fail=0
ok()  { pass=$((pass+1)); echo "ok   - $1"; }
bad() { fail=$((fail+1)); echo "FAIL - $1  ${2:-}"; }
n=0
# run VERSION  -> sets RC, OUT, D (case dir), INST, TMPD
run() {
  n=$((n+1)); D=$W/c$n; INST=$D/inst/bin; TMPD=$D/tmp; mkdir -p "$TMPD" "$D/home"
  OUT=$(cd "$D" && curl -fsSL "http://127.0.0.1:$PORT/install.sh" | env HOME="$D/home" TMPDIR="$TMPD" ENVPIN_DOWNLOAD_BASE="$BASE" ENVPIN_INSTALL_DIR="$INST" "${EXTRA[@]}" $SH 2>&1)
  RC=$?
}
EXTRA=()
expect_fail() { # name version pattern
  EXTRA=(ENVPIN_VERSION="$2"); run
  [ $RC -ne 0 ] && ok "$1: non-zero exit ($RC)" || bad "$1: exit was 0" "$OUT"
  [ ! -e "$INST/ep" ] && [ ! -e "$INST/envpin.tmp" ] && ok "$1: nothing installed" || bad "$1: binary installed!" "$(ls -la $INST)"
  [ -z "$(ls -A "$TMPD")" ] && ok "$1: temp dir cleaned" || bad "$1: temp leftovers" "$(ls -A $TMPD)"
  echo "$OUT" | grep -Eiq "$3" && ok "$1: clear error ($3)" || bad "$1: message did not match $3" "$OUT"
  echo "      msg: $(echo "$OUT" | tail -n1 | cut -c1-200)"
}
expect_ok() { # name version
  EXTRA=(ENVPIN_VERSION="$2" "${@:3}"); run
  [ $RC -eq 0 ] && ok "$1: exit 0" || bad "$1: exit $RC" "$OUT"
  [ -x "$INST/ep" ] && ok "$1: binary installed+executable" || bad "$1: no binary"
  [ -z "$(ls -A "$TMPD")" ] && ok "$1: temp dir cleaned" || bad "$1: temp leftovers" "$(ls -A $TMPD)"
}

echo "== one-liner, good release ($SH)"
expect_ok "good 1.0.0" 1.0.0
"$INST/ep" --help >/dev/null 2>&1 && ok "installed ep --help runs" || bad "installed ep --help failed"
cmp -s "$INST/ep" /tmp/qa21/bin/linux_amd64/ep && ok "installed binary identical to release binary" || bad "binary differs"
[ "$(stat -c %a "$INST/ep")" = 755 ] && ok "mode 755" || bad "mode $(stat -c %a "$INST/ep")"
echo "$OUT" | grep -q "not on your PATH" && ok "PATH warning shown" || bad "no PATH warning"
expect_ok "v-prefixed version" v1.0.0
expect_ok "prerelease tag" 1.0.14-rc.1
expect_ok "uppercase digest + *name" 1.0.12
expect_ok "near-miss names in checksums" 1.0.13
EXTRA=(); run   # latest via env API? default API is GitHub -> use override
EXTRA=(ENVPIN_API_URL="http://127.0.0.1:$PORT/api/latest.json"); run
[ $RC -eq 0 ] && [ -x "$INST/ep" ] && echo "$OUT" | grep -q "v1.0.0 installed" && ok "latest via API override" || bad "latest" "$OUT"

echo "== tampering"
expect_fail "modified archive" 1.0.1 "SHA-256 mismatch"
expect_fail "modified checksums file" 1.0.2 "mismatch"
expect_fail "checksum line missing" 1.0.3 "no checksum"
expect_fail "checksums 404" 1.0.4 "download failed"
expect_fail "archive 404" 1.0.5 "download failed"
expect_fail "wrong version" 7.7.7 "download failed"
expect_fail "HTML instead of archive (orig checksum)" 1.0.6 "mismatch"
expect_fail "HTML w/ matching checksum" 1.0.7 "extract"
expect_fail "truncated file (orig checksum)" 1.0.8 "mismatch"
expect_fail "truncated file (matching checksum)" 1.0.9 "extract"
expect_fail "mid-transfer cut connection" 1.0.15 "download failed"
expect_fail "archive without binary" 1.0.11 "does not contain"
expect_fail "invalid version string" '1.0;touch /tmp/qa21-pwn' "invalid version"
expect_fail "invalid version (path)" '../../x' "invalid version"
[ ! -e /tmp/qa21-pwn ] && ok "no command injection via version" || bad "injection!"

echo "== evil paths in archive (valid checksum)"
rm -f /tmp/evil-abs "$W/evil-traversal"
expect_fail "evil-path archive" 1.0.10 "extract"
ls "$W" | grep -q evil-traversal && bad "../evil escaped into $W" || ok "no ../evil written outside extract dir"
[ -e /tmp/evil-abs ] && bad "absolute path member written to /tmp/evil-abs" || ok "absolute member not written"
find "$D" -name 'evil*' | grep -q . && bad "evil files leaked into case dir: $(find $D -name 'evil*')" || ok "no evil files in install dir"
echo "      output: $(echo "$OUT" | head -c 400 | tr '\n' '|')"

echo "== platform detection (fake uname)"
FK=$W/fakebin; mkdir -p "$FK"
cat > "$FK/uname" <<'EOF'
#!/bin/sh
case "$1" in -s) echo "$FAKE_S";; -m) echo "$FAKE_M";; *) echo "$FAKE_S";; esac
EOF
chmod +x "$FK/uname"
plat() { # name S M expected-archive-suffix|FAIL
  : > "$W/server.log"
  EXTRA=(PATH="$FK:$PATH" FAKE_S="$2" FAKE_M="$3" ENVPIN_VERSION=1.0.0); run
  if [ "$4" = FAIL ]; then
    [ $RC -ne 0 ] && [ ! -e "$INST/ep" ] && ok "$1: rejected" || bad "$1: not rejected rc=$RC"
    echo "      msg: $(echo "$OUT" | tail -n1)"
  else
    [ $RC -eq 0 ] && grep -q "envpin_1.0.0_$4.tar.gz" "$W/server.log" && ok "$1 -> $4" || bad "$1: expected $4" "$OUT / $(grep tar.gz $W/server.log)"
  fi
}
plat "Linux x86_64" Linux x86_64 linux_amd64
plat "Linux amd64" Linux amd64 linux_amd64
plat "Linux aarch64" Linux aarch64 linux_arm64
plat "Linux arm64" Linux arm64 linux_arm64
plat "Darwin x86_64" Darwin x86_64 darwin_amd64
plat "Darwin arm64" Darwin arm64 darwin_arm64
plat "Linux armv7l" Linux armv7l FAIL
plat "Linux armv6l" Linux armv6l FAIL
plat "Linux i686" Linux i686 FAIL
plat "Linux riscv64" Linux riscv64 FAIL
plat "FreeBSD amd64" FreeBSD amd64 FAIL
plat "MINGW64" MINGW64_NT-10.0 x86_64 FAIL
plat "Linux empty arch" Linux "" FAIL

echo "== tool availability"
T=$W/tools; mkdir -p "$T"
for c in sh awk sed tar head tr mktemp cp chmod mv rm mkdir cat uname sha256sum shasum wget curl bash dash zsh gzip env dirname python3 date cut grep stat find ls cmp; do p=$(command -v $c) && ln -sf "$p" "$T/$c"; done
rm -f "$T/curl"
EXTRA=(PATH="$T" ENVPIN_VERSION=1.0.0); run
[ $RC -eq 0 ] && [ -x "$INST/ep" ] && ok "wget fallback works" || bad "wget fallback" "$OUT"
rm -f "$T/wget"
EXTRA=(PATH="$T" ENVPIN_VERSION=1.0.0); run
[ $RC -ne 0 ] && echo "$OUT" | grep -q "curl or wget" && ok "no curl/wget: clear error" || bad "no curl/wget" "$OUT"
ln -sf "$(command -v curl)" "$T/curl"; rm -f "$T/sha256sum"
EXTRA=(PATH="$T" ENVPIN_VERSION=1.0.0); run   # shasum fallback
[ $RC -eq 0 ] && ok "shasum fallback works" || bad "shasum fallback" "$OUT"
rm -f "$T/shasum"
EXTRA=(PATH="$T" ENVPIN_VERSION=1.0.0); run
[ $RC -ne 0 ] && [ ! -e "$INST/ep" ] && echo "$OUT" | grep -q "sha256sum or shasum" && ok "no hash tool: refuses (never unverified)" || bad "no hash tool" "$OUT"
rm -f "$T/tar"
EXTRA=(PATH="$T" ENVPIN_VERSION=1.0.0); run
[ $RC -ne 0 ] && echo "$OUT" | grep -q "tar" && ok "no tar: clear error" || bad "no tar" "$OUT"

echo "== install dir cases"
# spaces
n=$((n+1)); D=$W/c$n; mkdir -p "$D/tmp" "$D/home"
out=$(curl -fsSL http://127.0.0.1:$PORT/install.sh | env HOME="$D/home" TMPDIR="$D/tmp" ENVPIN_DOWNLOAD_BASE="$BASE" ENVPIN_VERSION=1.0.0 ENVPIN_INSTALL_DIR="$D/my dir/b'in" $SH 2>&1); rc=$?
[ $rc -eq 0 ] && [ -x "$D/my dir/b'in/ep" ] && ok "install dir with space and quote" || bad "space dir" "$out"
# default dir ($HOME/.local/bin)
n=$((n+1)); D=$W/c$n; mkdir -p "$D/tmp" "$D/home"
out=$(curl -fsSL http://127.0.0.1:$PORT/install.sh | env HOME="$D/home" TMPDIR="$D/tmp" ENVPIN_DOWNLOAD_BASE="$BASE" ENVPIN_VERSION=1.0.0 $SH 2>&1); rc=$?
[ $rc -eq 0 ] && [ -x "$D/home/.local/bin/ep" ] && ok "default dir is \$HOME/.local/bin" || bad "default dir" "$out"
# on-PATH => no warning
out=$(curl -fsSL http://127.0.0.1:$PORT/install.sh | env PATH="$D/home/.local/bin:$PATH" HOME="$D/home" TMPDIR="$D/tmp" ENVPIN_DOWNLOAD_BASE="$BASE" ENVPIN_VERSION=1.0.0 $SH 2>&1)
echo "$out" | grep -q "not on your PATH" && bad "warned although on PATH" || ok "no PATH warning when dir on PATH"
# upgrade over running binary
( "$D/home/.local/bin/ep" server --help >/dev/null 2>&1; true )
# unwritable dir
n=$((n+1)); D=$W/c$n; mkdir -p "$D/tmp" "$D/home" "$D/ro"; chmod 555 "$D/ro"
if [ "$(id -u)" != 0 ]; then
  out=$(curl -fsSL http://127.0.0.1:$PORT/install.sh | env HOME="$D/home" TMPDIR="$D/tmp" ENVPIN_DOWNLOAD_BASE="$BASE" ENVPIN_VERSION=1.0.0 ENVPIN_INSTALL_DIR="$D/ro/sub" $SH 2>&1); rc=$?
  [ $rc -ne 0 ] && echo "$out" | grep -q "could not create install directory" && ok "unwritable dir: clear error (no sudo)" || bad "unwritable" "$out"
  [ -z "$(ls -A "$D/tmp")" ] && ok "unwritable: temp cleaned" || bad "unwritable: temp leftovers"
  chmod 755 "$D/ro"
fi
# existing file at install dir path
n=$((n+1)); D=$W/c$n; mkdir -p "$D/tmp" "$D/home"; echo x > "$D/file"
out=$(curl -fsSL http://127.0.0.1:$PORT/install.sh | env HOME="$D/home" TMPDIR="$D/tmp" ENVPIN_DOWNLOAD_BASE="$BASE" ENVPIN_VERSION=1.0.0 ENVPIN_INSTALL_DIR="$D/file" $SH 2>&1); rc=$?
[ $rc -ne 0 ] && ok "install dir is a file: fails ($(echo "$out" | tail -n1))" || bad "dir-is-file accepted"
# reinstall keeps working; old file replaced; failed reinstall keeps old binary
n=$((n+1)); D=$W/c$n; mkdir -p "$D/tmp" "$D/home" "$D/b"; echo OLD > "$D/b/ep"; chmod 755 "$D/b/ep"
out=$(curl -fsSL http://127.0.0.1:$PORT/install.sh | env HOME="$D/home" TMPDIR="$D/tmp" ENVPIN_DOWNLOAD_BASE="$BASE" ENVPIN_VERSION=1.0.1 ENVPIN_INSTALL_DIR="$D/b" $SH 2>&1); rc=$?
[ $rc -ne 0 ] && [ "$(cat "$D/b/ep")" = OLD ] && ok "failed upgrade leaves old binary intact" || bad "failed upgrade damaged existing binary"
# signal handling: SIGTERM during download of slow server -> temp cleaned
echo "== misc"
n=$((n+1)); D=$W/c$n; mkdir -p "$D/tmp" "$D/home"
( curl -fsSL http://127.0.0.1:$PORT/install.sh | env HOME="$D/home" TMPDIR="$D/tmp" ENVPIN_DOWNLOAD_BASE="http://10.255.255.1:81" ENVPIN_VERSION=1.0.0 ENVPIN_INSTALL_DIR="$D/b" $SH >"$D/out" 2>&1 ) &
BP=$!; sleep 3; pkill -TERM -f "envpin-install" 2>/dev/null; pkill -TERM -P $BP 2>/dev/null; pkill -TERM curl 2>/dev/null; sleep 2; kill $BP 2>/dev/null
[ -z "$(ls -A "$D/tmp")" ] && ok "temp dir cleaned after interrupt" || bad "temp leftovers after TERM" "$(ls -A $D/tmp)"
pkill -f 10.255.255.1 2>/dev/null
# temp permissions
grep -n 'mktemp' "$HERE/../../scripts/install.sh" | head -3

echo; echo "$pass passed, $fail failed"
[ $fail -eq 0 ]
