#!/bin/sh
# QA helper (T20): stand-in for cosign v2 in a GoReleaser run. It is NOT a signer.
# It checks the sign-blob arguments GoReleaser passes, records the SHA-256 of the file
# at signing time in $FAKECOSIGN_LOG, and writes dummy .sig/.pem files.
set -eu
[ "${1:-}" = "sign-blob" ] || { echo "fake-cosign: expected sign-blob, got ${1:-}" >&2; exit 3; }
sig='' cert='' art=''
for a in "$@"; do
  case "$a" in
    --output-signature=*) sig=${a#*=} ;;
    --output-certificate=*) cert=${a#*=} ;;
    --yes) ;;
    --*) echo "fake-cosign: unexpected flag $a" >&2; exit 3 ;;
    sign-blob) ;;
    *) art=$a ;;
  esac
done
[ -n "$sig" ] && [ -n "$cert" ] && [ -f "$art" ] || { echo "fake-cosign: missing sig/cert/artifact" >&2; exit 3; }
sha256sum "$art" | awk '{print $1}' > "${FAKECOSIGN_LOG:?set FAKECOSIGN_LOG}"
printf 'sig' > "$sig"; printf 'cert' > "$cert"
