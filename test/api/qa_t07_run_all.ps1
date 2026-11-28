param([string]$Root = "$env:TEMP\qa-t07", [int]$Port = 17741)
# Full T07 live-server QA suite (run with Windows PowerShell or pwsh; needs go, pwsh 7, WSL Ubuntu with bash+zsh).
#   powershell -File test\api\qa_t07_run_all.ps1 -Root <fresh temp dir> -Port <free port>
# Builds a uniquely named binary, starts it with a temp HOME/APPDATA/config, runs scripts a..f, the shell
# round-trip, the leak scan and the offline audit scan. Prints a summary and exits 1 on any FAIL/LEAK.
$ErrorActionPreference = 'Continue'
$repo = (Resolve-Path "$PSScriptRoot\..\..").Path; Set-Location $repo
$env:Path = [Environment]::GetEnvironmentVariable("Path","Machine") + ";" + [Environment]::GetEnvironmentVariable("Path","User")
if (Test-Path $Root) { Remove-Item -Recurse -Force $Root }
New-Item -ItemType Directory -Force $Root, "$Root\home", "$Root\data", "$Root\appdata" | Out-Null
$exe = "$Root\qa07r2-$([guid]::NewGuid().ToString('N').Substring(0,8)).exe"
go build -o $exe ./cmd/ep; if ($LASTEXITCODE) { "BUILD FAILED"; exit 1 }
"built $(Split-Path $exe -Leaf)"
$env:HOME = "$Root\home"; $env:USERPROFILE = "$Root\home"; $env:APPDATA = "$Root\appdata"; $env:LOCALAPPDATA = "$Root\appdata"; $env:ENVPIN_CONFIG = "$Root\server.yaml"
$B = "http://127.0.0.1:$Port"
$script:p = $null; $script:restarts = 0
function Ensure-Server {
  $ok = $false; try { $ok = (Invoke-RestMethod "$B/api/v1/health" -TimeoutSec 2).status -eq 'ok' } catch {}
  if (-not $ok) {
    if ($script:p) { $script:restarts++; "!!! server was not answering; restart #$script:restarts" }
    $script:p = Start-Process -FilePath $exe -ArgumentList "server","--port","$Port","--data-dir","$Root\data" -RedirectStandardOutput "$Root\srv$script:restarts.out" -RedirectStandardError "$Root\srv$script:restarts.err" -PassThru -WindowStyle Hidden
    Start-Sleep 4
  }
}
Ensure-Server
$kv = @{}; Get-Content "$Root\data\admin-token.txt" | % { if ($_ -match '^(\w+)=(.*)$') { $kv[$Matches[1]] = $Matches[2] } }
$adm = $kv['admin_token']; $pw = $kv['web_password']
$all = New-Object System.Collections.Generic.List[string]
function Run($name, $a) { Ensure-Server; "=== $name"; pwsh -NoProfile -File @a 2>&1 | % { $_ -replace "`e\[[0-9;]*m","" } | % { $all.Add("[$name] $_"); $_ } | ? { $_ -notmatch '^ok ' } }
Run A @("test\api\qa_t07_a.ps1","-Base",$B,"-Admin",$adm,"-Out","$Root\state.json")
Run B @("test\api\qa_t07_b.ps1","-Base",$B,"-Admin",$adm,"-State","$Root\state.json")
Run C @("test\api\qa_t07_c.ps1","-Base",$B,"-Admin",$adm,"-State","$Root\state.json","-OutDir",$Root)
"=== SHELLS"; pwsh -NoProfile -File test\api\qa_t07_shells.ps1 -Dir $Root 2>&1 | % { $all.Add("[SHELLS] $_"); $_ }
Start-Sleep 63   # let the failed-auth window of the previous scripts expire
Run D @("test\api\qa_t07_d.ps1","-Base",$B,"-Admin",$adm,"-AdminPw",$pw)
Start-Sleep 63
Run E @("test\api\qa_t07_e.ps1","-Base",$B,"-Admin",$adm)
Start-Sleep 63
Run F @("test\api\qa_t07_f.ps1","-Base",$B,"-Admin",$adm)   # last: triggers the rate limit
Start-Sleep 2
Stop-Process -Id $script:p.Id -Force -ErrorAction SilentlyContinue; Start-Sleep 2
"=== LEAK SCAN (raw db + logs)"
$leak = pwsh -NoProfile -File test\api\qa_t07_leak.ps1 -Dir $Root -Admin $adm -WebPw $pw 2>&1 | % { $_ -replace "`e\[[0-9;]*m","" }; $leak | select -last 6
"=== AUDIT SCAN (offline, all events)"
go run ./test/api/auditdump "$Root\data" "$Root\appdata\envpin\master.key" 'postgres://u:p@h' 'k-123' 'prod-secret-value' 'secret-r2-value' 'alice-pw-123' 'alice-new-pw-456' 'epk_' $pw > "$Root\audit.txt" 2>&1
Get-Content "$Root\audit.txt" | select -last 1
$maxLine = (Get-Content "$Root\audit.txt" | % { $_.Length } | measure -Maximum).Maximum
"max audit line length: $maxLine"
$fails = @($all | ? { $_ -match '^\[\w+\] FAIL ' })
$rt = @($all | ? { $_ -match 'values round-trip' -and $_ -notmatch ': 20/20 ' })
$leaks = @($leak | ? { $_ -match '^LEAK ' })
$auditBad = (Get-Content "$Root\audit.txt" | select -last 1) -notmatch ' 0 forbidden-string hits'
"=== SUMMARY: FAIL lines=$($fails.Count) shell-roundtrip-short=$($rt.Count) leaks=$($leaks.Count) auditBad=$auditBad restarts=$script:restarts"
$fails | select -first 40
if ($fails.Count -or $rt.Count -or $leaks.Count -or $auditBad) { "RESULT: FAIL"; exit 1 } else { "RESULT: PASS"; exit 0 }
