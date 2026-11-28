param([string]$Root = "$env:TEMP\qa-t08-mcp429", [int]$Port = 0, [string]$Deps = "")
# QA T08: builds a uniquely named binary, starts it with temp HOME/APPDATA/config, runs the OpenAPI
# MCP 429 check (qa_t08_mcp429.cjs)
#   powershell -File test\openapi\run_qa_t08.ps1 -Deps <dir containing node_modules with ajv, ajv-formats, yaml> [-Full401]
$ErrorActionPreference = 'Continue'
$repo = (Resolve-Path "$PSScriptRoot\..\..").Path; Set-Location $repo
$env:Path = [Environment]::GetEnvironmentVariable("Path","Machine") + ";" + [Environment]::GetEnvironmentVariable("Path","User")
if (Test-Path $Root) { Remove-Item -Recurse -Force $Root }
New-Item -ItemType Directory -Force $Root, "$Root\home", "$Root\data", "$Root\appdata" | Out-Null
if ($Port -eq 0) { $l = [Net.Sockets.TcpListener]::new([Net.IPAddress]::Loopback, 0); $l.Start(); $Port = $l.LocalEndpoint.Port; $l.Stop() }
$exe = "$Root\envpin-qa08m-$([guid]::NewGuid().ToString('N').Substring(0,6)).exe"
go build -o $exe ./cmd/ep; if ($LASTEXITCODE) { "BUILD FAILED"; exit 1 }
$env:HOME = "$Root\home"; $env:USERPROFILE = "$Root\home"; $env:APPDATA = "$Root\appdata"; $env:LOCALAPPDATA = "$Root\appdata"; $env:ENVPIN_CONFIG = "$Root\server.yaml"
$env:ENVPIN_CLIENT_CONFIG = "$Root\client.yaml"
$p = Start-Process -FilePath $exe -ArgumentList "server","--port","$Port","--data-dir","$Root\data" -RedirectStandardOutput "$Root\srv.out" -RedirectStandardError "$Root\srv.err" -PassThru -WindowStyle Hidden
"server pid $($p.Id) port $Port"
try {
  for ($i=0; $i -lt 30; $i++) { try { if ((Invoke-RestMethod "http://127.0.0.1:$Port/api/v1/health" -TimeoutSec 2).status -eq 'ok') { break } } catch {}; Start-Sleep 1 }
  $kv = @{}; Get-Content "$Root\data\admin-token.txt" | ForEach-Object { if ($_ -match '^(\w+)=(.*)$') { $kv[$Matches[1]] = $Matches[2] } }
  if ($Deps) { $env:NODE_PATH = "$Deps\node_modules" }
  $a = @("$PSScriptRoot\qa_t08_mcp429.cjs","--base","http://127.0.0.1:$Port","--admin",$kv['admin_token'],"--repo",$repo)

  node @a 2>&1 | ForEach-Object { "$_" }
  $code = $LASTEXITCODE
  "--- server log scan for secrets"
  $log = (Get-Content "$Root\srv.out","$Root\srv.err" -Raw -ErrorAction SilentlyContinue) -join "`n"
  foreach ($m in @('QA08-VALUE','QA08-PASSPHRASE','Alice-Pass-qa08')) { if ($log -match [regex]::Escape($m)) { "LEAK in server log: $m" } else { "ok   server log free of $m" } }
} finally {
  Stop-Process -Id $p.Id -Force -ErrorAction SilentlyContinue
}
exit $code
