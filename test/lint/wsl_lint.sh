#!/bin/bash
export GOCACHE=/tmp/gocache GOPATH=/tmp/gopath GOFLAGS=-buildvcs=false PATH=/tmp/gopath/bin:$PATH
cd /path/to/envpin
golangci-lint run ./... 2>&1 | tail -8; echo "exit=${PIPESTATUS[0]}"
