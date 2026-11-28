#!/usr/bin/env bash
export GOCACHE=/tmp/gocache GOPATH=/tmp/gopath GOFLAGS=-buildvcs=false
cd /path/to/envpin || exit 1
go build -o /tmp/fc-envpin ./cmd/ep && echo BUILD_OK && go vet ./... 2>&1 | tail -3; echo "vet done"
