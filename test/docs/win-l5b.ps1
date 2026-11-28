param([string]$Root)
$st = Get-Content "$Root\state.json" | ConvertFrom-Json
$env:USERPROFILE="$Root\home"; $env:HOME="$Root\home"; $env:APPDATA="$Root\home\AppData\Roaming"
Remove-Item Env:ENVPIN_* -ErrorAction SilentlyContinue
$env:Path = "$Root\bin;" + $env:Path
$env:ENVPIN_SERVER="http://127.0.0.1:$($st.port)"
$tok = ((Get-Content $st.tokfile | Where-Object { $_ -like 'admin_token=*' }) -replace '^admin_token=','').Trim()
$env:ENVPIN_TOKEN=$tok
"PS " + $PSVersionTable.PSVersion
ep secrets get NOPE_X 2>$null | Out-Null; "BEFORE hook, failed get: `$?=$? LASTEXITCODE=$LASTEXITCODE"
Invoke-Expression (& ep shell init powershell | Out-String)
ep secrets get NOPE_X 2>$null | Out-Null; "AFTER hook, failed secrets get: `$?=$? LASTEXITCODE=$LASTEXITCODE"
ep run -- cmd /c exit 7; "AFTER hook, run exit 7: `$?=$? LASTEXITCODE=$LASTEXITCODE"
ep security bogus 2>$null; "AFTER hook, failed security bogus: `$?=$? LASTEXITCODE=$LASTEXITCODE"
ep load --tag x --bogusflag 2>$null; "AFTER hook, failed load bogus flag: `$?=$? LASTEXITCODE=$LASTEXITCODE"
