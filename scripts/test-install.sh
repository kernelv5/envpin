#!/bin/sh
# End-to-end tests for scripts/install.sh against a fake local release.
#
# It builds envpin for every release target, packs the archives with the real
# release names, writes the checksums file, serves everything over HTTP on
# 127.0.0.1 and runs install.sh into temp directories. Nothing touches the real
# ~/.local/bin or PATH.
#
# Needs: go, tar, sha256sum (or shasum), python3, curl, sh; shellcheck is optional.
# Usage: sh scripts/test-install.sh
set -eu

HERE=$(cd "$(dirname "$0")" && pwd)
REPO_ROOT=$(cd "$HERE/.." && pwd)
INSTALL="$HERE/install.sh"
VERSION=9.9.9-test
TAG=v$VERSION
PORT=${ENVPIN_TEST_PORT:-18777}
BASE=http://127.0.0.1:$PORT/download
API=http://127.0.0.1:$PORT/api/latest.json

WORK=$(mktemp -d "${TMPDIR:-/tmp}/envpin-test.XXXXXX")
SERVER_PID=""
cleanup() {
  if [ -n "$SERVER_PID" ]; then kill "$SERVER_PID" 2>/dev/null || true; fi
  rm -rf "$WORK"
}
trap cleanup EXIT
trap 'exit 1' HUP INT TERM

REL="$WORK/www/download/$TAG"
STAGE="$WORK/stage"
SHIM="$WORK/shim"
mkdir -p "$REL" "$STAGE" "$SHIM"

# ---------------------------------------------------------------- build release
echo "Building fake release $TAG..."
TARGETS="linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64"
ARCHIVES=""
for target in $TARGETS; do
  os=${target%/*}
  arch=${target#*/}
  ext=""
  if [ "$os" = windows ]; then ext=.exe; fi
  dir="$STAGE/$os-$arch"
  mkdir -p "$dir"
  (cd "$REPO_ROOT" && CGO_ENABLED=0 GOOS=$os GOARCH=$arch GOFLAGS=-buildvcs=false \
    go build -trimpath -ldflags "-s -w" -o "$dir/ep$ext" ./cmd/ep)
  printf 'test license (fake release)\n' > "$dir/LICENSE"
  printf '# envpin fake release\n' > "$dir/README.md"
  if [ "$os" = windows ]; then
    name="envpin_${VERSION}_windows_${arch}.zip"
    (cd "$dir" && python3 -m zipfile -c "$REL/$name" ep.exe LICENSE README.md)
  else
    name="envpin_${VERSION}_${os}_${arch}.tar.gz"
    tar -czf "$REL/$name" -C "$dir" ep LICENSE README.md
  fi
  ARCHIVES="$ARCHIVES $name"
done

CHECKSUMS=envpin_${VERSION}_checksums.txt
(cd "$REL" && for a in $ARCHIVES; do sha256sum "$a"; done > "$CHECKSUMS")
cp "$REL/$CHECKSUMS" "$WORK/checksums.orig"
cp "$REL/envpin_${VERSION}_linux_amd64.tar.gz" "$WORK/linux_amd64.orig"

# ---------------------------------------------------------------- shims
# uname shim: FAKE_UNAME_S / FAKE_UNAME_M override the host values.
cat > "$SHIM/uname" <<'EOF'
#!/bin/sh
case "$1" in
  -s) printf '%s\n' "${FAKE_UNAME_S:-$(/usr/bin/uname -s)}" ;;
  -m) printf '%s\n' "${FAKE_UNAME_M:-$(/usr/bin/uname -m)}" ;;
  *) /usr/bin/uname "$@" ;;
esac
EOF
chmod 755 "$SHIM/uname"

# Fake "latest release" API document, served by the test server. write_latest TAG
# rewrites it; an empty TAG gives a document without a usable tag_name.
mkdir -p "$WORK/www/api"
write_latest() {
  printf '{\n  "url": "http://127.0.0.1/x",\n  "tag_name": "%s",\n  "name": "fake"\n}\n' "$1" > "$WORK/www/api/latest.json"
}
write_latest "$TAG"

# cosign shim (used only by the cosign tests): records its arguments in
# $FAKE_COSIGN_LOG; FAKE_COSIGN_FAIL=1 makes it fail.
mkdir -p "$WORK/shim-cosign"
cat > "$WORK/shim-cosign/cosign" <<'EOF'
#!/bin/sh
printf '%s\n' "$*" >> "${FAKE_COSIGN_LOG:-/dev/null}"
[ "${FAKE_COSIGN_FAIL:-0}" = 1 ] && exit 1
exit 0
EOF
chmod 755 "$WORK/shim-cosign/cosign"

# ---------------------------------------------------------------- server
python3 -m http.server "$PORT" --bind 127.0.0.1 --directory "$WORK/www" > "$WORK/http.log" 2>&1 &
SERVER_PID=$!
i=0
until curl -fsS -o /dev/null "http://127.0.0.1:$PORT/download/$TAG/$CHECKSUMS" 2>/dev/null; do
  i=$((i + 1))
  if [ "$i" -gt 30 ]; then
    echo "test server did not start; see $WORK/http.log" >&2
    exit 1
  fi
  sleep 1
done

# ---------------------------------------------------------------- helpers
PASS=0
FAIL=0

ok() {
  PASS=$((PASS + 1))
  echo "ok   - $1"
}

bad() {
  FAIL=$((FAIL + 1))
  echo "FAIL - $1"
  if [ -n "${2:-}" ]; then printf '%s\n' "$2" | sed 's/^/       /'; fi
}

# expect_ok NAME CMD...: the command must succeed.
expect_ok() {
  name=$1
  shift
  if out=$("$@" 2>&1); then ok "$name"; else bad "$name" "$out"; fi
}

# expect_fail NAME PATTERN CMD...: the command must fail and its output must match PATTERN.
expect_fail() {
  name=$1
  pattern=$2
  shift 2
  if out=$("$@" 2>&1); then
    bad "$name (expected failure)" "$out"
  elif printf '%s\n' "$out" | grep -q -- "$pattern"; then
    ok "$name"
  else
    bad "$name (wrong message, wanted: $pattern)" "$out"
  fi
}

# run_install INSTALL_DIR [VAR=value...]: run install.sh with the shims on PATH.
run_install() {
  dir=$1
  shift
  env PATH="$SHIM:$PATH" ENVPIN_DOWNLOAD_BASE="$BASE" ENVPIN_API_URL="$API" ENVPIN_INSTALL_DIR="$dir" ENVPIN_NO_SERVER_RESTART=1 "$@" sh "$INSTALL"
}

# restore_release: put the untouched release files back in place.
restore_release() {
  cp "$WORK/checksums.orig" "$REL/$CHECKSUMS"
  cp "$WORK/linux_amd64.orig" "$REL/envpin_${VERSION}_linux_amd64.tar.gz"
}

# same_binary FILE STAGE_BINARY: FILE must be byte-identical to the built binary.
same_binary() {
  cmp -s "$1" "$2"
}

# ---------------------------------------------------------------- tests
echo "Running tests..."

# 1. Static checks.
expect_ok "sh -n install.sh" sh -n "$INSTALL"
if command -v bash >/dev/null 2>&1; then
  expect_ok "bash -n install.sh" bash -n "$INSTALL"
fi
if command -v shellcheck >/dev/null 2>&1; then
  expect_ok "shellcheck install.sh" shellcheck -x "$INSTALL"
else
  echo "skip - shellcheck not installed"
fi

# 2. Linux amd64, explicit version, the installed binary runs.
D1="$WORK/t-linux-amd64/bin"
expect_ok "linux/amd64 install with ENVPIN_VERSION" \
  run_install "$D1" ENVPIN_VERSION="$TAG" FAKE_UNAME_S=Linux FAKE_UNAME_M=x86_64
if [ -x "$D1/ep" ] && same_binary "$D1/ep" "$STAGE/linux-amd64/ep"; then
  ok "linux/amd64 binary is the release binary, mode 755"
else
  bad "linux/amd64 binary is the release binary, mode 755"
fi
if [ ! -e "$D1/envpin.tmp" ]; then ok "no envpin.tmp left behind"; else bad "no envpin.tmp left behind"; fi
expect_ok "installed envpin runs" "$D1/ep" --help

# 3. Version without the v prefix, and PATH warning.
D2="$WORK/t-novprefix/bin"
if out=$(run_install "$D2" ENVPIN_VERSION="$VERSION" FAKE_UNAME_S=Linux FAKE_UNAME_M=x86_64 2>&1); then
  ok "ENVPIN_VERSION without v prefix"
else
  bad "ENVPIN_VERSION without v prefix" "$out"
fi
if printf '%s\n' "$out" | grep -q "is not on your PATH"; then
  ok "warns when the install dir is not on PATH"
else
  bad "warns when the install dir is not on PATH" "$out"
fi

# 4. Architecture and OS mapping.
D3="$WORK/t-darwin-arm64/bin"
expect_ok "darwin/arm64 install" \
  run_install "$D3" ENVPIN_VERSION="$TAG" FAKE_UNAME_S=Darwin FAKE_UNAME_M=arm64
if same_binary "$D3/ep" "$STAGE/darwin-arm64/ep"; then
  ok "darwin/arm64 picked the darwin_arm64 archive"
else
  bad "darwin/arm64 picked the darwin_arm64 archive"
fi

D4="$WORK/t-linux-arm64/bin"
expect_ok "linux aarch64 install" \
  run_install "$D4" ENVPIN_VERSION="$TAG" FAKE_UNAME_S=Linux FAKE_UNAME_M=aarch64
if same_binary "$D4/ep" "$STAGE/linux-arm64/ep"; then
  ok "aarch64 maps to the arm64 archive"
else
  bad "aarch64 maps to the arm64 archive"
fi

D5="$WORK/t-darwin-amd64/bin"
expect_ok "darwin x86_64 install" \
  run_install "$D5" ENVPIN_VERSION="$TAG" FAKE_UNAME_S=Darwin FAKE_UNAME_M=x86_64
if same_binary "$D5/ep" "$STAGE/darwin-amd64/ep"; then
  ok "darwin x86_64 picked the darwin_amd64 archive"
else
  bad "darwin x86_64 picked the darwin_amd64 archive"
fi

expect_fail "unsupported arch fails loudly" "unsupported architecture" \
  run_install "$WORK/t-arch/bin" ENVPIN_VERSION="$TAG" FAKE_UNAME_S=Linux FAKE_UNAME_M=i686
expect_fail "unsupported OS fails loudly" "unsupported operating system" \
  run_install "$WORK/t-os/bin" ENVPIN_VERSION="$TAG" FAKE_UNAME_S=FreeBSD FAKE_UNAME_M=x86_64

# 5. Latest version lookup through the API (curl shim).
D6="$WORK/t-latest/bin"
write_latest "$TAG"
if out=$(run_install "$D6" FAKE_UNAME_S=Linux FAKE_UNAME_M=x86_64 2>&1); then
  ok "latest release from the API (tag_name parsed)"
else
  bad "latest release from the API (tag_name parsed)" "$out"
fi
if [ -x "$D6/ep" ] && printf '%s\n' "$out" | grep -q "envpin $TAG installed"; then
  ok "latest install produced a binary for $TAG"
else
  bad "latest install produced a binary for $TAG" "$out"
fi

write_latest ""
expect_fail "API without tag_name fails loudly" "could not read tag_name" \
  run_install "$WORK/t-notag/bin" FAKE_UNAME_S=Linux FAKE_UNAME_M=x86_64
write_latest "$TAG"

expect_fail "unknown version fails (404)" "download failed" \
  run_install "$WORK/t-404/bin" ENVPIN_VERSION=9.9.0-none FAKE_UNAME_S=Linux FAKE_UNAME_M=x86_64

expect_fail "bad version string rejected" "invalid version" \
  run_install "$WORK/t-badver/bin" ENVPIN_VERSION='../x' FAKE_UNAME_S=Linux FAKE_UNAME_M=x86_64

# 6. Checksum enforcement.
# 6a. Corrupted archive: one appended byte, checksums unchanged.
printf 'X' >> "$REL/envpin_${VERSION}_linux_amd64.tar.gz"
expect_fail "corrupted archive fails the SHA-256 check" "SHA-256 mismatch" \
  run_install "$WORK/t-corrupt/bin" ENVPIN_VERSION="$TAG" FAKE_UNAME_S=Linux FAKE_UNAME_M=x86_64
if [ ! -e "$WORK/t-corrupt/bin/ep" ]; then
  ok "corrupted archive: nothing installed"
else
  bad "corrupted archive: nothing installed"
fi
restore_release

# 6b. Checksums file without an entry for the archive.
grep -v 'linux_amd64' "$WORK/checksums.orig" > "$REL/$CHECKSUMS"
expect_fail "missing checksum entry fails" "no checksum for" \
  run_install "$WORK/t-nocheck/bin" ENVPIN_VERSION="$TAG" FAKE_UNAME_S=Linux FAKE_UNAME_M=x86_64
if [ ! -e "$WORK/t-nocheck/bin/ep" ]; then
  ok "missing checksum: nothing installed"
else
  bad "missing checksum: nothing installed"
fi
restore_release

# 6c. Malformed checksum line.
sed 's/^[0-9a-f]\{64\}/zzz/' "$WORK/checksums.orig" > "$REL/$CHECKSUMS"
expect_fail "malformed checksum fails" "malformed checksum" \
  run_install "$WORK/t-malformed/bin" ENVPIN_VERSION="$TAG" FAKE_UNAME_S=Linux FAKE_UNAME_M=x86_64
restore_release

# 7. cosign (optional). The cosign shim lives in its own directory, so it is only
# on PATH for these tests. Note: if a real cosign is installed on this machine, the
# tests above would call it too; the tests assume it is absent.
COSIGN_LOG="$WORK/cosign.log"
COSIGN_SHIM="$WORK/shim-cosign"
: > "$COSIGN_LOG"
D7="$WORK/t-cosign-ok/bin"
# The .sig and .pem are placeholders; the shim accepts them.
printf 'sig' > "$REL/$CHECKSUMS.sig"
printf 'pem' > "$REL/$CHECKSUMS.pem"
cosign_run() {
  env PATH="$SHIM:$COSIGN_SHIM:$PATH" ENVPIN_DOWNLOAD_BASE="$BASE" ENVPIN_INSTALL_DIR="$1" ENVPIN_NO_SERVER_RESTART=1 \
    ENVPIN_VERSION="$TAG" FAKE_UNAME_S=Linux FAKE_UNAME_M=x86_64 FAKE_COSIGN_LOG="$COSIGN_LOG" \
    FAKE_COSIGN_FAIL="${2:-0}" sh "$INSTALL"
}
expect_ok "cosign present and passing: install succeeds" cosign_run "$D7"
if grep -q 'verify-blob' "$COSIGN_LOG" && grep -q 'certificate-identity-regexp ^https://github.com/kernelv5/envpin/' "$COSIGN_LOG"; then
  ok "cosign called with verify-blob and the repo identity regexp"
else
  bad "cosign called with verify-blob and the repo identity regexp" "$(cat "$COSIGN_LOG")"
fi

expect_fail "cosign failing: nothing installed" "cosign signature check failed" \
  cosign_run "$WORK/t-cosign-bad/bin" 1
if [ ! -e "$WORK/t-cosign-bad/bin/ep" ]; then
  ok "cosign failure: nothing installed"
else
  bad "cosign failure: nothing installed"
fi
rm -f "$REL/$CHECKSUMS.sig" "$REL/$CHECKSUMS.pem"

# 8. Existing install is replaced cleanly.
printf 'old' > "$D1/ep"
expect_ok "reinstall replaces an existing binary" \
  run_install "$D1" ENVPIN_VERSION="$TAG" FAKE_UNAME_S=Linux FAKE_UNAME_M=x86_64
if same_binary "$D1/ep" "$STAGE/linux-amd64/ep"; then
  ok "reinstall: binary is the release binary"
else
  bad "reinstall: binary is the release binary"
fi

echo
echo "$PASS passed, $FAIL failed"
[ "$FAIL" -eq 0 ]
