## What does this change?

<!-- A short summary. Link the issue it fixes, for example: Fixes #123 -->

## Why?

<!-- The reason for the change, if it is not obvious from the summary. -->

## How was it tested?

<!-- The commands you ran, and the platforms (Linux, macOS, Windows). -->

## Checklist

- [ ] The change is small and focused. Unrelated changes are in separate pull requests.
- [ ] `go vet ./...` and `go test ./...` pass.
- [ ] `go test -race ./...` passes (Linux or macOS), when the change touches Go code.
- [ ] `make lint` reports no issues, and `gofmt -l .` lists no files.
- [ ] New or changed behaviour has tests. Bug fixes have a test that failed before the fix.
- [ ] Shell hook or install script changes: `go test ./test/shell/` or `sh scripts/test-install.sh` (or the PowerShell test) was run.
- [ ] API changes: `internal/wire`, `api/openapi.yaml` and `docs/api.md` are updated together.
- [ ] Docs: every flag and command I mention exists. Checked with `ep <command> --help`.
- [ ] `CHANGELOG.md` has an entry under `[Unreleased]`, if the change is user-visible.
- [ ] No real secrets, tokens or personal data are in the code, tests, fixtures or docs. Test values are `s3cr3t-value` and `epk_...`.
- [ ] No new dependency was added. If one was, the issue discussion approved it.
- [ ] Security-sensitive change (crypto, auth, unlock, shell quoting, redaction, run-only rules): I asked for an extra review.
