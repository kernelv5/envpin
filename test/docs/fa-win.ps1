# T24 QA final-A Windows checks. usage: powershell|pwsh -NoProfile -File fa-win.ps1 -Bin <exe> -Root <dir under TEMP, new>
param([string]$Bin,[string]$Root)
$ErrorActionPreference='Continue'
if (-not $Root.StartsWith($env:TEMP)) { throw "Root must be under TEMP" }
New-Item -ItemType Directory -Force -Path "$Root\home\AppData\Roaming","$Root\home\AppData\Local","$Root\bin" | Out-Null
Copy-Item $Bin "$Root\bin\ep.exe" -Force
$env:USERPROFILE="$Root\home"; $env:HOME="$Root\home"; $env:APPDATA="$Root\home\AppData\Roaming"; $env:LOCALAPPDATA="$Root\home\AppData\Local"
Get-ChildItem Env: | Where-Object Name -like 'ENVPIN_*' | ForEach-Object { Remove-Item "Env:$($_.Name)" }
$env:Path = "$Root\bin;" + $env:Path
"PS " + $PSVersionTable.PSVersion
$port = Get-Random -Minimum 20000 -Maximum 40000
$p = Start-Process -FilePath "$Root\bin\ep.exe" -ArgumentList @('server','--port',"$port") -PassThru -WindowStyle Hidden -RedirectStandardOutput "$Root\s.out" -RedirectStandardError "$Root\s.err"
"server pid $($p.Id) port $port"
try {
  Start-Sleep 3
  "--- default paths (Windows column of install.md)"
  foreach ($f in @("$env:APPDATA\envpin\envpin-server.yaml","$env:APPDATA\envpin\data\envpin.db","$env:APPDATA\envpin\data\admin-token.txt","$env:APPDATA\envpin\master.key","$env:APPDATA\envpin\data\tls")) { "{0} exists={1}" -f ($f -replace [regex]::Escape($Root),'<root>'), (Test-Path $f) }
  $tokfile = "$env:APPDATA\envpin\data\admin-token.txt"
  $tok = ((Get-Content $tokfile | Where-Object { $_ -like 'admin_token=*' }) -replace '^admin_token=','')
  "server stdout redirected: token printed? " + ((Get-Content "$Root\s.out" -Raw) -match 'epk_')
  "--- ACL of key/data/admin file (owner-only)"
  foreach ($f in @("$env:APPDATA\envpin\master.key","$env:APPDATA\envpin\data\envpin.db",$tokfile)) { (icacls $f | Select-Object -First 3) -replace [regex]::Escape($Root),'<root>' }
  "--- client config path"
  $env:ENVPIN_TOKEN=$tok
  "127.0.0.1`n$port" | ep configure | Out-Null
  ep login | Out-Null
  Remove-Item Env:ENVPIN_TOKEN
  "client config at %USERPROFILE%\.envpin\config.yaml exists=" + (Test-Path "$env:USERPROFILE\.envpin\config.yaml")
  "--- README quick start (PowerShell) hook + load"
  Invoke-Expression (& ep shell init powershell | Out-String)
  'x' | Out-Null
  ep secrets set DB_PASSWORD s3cr3t-value --tag backend
  ep load --tag backend
  "DB_PASSWORD loaded length: " + $env:DB_PASSWORD.Length
  ep unload
  "after unload: [" + $env:DB_PASSWORD + "]"
  "--- L5: `$? after failed envpin command with hook"
  ep secrets get NOPE 2>$null; $q=$?; $l=$LASTEXITCODE; "secrets get NOPE: `$?=$q LASTEXITCODE=$l"
  ep run -- cmd /c exit 7 2>$null; $q=$?; $l=$LASTEXITCODE; "run exit 7: `$?=$q LASTEXITCODE=$l"
  "--- L9: non-ASCII piped text"
  "caf" + [char]0xE9 + "-value-12345" | ep secrets set UNI 2>$null | Out-Null
  $o = ep run -- cmd /c "echo %UNI%" 2>&1
  "default OutputEncoding=" + $OutputEncoding.EncodingName + " ; stored value via run (redacted shows key only), checking raw via security off:"
  ep security off --yes 2>$null | Out-Null
  ep secrets get UNI
  $OutputEncoding = [Text.Encoding]::UTF8
  "caf" + [char]0xE9 + "-value-12345" | ep secrets set UNI2 2>$null | Out-Null
  "with UTF8 OutputEncoding:"; ep secrets get UNI2
  ep security on 2>$null | Out-Null
  "--- agent Route B (PowerShell, no client config file): run-only token on ai-agent"
  ep workspace new ai-agent | Out-Null; ep user add ai-agent | Out-Null; ep user grant ai-agent ai-agent --read | Out-Null
  "db-pass-value-123" | ep -w ai-agent secrets set DB_PASSWORD 2>$null | Out-Null
  "sk-stripe-value-99" | ep -w ai-agent secrets set STRIPE_KEY --tag backend 2>$null | Out-Null
  $out = ep token create --user ai-agent --workspace ai-agent --run-only --ttl 24h --label "claude-code laptop" 2>&1 | Out-String
  $at = [regex]::Match($out,'epk_[A-Za-z0-9_-]+').Value
  Remove-Item "$env:USERPROFILE\.envpin\config.yaml"
  $env:ENVPIN_SERVER = "http://127.0.0.1:$port"
  $env:ENVPIN_TOKEN = $at
  $env:ENVPIN_WORKSPACE = 'ai-agent'
  ep run --tag backend -- cmd /c "echo K=%STRIPE_KEY% D=%DB_PASSWORD% T=%ENVPIN_TOKEN%"
  "LASTEXITCODE=$LASTEXITCODE"
  Remove-Item Env:ENVPIN_WORKSPACE
  ep run --tag backend -- cmd /c "echo K=%STRIPE_KEY%" 2>&1; "without ENVPIN_WORKSPACE LASTEXITCODE=$LASTEXITCODE"
  ep run -w ai-agent --tag backend -- cmd /c "echo K=%STRIPE_KEY%"; "with -w LASTEXITCODE=$LASTEXITCODE"
  "--- Windows: non-loopback without TLS"
  Remove-Item Env:ENVPIN_SERVER,Env:ENVPIN_TOKEN
  $r = & "$Root\bin\ep.exe" server --address 0.0.0.0 --port ($port+1) 2>&1 | Select-Object -First 2; $r -join ' '
  "exit=$LASTEXITCODE"
  "--- Ctrl+C equivalent not testable headless: NOT RUN"
} finally {
  Stop-Process -Id $p.Id -Force -ErrorAction SilentlyContinue
}
