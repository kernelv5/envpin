param([string]$Root = "$env:TEMP\qa-t08-r1b")
# QA T08 round 1b: builds one uniquely named binary, starts two servers (MCP on, MCP off) on random ports with
# isolated HOME/APPDATA/config, runs qa_t08_r1b.cjs against each, stops ONLY the PIDs it started, removes $Root.
$ErrorActionPreference = 'Continue'
$repo = (Resolve-Path "$PSScriptRoot\..\..").Path; Set-Location $repo
$env:Path = [Environment]::GetEnvironmentVariable("Path","Machine") + ";" + [Environment]::GetEnvironmentVariable("Path","User")
if (Test-Path $Root) { Remove-Item -Recurse -Force $Root }
New-Item -ItemType Directory -Force $Root | Out-Null
$exe = "$Root\envpin-qa08r1b-$([guid]::NewGuid().ToString('N').Substring(0,6)).exe"
go build -o $exe ./cmd/ep; if ($LASTEXITCODE) { "BUILD FAILED"; exit 1 }
$rc = 0
foreach ($mode in @('on','off')) {
  $d = "$Root\$mode"; New-Item -ItemType Directory -Force $d, "$d\home", "$d\data", "$d\appdata" | Out-Null
  $l = [Net.Sockets.TcpListener]::new([Net.IPAddress]::Loopback, 0); $l.Start(); $port = $l.LocalEndpoint.Port; $l.Stop()
  $env:HOME = "$d\home"; $env:USERPROFILE = "$d\home"; $env:APPDATA = "$d\appdata"; $env:LOCALAPPDATA = "$d\appdata"
  $env:ENVPIN_CONFIG = "$d\server.yaml"; $env:ENVPIN_CLIENT_CONFIG = "$d\client.yaml"
  $env:ENVPIN_MCP_ENABLED = $(if ($mode -eq 'on') { 'true' } else { 'false' })
  $p = Start-Process -FilePath $exe -ArgumentList "server","--port","$port","--data-dir","$d\data" -RedirectStandardOutput "$d\srv.out" -RedirectStandardError "$d\srv.err" -PassThru -WindowStyle Hidden
  "=== MCP $mode : pid $($p.Id) port $port"
  try {
    for ($i=0; $i -lt 30; $i++) { try { if ((Invoke-RestMethod "http://127.0.0.1:$port/api/v1/health" -TimeoutSec 2).status -eq 'ok') { break } } catch {}; Start-Sleep 1 }
    $kv = @{}; Get-Content "$d\data\admin-token.txt" | ForEach-Object { if ($_ -match '^(\w+)=(.*)$') { $kv[$Matches[1]] = $Matches[2] } }
    $a = @("$PSScriptRoot\qa_t08_r1b.cjs","--base","http://127.0.0.1:$port","--admin",$kv['admin_token'])
    if ($mode -eq 'off') { $a += "--mcpoff" }
    node @a 2>&1 | ForEach-Object { "$_" }
    if ($LASTEXITCODE) { $rc = 1 }
    $log = (Get-Content "$d\srv.out","$d\srv.err" -Raw -ErrorAction SilentlyContinue) -join "`n"
    foreach ($m in @('QA-MCP-VALUE-1')) { if ($log -match [regex]::Escape($m)) { "LEAK in server log: $m" } else { "ok   server log free of $m" } }
  } finally { Stop-Process -Id $p.Id -Force -ErrorAction SilentlyContinue }
}
Remove-Item Env:ENVPIN_MCP_ENABLED -ErrorAction SilentlyContinue
exit $rc
