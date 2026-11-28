#!/usr/bin/env bash
# T24 QA final-A: build linux binary to /tmp/fa-envpin (fresh file)
set -u
export GOCACHE=/tmp/gocache GOPATH=/tmp/gopath GOFLAGS=-buildvcs=false
cd /path/to/envpin || exit 1
go build -o /tmp/fa-envpin ./cmd/ep && echo BUILD_OK && /tmp/fa-envpin --version 2>&1 | head -2
go vet ./... 2>&1 | tail -3; echo "vet rc=$?"
