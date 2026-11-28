# T25 (lead): web UI suites against a fresh build and a fresh server. pwsh 7. Own PIDs only, random port.
param([string]$Repo = (Resolve-Path "$PSScriptRoot\..\..").Path)
$ErrorActionPreference = 'Continue'
$env:Path = [Environment]::GetEnvironmentVariable('Path','Machine') + ';' + [Environment]::GetEnvironmentVariable('Path','User')
$root = Join-Path $env:TEMP ("t25-web-" + [guid]::NewGuid().ToString('N').Substring(0,8))
New-Item -ItemType Directory -Force $root, "$root\home", "$root\shots" | Out-Null
$bin = "$root\envpin-t25web.exe"
Push-Location $Repo
$srv = $null
try {
  go build -o $bin ./cmd/ep; "build exit $LASTEXITCODE"
  "== node unit tests"; node --test web/static/js/test/*.test.mjs 2>&1 | Select-String '(tests|pass|fail) \d+' | ForEach-Object Line
  $l = [Net.Sockets.TcpListener]::new([Net.IPAddress]::Loopback, 0); $l.Start(); $port = $l.LocalEndpoint.Port; $l.Stop()
  $saved = @{ APPDATA = $env:APPDATA; USERPROFILE = $env:USERPROFILE; HOME = $env:HOME; LOCALAPPDATA = $env:LOCALAPPDATA }
  $env:APPDATA = "$root\home"; $env:USERPROFILE = "$root\home"; $env:HOME = "$root\home"; $env:LOCALAPPDATA = "$root\home"
  $srv = Start-Process -FilePath $bin -ArgumentList @('server','--port',"$port",'--data-dir',"$root\data",'--key-file',"$root\master.key",'--config',"$root\s.yaml") -PassThru -NoNewWindow -RedirectStandardOutput "$root\out.log" -RedirectStandardError "$root\err.log"
  foreach ($k in $saved.Keys) { Set-Item "Env:$k" $saved[$k] }
  for ($i = 0; $i -lt 100; $i++) { try { if ((Invoke-WebRequest "http://127.0.0.1:$port/api/v1/health" -TimeoutSec 2).StatusCode -eq 200) { break } } catch { }; Start-Sleep -Milliseconds 100 }
  $cred = Get-Content "$root\data\admin-token.txt" -Raw
  $tok = if ($cred -match 'epk_[A-Za-z0-9_-]{43}') { $Matches[0] }
  $pw = if ($cred -match '(?m)^web_password=(.*)$') { $Matches[1].Trim() }
  "server on $port, token found: $([bool]$tok), password found: $([bool]$pw)"
  "== e2e.mjs"; $env:BASE = "http://127.0.0.1:$port"; $env:ADMIN_PW = $pw; $env:ADMIN_TOKEN = $tok; $env:SHOTS = "$root\shots"
  node test/web/e2e.mjs 2>&1 | Select-String '^\s*FAIL|passed|failed' | ForEach-Object { $_.Line.Substring(0, [Math]::Min(230, $_.Line.Length)) }; "e2e exit $LASTEXITCODE"
  Remove-Item Env:BASE, Env:ADMIN_PW, Env:ADMIN_TOKEN
  Stop-Process -Id $srv.Id -Force -ErrorAction SilentlyContinue; $srv = $null
  $env:BIN = $bin; $env:SHOTS = "$root\shots\t18"
  "== e2e-t18.mjs"; node test/web/e2e-t18.mjs 2>&1 | Select-Object -Last 4; "e2e-t18 exit $LASTEXITCODE"
  "== qa/qa18.mjs"; node test/web/qa/qa18.mjs 2>&1 | Select-Object -Last 4; "qa18 exit $LASTEXITCODE"
}
finally {
  if ($srv) { Stop-Process -Id $srv.Id -Force -ErrorAction SilentlyContinue }
  Pop-Location
  Start-Sleep -Milliseconds 500
  if ($root -like '*\t25-web-*') { Remove-Item -LiteralPath $root -Recurse -Force -ErrorAction SilentlyContinue }
}
