# fb: Part B on Windows pwsh 7: docs/cli.md, README Quick start/Usage, ai-agents.md Route B, install.md (runnable parts).
# usage: pwsh -NoProfile -File fb-win-cli.ps1 -Exe <built ep.exe> -Root <fresh temp root under $env:TEMP>
# Safety: isolated HOME/USERPROFILE/APPDATA, random port, no clipboard (copy NOT RUN), no service, no download.
param([Parameter(Mandatory)][string]$Exe, [Parameter(Mandatory)][string]$Root)
$ErrorActionPreference = 'Continue'
$tmpRoot = [IO.Path]::GetFullPath($env:TEMP)
$Root = [IO.Path]::GetFullPath($Root)
if (-not $Root.StartsWith($tmpRoot + '\fb-')) { throw "Root not under TEMP\fb-*: $Root" }
Get-ChildItem Env: | Where-Object Name -like 'ENVPIN_*' | ForEach-Object { Remove-Item "Env:$($_.Name)" }
$Work = Join-Path $Root 'win-work'; $Bin = Join-Path $Root 'win-bin'
New-Item -ItemType Directory -Force $Work, $Bin | Out-Null
Copy-Item $Exe (Join-Path $Bin 'ep.exe') -Force
Set-Content (Join-Path $Bin 'npm.cmd') '@echo stub-npm %* DB_set=%DB_PASSWORD:~0,0%x' -Encoding ascii
Set-Content (Join-Path $Bin 'deploy.cmd') '@echo stub-deploy %*' -Encoding ascii
$env:PATH = "$Bin;$env:PATH"
$cmd = (Get-Command ep).Source
if (-not $cmd.StartsWith($Root)) { throw "envpin resolves outside root: $cmd" }
Set-Location $Work
if (-not ((Get-Location).Path.StartsWith($Root))) { throw 'cwd outside root' }
function Mask([string]$s) { ($s -replace 'epk_[A-Za-z0-9_-]{8,}', 'epk_<redacted>') -replace [regex]::Escape($Root), '<R>' }
function Rn([string]$label, [scriptblock]$b) {
    "`n--- [$label]"
    $o = & $b 2>&1 | Out-String
    $rc = $LASTEXITCODE
    (Mask $o).TrimEnd() -split "`n" | Select-Object -First 14 | ForEach-Object { $_.TrimEnd() }
    "[rc=$rc]"
}
function Fresh([string]$name) {
    $script:H = Join-Path $Root "home-$name"; New-Item -ItemType Directory -Force $H | Out-Null
    $env:HOME = $H; $env:USERPROFILE = $H; $env:APPDATA = Join-Path $H 'AppData'; $env:LOCALAPPDATA = Join-Path $H 'Local'
    New-Item -ItemType Directory -Force $env:APPDATA, $env:LOCALAPPDATA | Out-Null
    $script:Port = Get-Random -Minimum 20000 -Maximum 34000
    $script:Srv = Start-Process -FilePath $cmd -ArgumentList @('server', '--port', $Port) -PassThru -WindowStyle Hidden `
        -RedirectStandardOutput (Join-Path $Root "srv-$name.out") -RedirectStandardError (Join-Path $Root "srv-$name.err")
    $script:SrvPids += $Srv.Id
    $tf = Join-Path $env:APPDATA 'envpin\data\admin-token.txt'
    1..15 | ForEach-Object { if (-not (Test-Path $tf)) { Start-Sleep 1 } }
    Start-Sleep 1
    $script:Tok = ((Get-Content $tf | Where-Object { $_ -like 'admin_token=*' }) -replace '^admin_token=', '').Trim()
    ep configure --host 127.0.0.1 --port $Port --yes | Out-Null
    $env:ENVPIN_TOKEN = $Tok; ep login | Out-Null; Remove-Item Env:ENVPIN_TOKEN
    "[fresh $name : port $Port, token length $($Tok.Length), pid $($Srv.Id), data under APPDATA\envpin\data]"
}
$script:SrvPids = @()
try {
    Fresh 'a'
    '=== install.md first-run facts'
    Get-ChildItem (Join-Path $env:APPDATA 'envpin') -Recurse -File | ForEach-Object { $_.FullName.Replace($Root, '<R>') }
    Get-Content (Join-Path $env:APPDATA 'envpin\data\admin-token.txt') | ForEach-Object { Mask ($_ -replace '^(web_password)=.*', '$1=<hidden>') }
    '=== README Quick start (pwsh): hook, set, load'
    Invoke-Expression (& ep shell init powershell | Out-String)
    Rn 'ping' { ep ping }
    Rn 'status' { ep status }
    Rn 'status --json' { ep status --json }
    Rn 'show version' { ep show version }
    Rn 'set DB_PASSWORD s3cr3t-value --tag backend' { ep secrets set DB_PASSWORD s3cr3t-value --tag backend }
    Rn 'load --tag backend' { ep load --tag backend }
    "DB_PASSWORD in this shell: $($env:DB_PASSWORD)"
    Rn 'unload' { ep unload }
    "after unload DB_PASSWORD set: $([bool]$env:DB_PASSWORD)"
    '=== cli.md: connection'
    Rn 'configure (stdin: defaults + port)' { "`n$Port`n`n" | ep configure }
    Rn 'configure --host 10.0.0.5 --port 7700 --yes [SUBST host/port]' { ep configure --host 127.0.0.1 --port $Port --yes }
    Rn 'configure --host 127.0.0.1 --scheme http [AS WRITTEN]' { ep configure --host 127.0.0.1 --scheme http }
    Rn 'configure --host 127.0.0.1 --port P --scheme http [SUBST port]' { ep configure --host 127.0.0.1 --port $Port --scheme http }
    Rn 'configure --trust-fingerprint 3f1c...e9a0 [placeholder]' { ep configure --host 127.0.0.1 --port $Port --trust-fingerprint '3f1c...e9a0' }
    Rn 'login (piped token to hidden prompt)' { $Tok | ep login }
    Rn 'ENVPIN_TOKEN=epk_... ep login [PowerShell form: $env:ENVPIN_TOKEN=; docs show only the bash VAR=value form]' { $env:ENVPIN_TOKEN = 'epk_...'; ep login; Remove-Item Env:ENVPIN_TOKEN }
    Rn 'login with real token via $env' { $env:ENVPIN_TOKEN = $Tok; ep login; Remove-Item Env:ENVPIN_TOKEN }
    Rn 'logout' { ep logout }
    Rn 'ping after logout' { ep ping }
    Rn 'login again' { $env:ENVPIN_TOKEN = $Tok; ep login; Remove-Item Env:ENVPIN_TOKEN }
    '=== workspaces'
    Rn 'workspace show' { ep workspace show }
    Rn 'workspace new staging' { ep workspace new staging }
    foreach ($n in 'dev', 'ai-agent', 'old') { ep workspace new $n | Out-Null }
    Rn 'workspace list' { ep workspace list }
    Rn 'workspace select dev' { ep workspace select dev }
    Rn 'workspace delete old' { ep workspace delete old }
    ep workspace new old | Out-Null; ep -w old secrets set K1 abcdefghijkl | Out-Null
    Rn 'workspace delete old (non-empty)' { ep workspace delete old }
    Rn 'workspace delete old --force' { ep workspace delete old --force }
    Rn '-w staging show --type secret' { ep -w staging show --type secret }
    '=== secrets'
    Rn 'secrets set DB_PASSWORD (piped = prompt)' { 'prompt-value-123' | ep secrets set DB_PASSWORD }
    Rn 'secrets set LOG_LEVEL debug --plain --tag backend' { ep secrets set LOG_LEVEL debug --plain --tag backend }
    Rn 'secrets set API_KEY --tag backend --expires 2027-01-31 --desc "Stripe live key"' { 'long-api-value-1' | ep secrets set API_KEY --tag backend --expires 2027-01-31 --desc "Stripe live key" }
    Rn 'secrets set DB_PASSWORD v2' { 'prompt-value-456' | ep secrets set DB_PASSWORD }
    Rn 'secrets get DB_PASSWORD / LOG_LEVEL' { ep secrets get DB_PASSWORD; ep secrets get LOG_LEVEL }
    Rn 'secrets history' { ep secrets history DB_PASSWORD }
    Rn 'secrets rollback --version 2' { ep secrets rollback DB_PASSWORD --version 2 }
    Rn 'secrets rollback (no --version)' { ep secrets rollback DB_PASSWORD }
    Rn 'secrets get NOPE; if ($LASTEXITCODE -ne 0) {...} (cli.md powershell fence)' { ep secrets get NOPE; if ($LASTEXITCODE -ne 0) { Write-Error "envpin failed" } }
    ep secrets set OLD_KEY abcdefghijkl | Out-Null
    Rn 'secrets delete OLD_KEY (piped y)' { 'y' | ep secrets delete OLD_KEY }
    ep secrets set OLD_KEY abcdefghijkl | Out-Null
    Rn 'secrets delete OLD_KEY --yes' { ep secrets delete OLD_KEY --yes }
    Rn 'show / --type --tag / --search' { ep show; ep show --type secret --tag backend; ep show --search db }
    Rn 'show --json' { ep show --json | Select-Object -First 10 }
    '=== notes (fake editor; doc form with quoted path containing spaces)'
    $ed = Join-Path $Root 'ed dir'; New-Item -ItemType Directory -Force $ed | Out-Null
    Set-Content (Join-Path $ed 'fake.ps1') 'param($f) Set-Content -LiteralPath $f -Value "note body from fake editor"'
    $pw = (Get-Command pwsh).Source
    $env:EDITOR = '"' + $pw + '" -NoProfile -File "' + (Join-Path $ed 'fake.ps1') + '"'
    Rn 'notes add "Prod runbook" --tag ops' { ep notes add "Prod runbook" --tag ops }
    Rn 'notes edit' { ep notes edit "Prod runbook" }
    $env:EDITOR = '"' + (Join-Path $Root 'nope.exe') + '" --wait'
    Rn 'notes add with missing editor (error expected)' { ep notes add ideas }
    Remove-Item Env:EDITOR
    Rn 'notes add with NO editor and no terminal (Notepad refusal)' { $null | ep notes add ideas3 }
    Rn 'show --type note' { ep show --type note }
    '=== generate'
    Rn 'generate' { ep generate }
    Rn 'generate --length 48 --symbols' { ep generate --length 48 --symbols }
    Rn 'generate --save DB_PASSWORD' { ep generate --save DB_PASSWORD }
    '=== hook: load/unload/security (this pwsh session)'
    Rn 'load' { ep load }
    "DB_PASSWORD set: $([bool]$env:DB_PASSWORD) LOG_LEVEL=$env:LOG_LEVEL"
    Rn 'unload' { ep unload }
    Rn 'load --tag backend --tag postgres (no match)' { ep load --tag backend --tag postgres }
    Rn '-w dev load --verbose' { ep -w dev load --verbose }
    Rn 'unload' { ep unload }
    Rn 'security' { ep security }
    Rn 'security off --yes' { ep security off --yes }
    "ENVPIN_SECURITY=$($env:ENVPIN_SECURITY)"
    Rn 'secrets get API_KEY while off' { ep secrets get API_KEY }
    Rn 'security on' { ep security on }
    "ENVPIN_SECURITY=$($env:ENVPIN_SECURITY)"
    '=== run'
    Rn 'run -- npm test (npm.cmd stub)' { ep run -- npm test }
    Rn 'run --tag backend -- go run ./cmd/api [go not stubbed; real go is on PATH: skipped]' { 'skipped' }
    ep workspace new staging | Out-Null; ep -w ai-agent secrets set X1 abcdefghijkl --tag backend | Out-Null; ep -w ai-agent secrets set X2 abcdefghijkl --tag backend --tag stripe | Out-Null
    Rn 'run -w ai-agent --tag backend --tag stripe -- deploy --dry-run (./deploy.sh is bash only: deploy.cmd stub)' { ep run -w ai-agent --tag backend --tag stripe -- deploy --dry-run }
    Rn 'run without --' { ep run --tag backend npm test }
    '=== import / export'
    "A_ONE=1`nB_TWO=`"two words`"`n" | Set-Content -Encoding utf8 .env
    "P1=x1234567890`n" | Set-Content -Encoding ascii prod.env
    '{"J1":"jv-1234567890"}' | Set-Content -Encoding ascii secrets.json
    Rn 'import .env' { ep import .env }
    Rn 'import prod.env --tag prod --tag imported' { ep import prod.env --tag prod --tag imported }
    Rn 'import secrets.json --overwrite -w staging' { ep import secrets.json --overwrite -w staging }
    Rn 'export -o backup.env (no terminal: needs --yes)' { 'y' | ep export -o backup.env }
    Rn 'export --format json --tag prod -o prod.json --yes' { ep export --format json --tag prod -o prod.json --yes }
    Remove-Item .env -ErrorAction SilentlyContinue
    Rn 'export --yes -o .env' { ep export --yes -o .env }
    '=== backup / restore'
    $pass = 'fbpass-12345'
    Rn 'backup -o envpin-2026-11-25.etb (piped passphrase)' { $pass | ep backup -o envpin-2026-11-25.etb }
    Rn '$env:ENVPIN_BACKUP_PASSPHRASE; backup -o nightly.etb --force' { $env:ENVPIN_BACKUP_PASSPHRASE = $pass; ep backup -o nightly.etb --force; Remove-Item Env:ENVPIN_BACKUP_PASSPHRASE }
    Rn 'restore envpin-2026-11-25.etb (piped passphrase, then confirm y)' { "$pass`ny" | ep restore envpin-2026-11-25.etb }
    Rn 'restore nightly.etb --yes (env)' { $env:ENVPIN_BACKUP_PASSPHRASE = $pass; ep restore nightly.etb --yes; Remove-Item Env:ENVPIN_BACKUP_PASSPHRASE }
    Rn 'ping after restore' { ep ping }
    '=== users / tokens'
    Rn 'user add ai-agent' { ep user add ai-agent }
    Rn 'user add alice --password (piped twice)' { "alicepass-12345`nalicepass-12345" | ep user add alice --password }
    Rn 'user grant ai-agent ai-agent --read' { ep user grant ai-agent ai-agent --read }
    Rn 'user list' { ep user list }
    Rn 'token create run-only' { ep token create --user ai-agent --workspace ai-agent --run-only --ttl 24h --label "claude-code laptop" }
    ep user grant alice dev --read-write | Out-Null
    Rn 'token create read-only' { ep token create --user alice --workspace dev --read-only --label ci }
    Rn 'token list' { ep token list }
    Rn 'token revoke tok_... [AS WRITTEN]' { ep token revoke tok_... }
    Rn 'user revoke ai-agent ai-agent' { ep user revoke ai-agent ai-agent }
    Rn 'user delete ai-agent --yes' { ep user delete ai-agent --yes }
    '=== completion / shell init'
    Rn 'completion powershell | Out-String | Invoke-Expression (as in cli.md)' { ep completion powershell | Out-String | Invoke-Expression; 'sourced ok' }
    Rn 'completion bash (head)' { ep completion bash | Select-Object -First 2 }
    Rn 'shell init bash (head)' { ep shell init bash | Select-Object -First 2 }
    Rn 'shell init zsh (head)' { ep shell init zsh | Select-Object -First 2 }
    Rn 'shell init powershell | Invoke-Expression (README/install form)' { Invoke-Expression (& ep shell init powershell | Out-String); 'ok' }
    Rn 'server install --dry-run (Windows: prints plan, changes nothing)' { ep server install --dry-run }
    '=== ai-agents.md Route B (powershell fence), agent token'
    $tj = ep token create --user ai-agent2 --workspace ai-agent --run-only --ttl 24h --label x --json 2>&1 | Out-String
    ep user add ai-agent2 | Out-Null; ep user grant ai-agent2 ai-agent --read | Out-Null
    $tj = ep token create --user ai-agent2 --workspace ai-agent --run-only --ttl 24h --label agent2 --json | Out-String
    $ro = [regex]::Match($tj, 'epk_[A-Za-z0-9_-]+').Value
    ep -w ai-agent secrets set DB_PASSWORD pw-value-12345 | Out-Null
    $save = @{ H = $env:HOME; U = $env:USERPROFILE; A = $env:APPDATA }
    $ah = Join-Path $Root 'agenthome'; New-Item -ItemType Directory -Force (Join-Path $ah 'AppData') | Out-Null
    $env:HOME = $ah; $env:USERPROFILE = $ah; $env:APPDATA = Join-Path $ah 'AppData'
    $env:ENVPIN_SERVER = "http://127.0.0.1:$Port"
    $env:ENVPIN_TOKEN = $ro; $env:ENVPIN_WORKSPACE = 'ai-agent'
    Rn "agent: `$env:ENVPIN_TOKEN / ENVPIN_WORKSPACE; ep run --tag backend -- npm test" { ep run --tag backend -- npm test }
    Rn 'agent: secrets get forbidden' { ep secrets get DB_PASSWORD }
    Rn 'agent: run echo secret redacted' { ep run -- cmd /c "echo %DB_PASSWORD%" }
    Remove-Item Env:ENVPIN_WORKSPACE
    Rn 'agent: no ENVPIN_WORKSPACE (README: workspace not found)' { ep run --tag backend -- npm test }
    Remove-Item Env:ENVPIN_TOKEN, Env:ENVPIN_SERVER
    $env:HOME = $save.H; $env:USERPROFILE = $save.U; $env:APPDATA = $save.A
    '=== server flag examples (loopback only; --address 0.0.0.0 NOT RUN on Windows: firewall prompt)'
    $p2 = Get-Random -Minimum 20000 -Maximum 34000
    $h2 = Join-Path $Root 'home-s2'; New-Item -ItemType Directory -Force (Join-Path $h2 'AppData') | Out-Null
    $env:HOME = $h2; $env:USERPROFILE = $h2; $env:APPDATA = Join-Path $h2 'AppData'
    $s2 = Start-Process $cmd -ArgumentList @('server', '--port', $p2) -PassThru -WindowStyle Hidden -RedirectStandardOutput (Join-Path $Root 's2.out') -RedirectStandardError (Join-Path $Root 's2.err')
    $script:SrvPids += $s2.Id; Start-Sleep 4
    "server --port N health: " + (Invoke-RestMethod "http://127.0.0.1:$p2/api/v1/health" | ConvertTo-Json -Compress)
    $h3 = Join-Path $Root 'home-s3'; New-Item -ItemType Directory -Force (Join-Path $h3 'AppData') | Out-Null
    $env:HOME = $h3; $env:USERPROFILE = $h3; $env:APPDATA = Join-Path $h3 'AppData'
    Rn 'server --address 0.0.0.0 without --tls must refuse' { $job = Start-Process $cmd -ArgumentList @('server', '--address', '0.0.0.0', '--port', (Get-Random -Minimum 20000 -Maximum 34000)) -PassThru -Wait -WindowStyle Hidden -RedirectStandardError (Join-Path $Root 's3.err') -RedirectStandardOutput (Join-Path $Root 's3.out'); Get-Content (Join-Path $Root 's3.err') | Select-Object -First 2; "exit=$($job.ExitCode)" }
}
finally {
    foreach ($p in $script:SrvPids) { Stop-Process -Id $p -Force -ErrorAction SilentlyContinue }
    "`n[stopped server pids: $($script:SrvPids -join ',')]"
}
