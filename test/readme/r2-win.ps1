param([Parameter(Mandatory)][string]$Root, [Parameter(Mandatory)][string]$Exe, [Parameter(Mandatory)][int]$Port)
# QA T23 round 2: follow README literally on Windows (PS 5.1 or pwsh 7). Port substituted for 7700 everywhere.
# Download stand-in: copy a self-built binary into $Root\bin. Isolated HOME/USERPROFILE/APPDATA.
$ErrorActionPreference = 'Continue'
Remove-Item $Root -Recurse -Force -ErrorAction SilentlyContinue
New-Item -ItemType Directory "$Root\bin", "$Root\AppData\Roaming", "$Root\AppData\Local", "$Root\work" -Force | Out-Null
$env:USERPROFILE = $Root; $env:HOME = $Root; $env:APPDATA = "$Root\AppData\Roaming"; $env:LOCALAPPDATA = "$Root\AppData\Local"
foreach ($v in 'ENVPIN_CONFIG','ENVPIN_CLIENT_CONFIG','ENVPIN_TOKEN','ENVPIN_WORKSPACE','ENVPIN_URL') { Remove-Item "env:$v" -ErrorAction SilentlyContinue }
$sw = [Diagnostics.Stopwatch]::StartNew()
Copy-Item $Exe "$Root\bin\ep.exe"            # stands in for the download step
$env:Path = "$Root\bin;" + $env:Path
$script:n = 0; $script:rcbad = 0
function C($label, [scriptblock]$b, $stdin = $null) {
  $script:n++
  Write-Host ">>> [$($script:n)] $label" -ForegroundColor Cyan
  if ($null -ne $stdin) { $o = $stdin | & $b 2>&1 } else { $o = & $b 2>&1 }
  $rc = $LASTEXITCODE
  $o | ForEach-Object { "$_" } | Out-Host
  Write-Host "rc=$rc"
  if ($rc -ne 0 -and $null -ne $rc) { $script:rcbad++ }
}
# --- Quick start (README), window 1: ep server (with --port) ---
$p = Start-Process "$Root\bin\ep.exe" -ArgumentList @('server','--port',"$Port") -WindowStyle Hidden -PassThru -RedirectStandardOutput "$Root\server.out" -RedirectStandardError "$Root\server.err"
"SERVER_PID=$($p.Id) port=$Port"
$ready = $false; for ($i=0; $i -lt 60; $i++) { Start-Sleep -Milliseconds 250; if ((Test-Path "$Root\server.out") -and ((Get-Content "$Root\server.out" -Raw) -match 'Admin token')) { $ready = $true; break } }
"server banner seen: $ready  (after $([int]$sw.Elapsed.TotalSeconds)s)"
"--- server stdout (token masked) ---"; Get-Content "$Root\server.out" | ForEach-Object { $_ -replace 'epk_[A-Za-z0-9_-]+','epk_<hidden>' } | Out-Host
"--- server stderr ---"; Get-Content "$Root\server.err" -ErrorAction SilentlyContinue | ForEach-Object { $_ -replace 'epk_[A-Za-z0-9_-]+','epk_<hidden>' } | Out-Host
$tf = "$env:APPDATA\envpin\data\admin-token.txt"
"admin-token.txt at README path: $(Test-Path $tf)"
Get-Content $tf | ForEach-Object { ($_ -replace '=.*','=<hidden>') } | Out-Host
$tok = ((Get-Content $tf | ? { $_ -like 'admin_token=*' }) -replace '^admin_token=','')
"banner token == file token: $((Get-Content "$Root\server.out" -Raw) -match [regex]::Escape($tok))"
C 'ep configure --yes --port N' { ep configure --yes --port $Port }
C 'ep login (token on stdin)' { $input | ep login } $tok
C 'ep ping' { ep ping }
"INSTALL->PING SECONDS (excluding download): $([math]::Round($sw.Elapsed.TotalSeconds,1))"
Invoke-Expression (& ep shell init powershell | Out-String)
"hook defined: $((Get-Command ep).CommandType)"
C 'secrets set DB_PASSWORD s3cr3t-value --tag backend' { ep secrets set DB_PASSWORD s3cr3t-value --tag backend }
C 'load --tag backend' { ep load --tag backend }
"DB_PASSWORD in shell: [$env:DB_PASSWORD]"
C 'unload (README first-load note)' { ep unload }
"DB_PASSWORD after unload: [$env:DB_PASSWORD]"
# --- Usage section, README order ---
Set-Location "$Root\work"
Set-Content package.json '{"name":"x","scripts":{"test":"node -e \"console.log(`LOG_LEVEL=`+process.env.LOG_LEVEL)\""}}'
C 'workspace new staging' { ep workspace new staging }
C 'workspace select staging' { ep workspace select staging }
C 'workspace list' { ep workspace list }
C 'secrets set API_KEY ... --expires --desc' { ep secrets set API_KEY s3cr3t-value --tag backend --tag stripe --expires 2027-01-31 --desc "Stripe live key" }
C 'secrets set LOG_LEVEL debug --plain' { ep secrets set LOG_LEVEL debug --plain --tag backend }
C 'secrets set DB_PASSWORD (staging)' { ep secrets set DB_PASSWORD s3cr3t-value --tag backend --tag postgres }
C 'secrets set API_KEY v2' { ep secrets set API_KEY s3cr3t-value-2 --tag backend --tag stripe }
C 'secrets get API_KEY' { ep secrets get API_KEY }
C 'secrets history API_KEY' { ep secrets history API_KEY }
C 'secrets rollback API_KEY --version 2' { ep secrets rollback API_KEY --version 2 }
C 'show --type secret --tag backend' { ep show --type secret --tag backend }
C 'show --search db' { ep show --search db }
C 'load --tag backend --tag postgres' { ep load --tag backend --tag postgres }
"after load: DB_PASSWORD=[$env:DB_PASSWORD] LOG_LEVEL=[$env:LOG_LEVEL]"
C 'unload' { ep unload }
"after unload: DB_PASSWORD=[$env:DB_PASSWORD] LOG_LEVEL=[$env:LOG_LEVEL]"
C 'run --tag backend -- npm test' { ep run --tag backend -- npm test }
C 'security off (answer y if asked)' { $input | ep security off } "y"
C 'security on' { ep security on }
C 'copy API_KEY (no real clipboard check)' { ep copy API_KEY }
C 'generate --length 40 --symbols' { ep generate --length 40 --symbols }
C 'generate --save DB_PASSWORD (answer y if asked)' { $input | ep generate --save DB_PASSWORD } "y"
Set-Content "$Root\ed.cmd" "@echo off`r`necho # runbook> %1"
$env:EDITOR = "$Root\ed.cmd"; $env:VISUAL = "$Root\ed.cmd"
C 'notes add "Prod runbook" --tag ops (fake editor)' { ep notes add "Prod runbook" --tag ops }
Remove-Item env:EDITOR, env:VISUAL -ErrorAction SilentlyContinue
Set-Content .env "A=1`nB=two words`n# c`nC=`"q`""
C 'import .env --tag imported' { ep import .env --tag imported }
C 'export --format env -o dev.env (answer y)' { $input | ep export --format env -o dev.env } "y"
if (Test-Path dev.env) { "dev.env lines: $((Get-Content dev.env).Count)" }
C 'user add ai-agent' { ep user add ai-agent }
C 'user grant ai-agent staging --read' { ep user grant ai-agent staging --read }
$tokOut = & ep token create --user ai-agent --workspace staging --run-only --ttl 24h --label "claude-code laptop" 2>&1 | ForEach-Object { "$_" }
"token create rc=$LASTEXITCODE"; $script:n++
$tokOut | ForEach-Object { $_ -replace 'epk_[A-Za-z0-9_-]+','epk_<hidden>' } | Out-Host
$agentTok = ([regex]::Match(($tokOut -join "`n"), 'epk_[A-Za-z0-9_-]+')).Value
C 'backup -o envpin-backup.etb (passphrase x2)' { $input | ep backup -o envpin-backup.etb } "pw-correct-horse`npw-correct-horse"
C 'restore envpin-backup.etb' { $input | ep restore envpin-backup.etb } "pw-correct-horse`ny"
# --- Use with AI agents ---
"=== AI agents: Route A (MCP) with README snippet, port substituted ==="
$h = @{ Authorization = "Bearer $agentTok"; Accept = 'application/json, text/event-stream' }
function Mcp($body, $sid) {
  $hh = $h.Clone(); if ($sid) { $hh['Mcp-Session-Id'] = $sid }
  try { $r = Invoke-WebRequest -UseBasicParsing -Method Post -Uri "http://127.0.0.1:$Port/mcp" -Headers $hh -ContentType 'application/json' -Body $body; return $r }
  catch { "MCP ERROR: $($_.Exception.Message)"; return $null }
}
$r = Mcp '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26","capabilities":{},"clientInfo":{"name":"qa","version":"1"}}}'
if ($r) { "initialize -> $($r.StatusCode): $($r.Content.Substring(0,[Math]::Min(300,$r.Content.Length)))"; $sid = $r.Headers['Mcp-Session-Id']; "session id: [$sid]" }
$null = Mcp '{"jsonrpc":"2.0","method":"notifications/initialized"}' $sid
$r = Mcp '{"jsonrpc":"2.0","id":2,"method":"tools/list"}' $sid
if ($r) { "tools/list -> $($r.StatusCode): $($r.Content.Substring(0,[Math]::Min(900,$r.Content.Length)))" }
$r = Mcp '{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"list_items","arguments":{}}}' $sid
if ($r) { $c = $r.Content; "list_items -> $($r.StatusCode): $($c.Substring(0,[Math]::Min(700,$c.Length)))"; "values leaked (s3cr3t): $($c -match 's3cr3t')" }
$r = Mcp '{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"list_items","arguments":{"workspace":"staging"}}}' $sid
if ($r) { $c = $r.Content; "list_items staging -> $($r.StatusCode): $($c.Substring(0,[Math]::Min(500,$c.Length)))" }
"=== AI agents: Route B (CLI) ==="
ep workspace select default | Out-Null
$env:ENVPIN_TOKEN = $agentTok
C 'Route B WITHOUT ENVPIN_WORKSPACE (README claims: default workspace -> workspace not found)' { ep run --tag backend -- npm test }
$env:ENVPIN_WORKSPACE = 'staging'
C 'Route B: ENVPIN_TOKEN + ENVPIN_WORKSPACE=staging; run --tag backend -- npm test' { ep run --tag backend -- npm test }
C 'agent: secrets get (run-only must not see values)' { ep secrets get DB_PASSWORD }
C 'agent: load (must be refused)' { ep load --tag backend }
Remove-Item env:ENVPIN_TOKEN, env:ENVPIN_WORKSPACE
"TOTAL numbered commands: $($script:n)  nonzero rc: $($script:rcbad)"
Stop-Process -Id $p.Id -Force -ErrorAction SilentlyContinue
"server stopped"
