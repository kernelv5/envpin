# Runs the real-shell hook tests on this Windows machine:
#   Windows PowerShell 5.1 and pwsh 7 (go test on Windows) + bash and zsh (WSL Ubuntu, Linux build).
# Usage: pwsh test\shell\run.ps1   (or powershell -File test\shell\run.ps1)
$ErrorActionPreference = 'Stop'
$env:Path = [System.Environment]::GetEnvironmentVariable("Path","Machine") + ";" + [System.Environment]::GetEnvironmentVariable("Path","User")
$root = Resolve-Path (Join-Path $PSScriptRoot '..\..')
Set-Location $root
$fail = 0
go vet ./test/shell/... ./internal/cli/...; if ($LASTEXITCODE) { $fail = 1 }
go test -count=1 ./internal/cli/ ./test/shell/ -v 2>&1 | Select-String -Pattern '^(---|\s+---|ok|FAIL|PASS|\s+shell_test.go:\d+: SKIP)' ; if ($LASTEXITCODE) { $fail = 1 }
$wslPath = '/mnt/' + $root.Path.Substring(0,1).ToLower() + ($root.Path.Substring(2) -replace '\\','/')
wsl -d Ubuntu -- bash -lc "cd '$wslPath' && export GOCACHE=/tmp/gocache GOPATH=/tmp/gopath GOFLAGS=-buildvcs=false && go test -race -count=1 ./internal/cli/ ./test/shell/ -v 2>&1 | grep -E '^(---|\s+---|ok|FAIL|PASS|\s+shell_test.go:[0-9]+: SKIP)'; exit `${PIPESTATUS[0]}"
if ($LASTEXITCODE) { $fail = 1 }
exit $fail
