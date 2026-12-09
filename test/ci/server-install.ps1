# Real run of `ep server install|status|stop|start|reset-admin|uninstall` on Windows (the
# per-user start-at-sign-in entry). It creates the HKCU Run value "envpin" and removes it
# again, and refuses to run where an envpin server is already installed for this user.
# Config, data and the binary live in a temp folder with a space in its name, on purpose.
#
# Usage: pwsh -NoProfile -File test\ci\server-install.ps1
param([string]$Repo = (Resolve-Path "$PSScriptRoot\..\..").Path)
$ErrorActionPreference = 'Continue'
$runKey = 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Run'
if ((Get-ItemProperty $runKey -ErrorAction SilentlyContinue).envpin) {
    'ABORT: an envpin server is already installed for this user; not touching it.'
    exit 2
}
$root = Join-Path ([IO.Path]::GetTempPath()) ("ep ci " + [guid]::NewGuid().ToString('N').Substring(0, 8))
New-Item -ItemType Directory -Force "$root\bin" | Out-Null
$exe = "$root\bin\ep.exe"
$script:fails = 0
function Check([bool]$cond, [string]$name, $detail = '') {
    if ($cond) { "ok   - $name" }
    else {
        "FAIL - $name"
        ($detail | Out-String) -replace 'epk_[A-Za-z0-9_-]{43}', 'epk_<hidden>' -split "`n" | Where-Object { $_.Trim() } | ForEach-Object { "       $_" }
        $script:fails++
    }
}
function Ep { $o = $null | & $exe @args 2>&1 | Out-String; $script:rc = $LASTEXITCODE; $o }
function Token { (Select-String -Path "$root\data\admin-token.txt" -Pattern '^admin_token=(.+)$' -ErrorAction SilentlyContinue).Matches | ForEach-Object { $_.Groups[1].Value } | Select-Object -First 1 }

try {
    Push-Location $Repo
    go build -o $exe ./cmd/ep
    $built = $LASTEXITCODE
    go build -o "$root\new.exe" ./cmd/ep
    Pop-Location
    if ($built -ne 0) { 'FAIL build'; exit 1 }

    $l = [Net.Sockets.TcpListener]::new([Net.IPAddress]::Loopback, 0); $l.Start(); $port = $l.LocalEndpoint.Port; $l.Stop()
    $cfg = "$root\server.yaml"
    "listen:`n  address: 127.0.0.1`n  port: $port`nstorage:`n  data_dir: $root\data`nunlock:`n  mode: keyfile`n  key_file: $root\master.key`n" | Set-Content -Encoding utf8 $cfg
    $env:ENVPIN_CLIENT_CONFIG = "$root\client.yaml"
    foreach ($v in 'ENVPIN_TOKEN', 'ENVPIN_SERVER', 'ENVPIN_WORKSPACE', 'ENVPIN_CONFIG') { Remove-Item "Env:$v" -ErrorAction SilentlyContinue }

    $o = Ep server
    Check ($rc -eq 0 -and $o -match 'Auto-start:\s+not installed' -and $o -match 'ep server install') "bare 'ep server' shows status and the command list" $o

    $o = Ep server install --dry-run --config $cfg
    Check ($rc -eq 0 -and $o -match 'Dry run' -and -not (Test-Path "$root\data")) 'install --dry-run changes nothing' $o

    $o = Ep server install --config $cfg
    Check ($rc -eq 0 -and $o -match 'envpin is installed and running' -and $o -match "http://127\.0\.0\.1:$port") 'install registers, starts and reports' $o
    $t1 = Token
    Check ([bool]$t1 -and -not $o.Contains([string]$t1)) 'credentials are in the file and not printed to a non-terminal' $o

    $o = Ep server status
    Check ($o -match 'Server:\s+running' -and $o -match 'Auto-start:\s+yes' -and $o.Contains(":$port") -and $o.Contains($cfg)) 'status (no flags) finds the installed server and its config' $o

    # One command connects: host, port, then the token, as a person would type them.
    "127.0.0.1`n$port`n$t1`n" | & $exe configure 2>&1 | Out-Null
    $o = Ep ping
    Check ($o -match 'status: ok') 'ep configure sets the address and logs in with the first-run token' $o

    $o = Ep server install --config $cfg
    Check ($rc -eq 0) 'install again is harmless' $o

    $o = Ep server stop; $stopRc = $rc; $st = Ep server status
    Check ($stopRc -eq 0 -and $st -match 'Server:\s+not running' -and $st -match 'Auto-start:\s+yes') 'stop stops it and keeps the auto-start' "$o$st"

    # What the installer does on an upgrade: with the server stopped the binary can be replaced.
    $copied = $true
    try { Copy-Item -LiteralPath "$root\new.exe" -Destination $exe -Force -ErrorAction Stop } catch { $copied = $false }
    Check $copied 'the binary can be replaced once the server is stopped'

    $o = Ep server start; $startRc = $rc; $st = Ep server status
    Check ($startRc -eq 0 -and $st -match 'Server:\s+running') 'start starts it again' "$o$st"

    $o = Ep server reset-admin --yes
    $t2 = Token
    Check ($rc -eq 0 -and [bool]$t2 -and $t1 -ne $t2 -and -not $o.Contains([string]$t2)) 'reset-admin issues a new token (server stopped and started again)' $o
    $o = Ep ping
    Check ($o -match 'token valid: no') 'the old token is rejected' $o
    $env:ENVPIN_TOKEN = $t2; Ep login | Out-Null; Remove-Item Env:ENVPIN_TOKEN
    $o = Ep ping
    Check ($o -match 'status: ok') 'the new token works' $o

    $o = Ep server uninstall; $unRc = $rc; $st = Ep server status --config $cfg
    $left = (Get-ItemProperty $runKey -ErrorAction SilentlyContinue).envpin
    Check ($unRc -eq 0 -and -not $left -and $st -match 'Server:\s+not running' -and $st -match 'Auto-start:\s+not installed' -and (Test-Path "$root\data\envpin.db")) 'uninstall removes the auto-start and keeps the data' "$o$st"

    # Full removal. It deletes the per-user envpin folders, so it runs on CI runners only.
    if ($env:CI -eq 'true') {
        Ep server install --config $cfg | Out-Null
        $o = Ep uninstall --purge --dry-run
        Check ($rc -eq 0 -and $o -match 'Dry run: nothing was changed' -and (Test-Path "$root\data\envpin.db") -and (Test-Path $exe)) 'uninstall --purge --dry-run lists and changes nothing' $o

        $o = Ep uninstall --purge
        Check ($rc -ne 0 -and (Test-Path "$root\data\envpin.db") -and (Test-Path $exe)) 'uninstall --purge without the confirmation changes nothing' $o

        $o = Ep uninstall --purge --yes; $unRc = $rc
        # The program and its folder are removed by a helper a few seconds after ep has ended.
        foreach ($i in 1..40) { if (-not (Test-Path "$root\bin")) { break }; Start-Sleep -Milliseconds 500 }
        $left = (Get-ItemProperty $runKey -ErrorAction SilentlyContinue).envpin
        $still = @(@($exe, "$root\bin", "$root\data", "$root\master.key", $cfg, "$root\client.yaml", "$env:APPDATA\envpin", "$env:USERPROFILE\.envpin") | Where-Object { Test-Path -LiteralPath $_ })
        $why = "rc=$unRc; Run entry left: $([bool]$left); still there: $($still -join ', ')"
        Check ($unRc -eq 0 -and -not $left -and $still.Count -eq 0) 'uninstall --purge removes the server, the program, the data and the config' ($why + "`n" + $o)
    }
}
finally {
    $v = (Get-ItemProperty $runKey -ErrorAction SilentlyContinue).envpin
    if ($v -and $v.Contains($root)) { Remove-ItemProperty $runKey -Name envpin }
    Get-CimInstance Win32_Process -Filter "Name='ep.exe'" | Where-Object { $_.ExecutablePath -eq $exe } | ForEach-Object { Stop-Process -Id $_.ProcessId -Force }
    Start-Sleep -Milliseconds 500
    if ($root -like "$([IO.Path]::GetTempPath())ep ci *") { Remove-Item -LiteralPath $root -Recurse -Force -ErrorAction SilentlyContinue }
}
''
if ($script:fails -eq 0) { 'server-install: all checks passed' } else { "server-install: $($script:fails) check(s) FAILED"; exit 1 }
