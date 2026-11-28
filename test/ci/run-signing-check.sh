#!/bin/sh
# QA helper (T20): run goreleaser with the fake cosign in a TEMP COPY of the repo and verify dist.
# Usage (in WSL/Linux, goreleaser v2 on PATH):  sh test/ci/run-signing-check.sh
set -eu
here=$(cd "$(dirname "$0")" && pwd); repo=$(cd "$here/../.." && pwd)
tmp=$(mktemp -d); trap 'rm -rf "$tmp" "$tmp.log"' EXIT
tar cf - -C "$repo" --exclude=./dist --exclude=./.git . | tar xf - -C "$tmp"
cd "$tmp"; [ -f README.md ] || echo stub > README.md; [ -f LICENSE ] || echo stub > LICENSE
git init -q; git config core.autocrlf false; git config user.email qa@example.com; git config user.name qa; git add -A 2>/dev/null; git commit -q -m qa; git tag v9.9.9; git remote add origin https://github.com/kernelv5/envpin.git
mkdir bin; cp "$here/fake-cosign.sh" bin/cosign; chmod +x bin/cosign
export PATH="$tmp/bin:$PATH" GITHUB_TOKEN=dummy FAKECOSIGN_LOG="$tmp.sha"
goreleaser release --clean --skip=publish --release-notes=/dev/null > "$tmp.log" 2>&1 || { echo "goreleaser failed"; tail -15 "$tmp.log"; exit 1; }
sh "$here/verify-dist.sh" dist 9.9.9 signed
