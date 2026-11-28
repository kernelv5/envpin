param([string]$Root = 'C:\path\to\envpin')
$env:Path = [Environment]::GetEnvironmentVariable('Path','Machine') + ';' + [Environment]::GetEnvironmentVariable('Path','User')
Set-Location $Root
go test -count=1 -v -run 'T26QA' ./internal/crypto ./internal/store ./internal/api 2>&1 | Select-String -NotMatch '^=== RUN' | Select-Object -Last 40
