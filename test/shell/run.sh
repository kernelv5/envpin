#!/usr/bin/env bash
# Runs the real-shell hook tests on Linux/macOS: bash, zsh (and pwsh if installed).
# Set SHELLTEST_DEBUG=1 to print every generated script and its raw output.
set -eu
cd "$(dirname "$0")/../.."
go vet ./test/shell/... ./internal/cli/...
go test -race -count=1 ./internal/cli/ ./test/shell/ -v 2>&1 | grep -E '^(---|\s+---|ok|FAIL|PASS|\s+shell_test.go:[0-9]+: SKIP)'