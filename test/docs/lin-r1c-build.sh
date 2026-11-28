#!/usr/bin/env bash
# T24 QA 1c: the build-from-source command cited in the pre-release notes (go build ./cmd/ep) on Linux; output redirected to a temp file so the repo root stays untouched.
set -u
export GOCACHE=/tmp/gocache GOPATH=/tmp/gopath GOFLAGS=-buildvcs=false
cd /path/to/envpin || exit 1
go version
go build -o /tmp/t24c-native-envpin ./cmd/ep && echo "go build ./cmd/ep: OK"
/tmp/t24c-native-envpin --help | head -3
rm -f /tmp/t24c-native-envpin
