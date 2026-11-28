#!/bin/bash
export GOCACHE=/tmp/gocache GOPATH=/tmp/gopath GOFLAGS=-buildvcs=false PATH=/tmp/gopath/bin:$PATH
cd /path/to/envpin
go test -race -count=1 ./... > /tmp/qa26-wsl-test.out 2>&1
echo "exit=$?"
grep -v "^ok\|no test files" /tmp/qa26-wsl-test.out | head -40
echo "ok packages: $(grep -c '^ok' /tmp/qa26-wsl-test.out)  FAIL lines: $(grep -c '^FAIL\|^--- FAIL' /tmp/qa26-wsl-test.out)"
