param([string]$Root)
# Newcomer window 2: follow README Quick start literally (Windows). Feeds token on stdin for `ep login`.
. "$PSScriptRoot\setup-env.ps1" -Root $Root
$env:Path = "$Root\bin;" + $env:Path
$sw = [Diagnostics.Stopwatch]::StartNew()
function T($s) { Write-Host "`n>>> [$([int]$sw.Elapsed.TotalSeconds)s] $s" -ForegroundColor Cyan }
T 'ep configure --yes'; ep configure --yes; "rc=$LASTEXITCODE"
$tok = ((Get-Content "$Root\AppData\Roaming\envpin\data\admin-token.txt" | ? { $_ -like 'admin_token=*' }) -replace '^admin_token=','')
T 'ep login (token on stdin)'; $tok | ep login; "rc=$LASTEXITCODE"
T 'ep ping'; ep ping; "rc=$LASTEXITCODE"
T 'shell hook'; Invoke-Expression (& ep shell init powershell | Out-String); "rc=$LASTEXITCODE"
T 'secrets set'; ep secrets set DB_PASSWORD s3cr3t-value --tag backend; "rc=$LASTEXITCODE"
T 'load'; ep load --tag backend; "rc=$LASTEXITCODE"
"DB_PASSWORD in env: [$env:DB_PASSWORD]"
T 'unload'; ep unload; "rc=$LASTEXITCODE"
"DB_PASSWORD after unload: [$env:DB_PASSWORD]"
