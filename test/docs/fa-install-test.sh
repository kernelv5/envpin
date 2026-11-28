#!/usr/bin/env bash
export GOCACHE=/tmp/gocache GOPATH=/tmp/gopath GOFLAGS=-buildvcs=false
cd /path/to/envpin || exit 1
sh scripts/test-install.sh 2>&1 | tail -25
