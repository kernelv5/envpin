#!/usr/bin/env bash
export GOCACHE=/tmp/gocache GOPATH=/tmp/gopath GOFLAGS=-buildvcs=false
cd /path/to/envpin || exit 1
go test ./... 2>&1 | tail -30
