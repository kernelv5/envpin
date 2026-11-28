# fb: Part F Windows suites. usage: powershell -File fb-suites-win.ps1 <outfile>
param([string]$Out)
$env:Path = [Environment]::GetEnvironmentVariable('Path','Machine') + ';' + [Environment]::GetEnvironmentVariable('Path','User')
Set-Location (Join-Path $PSScriptRoot '..\..')
$ErrorActionPreference = 'Continue'
& { 'go build ./...'; go build ./... 2>&1; "rc=$LASTEXITCODE"
    'go vet ./...'; go vet ./... 2>&1; "rc=$LASTEXITCODE"
    'go test -count=1 ./...'; go test -count=1 ./... 2>&1; "rc=$LASTEXITCODE" } *> $Out
