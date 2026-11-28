#!/usr/bin/env bash
# fb: docs/install.md "Manual install" (Linux/macOS block) run against a LOCAL fake release (file:// URLs), HOME in a temp dir.
# Real downloads are NOT RUN. usage (WSL): bash fb-lin-manual.sh <envpin-linux>
SELF=$(dirname "$(readlink -f "$0")")
. "$SELF/fb-lin-lib.sh" "$1" || exit 9; [ -n "${T:-}" ] || exit 9
export HOME="$T/home-manual"; mkdir -p "$HOME" "$T/rel" "$T/dl"
VERSION=1.0.0
mkdir -p "$T/pack"; cp "$1" "$T/pack/ep"; echo "MIT-ish" > "$T/pack/LICENSE"; echo readme > "$T/pack/README.md"
(cd "$T/pack" && tar -czf "$T/rel/envpin_${VERSION}_linux_amd64.tar.gz" ep LICENSE README.md)
(cd "$T/rel" && sha256sum envpin_${VERSION}_linux_amd64.tar.gz > envpin_${VERSION}_checksums.txt; echo "0000000000000000000000000000000000000000000000000000000000000000  envpin_${VERSION}_linux_arm64.tar.gz" >> envpin_${VERSION}_checksums.txt)
cd "$T/dl" || exit 9
echo "=== doc block 1 (BASE swapped to file:// local release)"
ARCHIVE=envpin_${VERSION}_linux_amd64.tar.gz
BASE=file://$T/rel
curl -fsSLO "$BASE/$ARCHIVE" && curl -fsSLO "$BASE/envpin_${VERSION}_checksums.txt" && echo "downloaded: $(ls | tr '\n' ' ')"
echo "=== sha256sum -c --ignore-missing"
sha256sum -c --ignore-missing envpin_${VERSION}_checksums.txt; echo "rc=$?"
echo "=== tamper: must fail"
cp "$ARCHIVE" "$ARCHIVE.bak"; printf 'x' >> "$ARCHIVE"; sha256sum -c --ignore-missing envpin_${VERSION}_checksums.txt; echo "rc=$? (expect 1)"; mv "$ARCHIVE.bak" "$ARCHIVE"
echo "=== macOS compare form"
grep "$ARCHIVE\$" envpin_${VERSION}_checksums.txt
if command -v shasum >/dev/null; then shasum -a 256 "$ARCHIVE"; else echo "(shasum not on this Linux; sha256sum equivalent:)"; sha256sum "$ARCHIVE"; fi
echo "=== unpack and install (HOME temp)"
tar -xzf "$ARCHIVE" ep
mkdir -p ~/.local/bin
install -m 0755 ep ~/.local/bin/ep
ls -l ~/.local/bin/ep | awk '{print $1}'; ~/.local/bin/ep --help | head -2
