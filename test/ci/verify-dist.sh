#!/bin/sh
# QA helper (T20): verify a GoReleaser dist directory against the release contract in
# docs/architecture.md ("Release artifacts").
#   test/ci/verify-dist.sh DIST VERSION [signed]
# VERSION has no leading "v". With "signed", also expects the .sig/.pem files and, when
# FAKECOSIGN_LOG is set (see fake-cosign.sh), that the checksums file on disk is
# byte-identical to what was handed to cosign (otherwise the signature would not verify).
set -eu
dist=${1:?dist dir}; ver=${2:?version}; signed=${3:-}
fail=0
bad() { echo "FAIL: $*"; fail=1; }
ok() { echo "ok:   $*"; }
cd "$dist"
sums="envpin_${ver}_checksums.txt"
[ -f "$sums" ] || { echo "FAIL: $sums missing"; exit 1; }
n=0
for t in linux_amd64 linux_arm64 darwin_amd64 darwin_arm64; do
  f="envpin_${ver}_${t}.tar.gz"
  [ -f "$f" ] && n=$((n+1)) || { bad "$f missing"; continue; }
  list=$(tar tzf "$f" | sort | tr '\n' ' ')
  [ "$list" = "LICENSE README.md envpin " ] && ok "$f contents" || bad "$f contents: $list"
done
f="envpin_${ver}_windows_amd64.zip"
if [ -f "$f" ]; then
  n=$((n+1))
  list=$(python3 -c "import sys,zipfile;print(' '.join(sorted(zipfile.ZipFile(sys.argv[1]).namelist())))" "$f")
  [ "$list" = "LICENSE README.md ep.exe" ] && ok "$f contents" || bad "$f contents: $list"
else bad "$f missing"; fi
[ "$n" -eq 5 ] && ok "5 archives" || bad "expected 5 archives, found $n"
extra=$(printf '%s\n' *.tar.gz *.zip | grep -v -E "^envpin_${ver}_(linux|darwin)_(amd64|arm64)\.tar\.gz$|^envpin_${ver}_windows_amd64\.zip$" || true)
[ -z "$extra" ] && ok "no unexpected archives" || bad "unexpected archives: $extra"
sha256sum -c "$sums" >/dev/null 2>&1 && ok "sha256sum -c" || bad "sha256sum -c failed"
lines=$(wc -l < "$sums")
[ "$lines" -eq 5 ] && ok "checksums lists exactly 5 files" || { bad "checksums file lists $lines entries (expected 5 archives only):"; sed 's/^[0-9a-f]*  /      /' "$sums"; }
if [ "$signed" = signed ]; then
  [ -f "$sums.sig" ] && [ -f "$sums.pem" ] && ok ".sig and .pem present" || bad ".sig/.pem missing"
  if [ -n "${FAKECOSIGN_LOG:-}" ]; then
    a=$(cat "$FAKECOSIGN_LOG"); b=$(sha256sum "$sums" | awk '{print $1}')
    [ "$a" = "$b" ] && ok "checksums file unchanged after signing" || bad "checksums file changed after it was signed (signed $a, on disk $b): signature will not verify"
  fi
fi
exit $fail
