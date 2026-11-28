param([string]$Deps = "$env:TEMP\qa8deps")
# QA T08 round 2 runner: fresh build (unique binary in temp), fresh empty data dir, random port, isolated HOME/APPDATA.
# Runs qa_t08_r2_conformance.cjs against the real server, scans server output for test secrets, stops ONLY its own PID,
# removes its temp dir.   powershell -File test\openapi\run_qa_t08_r2.ps1 [-Deps <dir containing node_modules with ajv ajv-formats yaml>]
$ErrorActionPreference = 'Continue'
$repo = (Resolve-Path "$PSScriptRoot\..\..").Path; Set-Location $repo
$env:Path = [Environment]::GetEnvironmentVariable("Path","Machine") + ";" + [Environment]::GetEnvironmentVariable("Path","User")
$Root = Join-Path $env:TEMP ("qa-t08-r2-" + [guid]::NewGuid().ToString('N').Substring(0,8))
New-Item -ItemType Directory -Force $Root, "$Root\home", "$Root\data", "$Root\appdata" | Out-Null
$l = [Net.Sockets.TcpListener]::new([Net.IPAddress]::Loopback, 0); $l.Start(); $port = $l.LocalEndpoint.Port; $l.Stop()
$exe = "$Root\envpin-qa08r2-$([guid]::NewGuid().ToString('N').Substring(0,6)).exe"
go build -o $exe ./cmd/ep; if ($LASTEXITCODE) { "BUILD FAILED"; exit 1 }
$env:HOME = "$Root\home"; $env:USERPROFILE = "$Root\home"; $env:APPDATA = "$Root\appdata"; $env:LOCALAPPDATA = "$Root\appdata"
$env:ENVPIN_CONFIG = "$Root\server.yaml"; $env:ENVPIN_CLIENT_CONFIG = "$Root\client.yaml"
$p = Start-Process -FilePath $exe -ArgumentList "server","--port","$port","--data-dir","$Root\data" -RedirectStandardOutput "$Root\srv.out" -RedirectStandardError "$Root\srv.err" -PassThru -WindowStyle Hidden
"server pid $($p.Id) port $port"
$code = 1
try {
  for ($i=0; $i -lt 30; $i++) { try { if ((Invoke-RestMethod "http://127.0.0.1:$port/api/v1/health" -TimeoutSec 2).status -eq 'ok') { break } } catch {}; Start-Sleep 1 }
  $kv = @{}; Get-Content "$Root\data\admin-token.txt" | ForEach-Object { if ($_ -match '^(\w+)=(.*)$') { $kv[$Matches[1]] = $Matches[2] } }
  $env:NODE_PATH = "$Deps\node_modules"; $env:QA_OUT = $Root
  node "$PSScriptRoot\qa_t08_r2_conformance.cjs" --base "http://127.0.0.1:$port" --admin $kv['admin_token'] --webpw $kv['web_password'] --repo $repo 2>&1 | ForEach-Object { "$_" }
  $code = $LASTEXITCODE
  Copy-Item "$Root\qa_t08_r2_unobserved.txt" "$env:TEMP\qa_t08_r2_unobserved.txt" -ErrorAction SilentlyContinue
  "--- server output scan"
  $log = (Get-Content "$Root\srv.out","$Root\srv.err" -Raw -ErrorAction SilentlyContinue) -join "`n"
  foreach ($m in @('v3-secret-value','v2-secret','Alice-Pass-r2-1','Bob-Pass-r2-1','Backup-Pass-r2','DB_HOST=db2')) { if ($log -match [regex]::Escape($m)) { "LEAK in server output: $m" } else { "ok   server output free of $m" } }
} finally {
  Stop-Process -Id $p.Id -Force -ErrorAction SilentlyContinue
  Start-Sleep 1
  Remove-Item -Recurse -Force $Root -ErrorAction SilentlyContinue
}
exit $code
