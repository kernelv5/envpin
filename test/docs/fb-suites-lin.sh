#!/usr/bin/env bash
# fb: Part F WSL suite. usage: bash fb-suites-lin.sh <outfile>
OUT=$1
cd "$(dirname "$0")/../.." || exit 9
export GOCACHE=/tmp/gocache GOPATH=/tmp/gopath GOFLAGS=-buildvcs=false
go test -race -count=1 ./internal/cli/ ./test/docs/... > "$OUT" 2>&1; echo "rc=$?" >> "$OUT"
