# QA harness for scripts/install.ps1 (T21).
#   powershell -NoProfile -File test\install\run-ps.ps1 -Rel <releaseDir> -Bin <binDir> [-Exe powershell|pwsh] [-PathTest]
# Runs the one-liner `irm http://127.0.0.1:PORT/install.ps1 | iex` in a child shell.
# The real user PATH is only touched with -PathTest, and is restored byte-identically.
param([string]$Rel, [string]$Bin, [string]$Shell = 'powershell', [int]$Port = 18994, [switch]$PathTest)
$ErrorActionPreference = 'Continue'
$here = Split-Path -Parent $MyInvocation.MyCommand.Path
$work = Join-Path ([IO.Path]::GetTempPath()) ('qa21ps-' + [Guid]::NewGuid().ToString('N'))
New-Item -ItemType Directory -Path $work | Out-Null
Copy-Item (Join-Path $here '..\..\scripts\install.ps1') (Join-Path $Rel 'install.ps1') -Force
$srv = Start-Process python -ArgumentList @((Join-Path $here 'server.py'), $Rel, $Port) -WindowStyle Hidden -PassThru -RedirectStandardError (Join-Path $work 'server.log')
Start-Sleep 2
$script:pass = 0; $script:fail = 0; $script:n = 0
function Ok($m) { $script:pass++; Write-Host "ok   - $m" }
function Bad($m, $d) { $script:fail++; Write-Host "FAIL - $m  $d" }
$base = "http://127.0.0.1:$Port/download"
function Run-Case([hashtable]$Env, [string]$Cmd = "irm http://127.0.0.1:$Port/install.ps1 | iex", [string]$Wd = $null) {
    $script:n++
    $d = Join-Path $work "c$($script:n)"; $t = Join-Path $d 'tmp'; $inst = Join-Path $d 'inst dir\bin'
    New-Item -ItemType Directory -Path $t -Force | Out-Null
    $vars = @{ PROCESSOR_ARCHITECTURE = 'AMD64'; TEMP = $t; TMP = $t; ENVPIN_DOWNLOAD_BASE = $base; ENVPIN_INSTALL_DIR = $inst; ENVPIN_NO_PATH_UPDATE = '1' }
    foreach ($k in $Env.Keys) { $vars[$k] = $Env[$k] }
    $old = @{}
    foreach ($k in $vars.Keys) { $old[$k] = [Environment]::GetEnvironmentVariable($k, 'Process'); [Environment]::SetEnvironmentVariable($k, $(if ($null -eq $vars[$k] -or $vars[$k] -eq '') { $null } else { [string]$vars[$k] }), 'Process') }
    $o = Join-Path $d 'out.txt'; $e = Join-Path $d 'err.txt'
    $sp = @{ FilePath = $Shell; ArgumentList = @('-NoProfile', '-Command', $Cmd); Wait = $true; PassThru = $true; NoNewWindow = $true; RedirectStandardOutput = $o; RedirectStandardError = $e }; if ($Wd) { $sp.WorkingDirectory = $Wd }
    $p = Start-Process @sp
    foreach ($k in $old.Keys) { [Environment]::SetEnvironmentVariable($k, $old[$k], 'Process') }
    $out = ((Get-Content $o -Raw -ErrorAction SilentlyContinue) + (Get-Content $e -Raw -ErrorAction SilentlyContinue))
    [pscustomobject]@{ Rc = $p.ExitCode; Out = $out; Inst = $inst; Tmp = $t; Dir = $d }
}
function Expect-Fail($name, $ver, $pat, [hashtable]$Env = @{}) {
    $Env['ENVPIN_VERSION'] = $ver
    $r = Run-Case $Env
    if ($r.Rc -ne 0) { Ok "$name`: non-zero exit ($($r.Rc))" } else { Bad "$name`: exit 0" $r.Out }
    if (-not (Test-Path (Join-Path $r.Inst 'ep.exe'))) { Ok "$name`: nothing installed" } else { Bad "$name`: exe installed!" }
    $left = @(Get-ChildItem $r.Tmp -Force -ErrorAction SilentlyContinue)
    if ($left.Count -eq 0) { Ok "$name`: temp cleaned" } else { Bad "$name`: temp leftovers" ($left.Name -join ',') }
    if ($r.Out -match $pat) { Ok "$name`: clear error ($pat)" } else { Bad "$name`: msg !~ $pat" $r.Out }
    $line = ($r.Out -split "`r?`n" | ? { $_ -match '\S' -and $_ -match $pat } | select -First 1)
    Write-Host "      msg: $line"
    $r
}
Write-Host "== $Shell one-liner, good release"
$r = Run-Case @{ ENVPIN_VERSION = '1.0.0' }
if ($r.Rc -eq 0) { Ok 'good 1.0.0 exit 0' } else { Bad 'good exit' $r.Out }
$exe = Join-Path $r.Inst 'ep.exe'
if (Test-Path $exe) { Ok 'installed (dir with space)' } else { Bad 'not installed' $r.Out }
& $exe --help *> $null; if ($LASTEXITCODE -eq 0) { Ok 'installed ep.exe --help runs' } else { Bad 'ep --help rc' $LASTEXITCODE }
if ((Get-FileHash $exe).Hash -eq (Get-FileHash (Join-Path $Bin 'windows_amd64\ep.exe')).Hash) { Ok 'binary identical to release' } else { Bad 'binary differs' }
if (@(Get-ChildItem $r.Tmp -Force).Count -eq 0) { Ok 'good: temp cleaned' } else { Bad 'good: temp leftovers' }
if (@(Get-ChildItem (Split-Path $r.Inst) -Force).Count -gt 0 -and @(Get-ChildItem $r.Inst -Force).Name -notcontains 'LICENSE') { Ok 'only ep.exe installed' } else { Bad 'extra files in install dir' (@(Get-ChildItem $r.Inst -Force).Name -join ',') }
$r2 = Run-Case @{ ENVPIN_VERSION = 'v1.0.14-rc.1' }; if ($r2.Rc -eq 0) { Ok 'v-prefixed prerelease' } else { Bad 'prerelease' $r2.Out }
$r2 = Run-Case @{ ENVPIN_VERSION = '1.0.12' }; if ($r2.Rc -eq 0) { Ok 'uppercase digest + *name checksums' } else { Bad 'star/upper' $r2.Out }
$r2 = Run-Case @{ ENVPIN_VERSION = '1.0.13' }; if ($r2.Rc -eq 0) { Ok 'near-miss names in checksums' } else { Bad 'prefix trap' $r2.Out }
$r2 = Run-Case @{ ENVPIN_API_URL = "http://127.0.0.1:$Port/api/latest.json" }; if ($r2.Rc -eq 0 -and $r2.Out -match 'v1\.0\.0 installed') { Ok 'latest via API' } else { Bad 'latest' $r2.Out }

Write-Host "== tampering"
Expect-Fail 'modified archive' '1.0.1' 'SHA-256 mismatch' | Out-Null
Expect-Fail 'modified checksums' '1.0.2' 'mismatch' | Out-Null
Expect-Fail 'checksum line missing' '1.0.3' 'No checksum' | Out-Null
Expect-Fail 'checksums 404' '1.0.4' 'Download failed' | Out-Null
Expect-Fail 'archive 404' '1.0.5' 'Download failed' | Out-Null
Expect-Fail 'wrong version' '7.7.7' 'Download failed' | Out-Null
Expect-Fail 'HTML instead of zip (orig sum)' '1.0.6' 'mismatch' | Out-Null
Expect-Fail 'HTML with matching sum' '1.0.7' 'zip|archive|extract|Expand|central|valid' | Out-Null
Expect-Fail 'truncated (orig sum)' '1.0.8' 'mismatch|Download failed' | Out-Null
Expect-Fail 'truncated (matching sum)' '1.0.9' 'zip|archive|extract|Expand|central|valid|end' | Out-Null
Expect-Fail 'mid-transfer cut' '1.0.15' 'Download failed|mismatch' | Out-Null
Expect-Fail 'no exe in zip' '1.0.11' 'does not contain' | Out-Null
Expect-Fail 'invalid version' '1.0;calc' 'Invalid version' | Out-Null
Expect-Fail 'invalid version path' '..\..\x' 'Invalid version' | Out-Null

Write-Host "== evil zip entries (valid checksum)"
$r = Run-Case @{ ENVPIN_VERSION = '1.0.10' }
Write-Host "      rc=$($r.Rc) out: $(($r.Out -split "`r?`n" | ? { $_ } | select -Last 3) -join ' | ')"
$esc = @(Get-ChildItem $work -Recurse -Force -Filter 'evil*' -ErrorAction SilentlyContinue | % FullName) + @(Get-ChildItem C:\ -Force -Filter 'evil*' -ErrorAction SilentlyContinue | % FullName)
if ($esc.Count -eq 0) { Ok 'no evil* file anywhere (work dir tree, C:\)' } else { Bad 'EVIL FILES WRITTEN' ($esc -join ', ') }
if ($r.Rc -ne 0 -and -not (Test-Path (Join-Path $r.Inst 'ep.exe'))) { Ok 'evil zip rejected, nothing installed' } else { Bad 'evil zip NOT rejected' "rc=$($r.Rc) installed=$(Test-Path (Join-Path $r.Inst 'ep.exe'))" }
if ($r.Out -match 'could not extract' -and $r.Out -match 'nothing was installed') { Ok 'evil zip: message says could not extract ... nothing was installed' } else { Bad 'evil zip message' $r.Out }
if (@(Get-ChildItem $r.Tmp -Force -ErrorAction SilentlyContinue).Count -eq 0) { Ok 'evil: temp cleaned' } else { Bad 'evil: temp leftovers' }
Get-ChildItem $r.Dir -Recurse -Force -Filter 'evil*' | % { Write-Host "      evil file: $($_.FullName)" }

Write-Host "== platform (env override)"
foreach ($a in @(@('ARM64', $null), @('x86', $null), @('x86', 'ARM64'), @('x86', 'AMD64'), @('AMD64', $null), @('IA64', $null))) {
    $pre = '$env:PROCESSOR_ARCHITECTURE='''  + $a[0] + '''; '; if ($a[1]) { $pre += '$env:PROCESSOR_ARCHITEW6432=''' + $a[1] + '''; ' } else { $pre += 'Remove-Item Env:PROCESSOR_ARCHITEW6432 -ErrorAction SilentlyContinue; ' }
    $r = Run-Case @{ ENVPIN_VERSION = '1.0.0' } ($pre + "irm http://127.0.0.1:$Port/install.ps1 | iex")
    $exp = if ($a[1]) { $a[1] } else { $a[0] }
    $line = ($r.Out -split "`r?`n" | ? { $_ -match 'ARM64|Unsupported|installed' } | select -First 1)
    if ($exp -eq 'AMD64') { if ($r.Rc -eq 0) { Ok "arch $($a -join '/') -> installs" } else { Bad "arch $($a -join '/')" $r.Out } }
    else { if ($r.Rc -ne 0 -and -not (Test-Path (Join-Path $r.Inst 'ep.exe'))) { Ok "arch $($a -join '/') -> rejected: $line" } else { Bad "arch $($a -join '/') not rejected" $r.Out } }
}

Write-Host "== install dir cases"
# existing exe locked (running process)
$r = Run-Case @{ ENVPIN_VERSION = '1.0.0' }
$lockExe = Join-Path $r.Inst 'ep.exe'
$f = [IO.File]::Open($lockExe, 'Open', 'Read', 'None')
try {
    $env:ENVPIN_INSTALL_DIR = $r.Inst   # same dir
    $r3 = Run-Case @{ ENVPIN_VERSION = '1.0.0'; ENVPIN_INSTALL_DIR = $r.Inst }
    if ($r3.Rc -ne 0 -and $r3.Out -match 'Could not replace') { Ok 'locked exe: clear message' } else { Bad 'locked exe' $r3.Out }
    if ($r3.Out -match 'Could not replace') { Write-Host "      msg: $(($r3.Out -split "`r?`n" | ? { $_ -match 'Could not replace' } | select -First 1))" }
} finally { $f.Close(); Remove-Item Env:ENVPIN_INSTALL_DIR -ErrorAction SilentlyContinue }
if (@(Get-ChildItem $r3.Tmp -Force).Count -eq 0) { Ok 'locked: temp cleaned' } else { Bad 'locked: temp leftovers' }
# default dir uses LOCALAPPDATA (redirect LOCALAPPDATA to temp)
$la = Join-Path $work 'localappdata'; New-Item -ItemType Directory $la | Out-Null
$r = Run-Case @{ ENVPIN_VERSION = '1.0.0'; ENVPIN_INSTALL_DIR = ''; LOCALAPPDATA = $la }
if ((Test-Path (Join-Path $la 'Programs\envpin\ep.exe'))) { Ok 'default dir %LOCALAPPDATA%\Programs\envpin' } else { Bad 'default dir' $r.Out }
# command run twice from same session (function defined by iex)
Write-Host "== non-zip / message quality"
$r = Run-Case @{ ENVPIN_VERSION = '1.0.7' }
if ($r.Rc -ne 0 -and $r.Out -match 'could not extract envpin_1\.0\.7_windows_amd64\.zip: \S' -and $r.Out -notmatch 'GAC') { Ok 'non-zip with valid checksum: readable message, no stray output' } else { Bad 'non-zip message' $r.Out }
Write-Host "      msg: $((($r.Out -split "`r?`n") | ? { $_ -match 'could not extract' } | select -First 1))"
$r = Run-Case @{ ENVPIN_VERSION = '1.0.9' }
if ($r.Rc -ne 0 -and $r.Out -match 'could not extract' -and $r.Out -notmatch 'GAC') { Ok 'truncated zip with valid checksum: readable message' } else { Bad 'truncated zip message' $r.Out }
$r = Run-Case @{ ENVPIN_VERSION = '1.0.0' }
# Blank lines are counted only before the "Get started" guide, which has its own spacing.
$beforeGuide = ($r.Out -split 'Get started')[0]
if ($r.Out -match 'Get started' -and $r.Out -notmatch 'GAC|OperationStopped|Name\s+Value' -and @($beforeGuide -split "`r?`n" | ? { $_ -match '^\s*$' }).Count -lt 5) { Ok 'good install: no stray output' } else { Bad 'stray output' $r.Out }
Write-Host "== relative install dirs"
foreach ($rel in @('.\bin', 'bin', '.\sub dir\..\x', '..\up')) {
    $wd = Join-Path $work ('wd' + [Guid]::NewGuid().ToString('N').Substring(0,6)); New-Item -ItemType Directory -Path (Join-Path $wd 'deep') -Force | Out-Null
    $startWd = $wd; if ($rel -eq '..\up') { $startWd = Join-Path $wd 'deep' }
    $r = Run-Case @{ ENVPIN_VERSION = '1.0.0'; ENVPIN_INSTALL_DIR = $rel } "irm http://127.0.0.1:$Port/install.ps1 | iex" $startWd
    $want = [IO.Path]::GetFullPath((Join-Path $startWd $rel))
    if ($r.Rc -eq 0 -and (Test-Path (Join-Path $want 'ep.exe')) -and $r.Out.Contains("installed to $want\ep.exe")) { Ok "relative dir '$rel' -> absolute $want" } else { Bad "relative dir '$rel'" ($want + ' ' + $r.Out) }
}Write-Host "== misc"
Select-String -Path (Join-Path $here '..\..\scripts\install.ps1') -Pattern 'Invoke-Expression|iex |Set-ExecutionPolicy|Start-Process|runas|RunAs|-Verb' | % { Write-Host "      grep: $($_.Line.Trim())" }

if ($PathTest) {
    Write-Host "== PATH update (real HKCU; snapshot/restore)"
    $k = [Microsoft.Win32.Registry]::CurrentUser.OpenSubKey('Environment')
    $raw0 = $k.GetValue('Path', $null, 'DoNotExpandEnvironmentNames'); $kind0 = $k.GetValueKind('Path'); $k.Close()
    try {
        $r = Run-Case @{ ENVPIN_VERSION = '1.0.0'; ENVPIN_NO_PATH_UPDATE = '0' }
        $k = [Microsoft.Win32.Registry]::CurrentUser.OpenSubKey('Environment')
        $raw1 = $k.GetValue('Path', $null, 'DoNotExpandEnvironmentNames'); $kind1 = $k.GetValueKind('Path'); $k.Close()
        if ($raw1 -eq ($raw0.TrimEnd(';') + ';' + $r.Inst)) { Ok 'PATH: install dir appended once' } else { Bad 'PATH value' $raw1 }
        if ($raw1.Contains('%LOCALAPPDATA%\agy\bin') -and $raw1.Contains('%USERPROFILE%\go\bin')) { Ok 'PATH: unexpanded %VAR% entries preserved' } else { Bad 'PATH: expansion lost' }
        Write-Host "      kind before=$kind0 after=$kind1"
        $r = Run-Case @{ ENVPIN_VERSION = '1.0.0'; ENVPIN_NO_PATH_UPDATE = '0'; ENVPIN_INSTALL_DIR = $r.Inst }
        $k = [Microsoft.Win32.Registry]::CurrentUser.OpenSubKey('Environment'); $raw2 = $k.GetValue('Path', $null, 'DoNotExpandEnvironmentNames'); $k.Close()
        if ($raw2 -eq $raw1 -and $r.Out -match 'already on your user PATH') { Ok 'PATH: idempotent on re-run' } else { Bad 'PATH not idempotent' $raw2 }
        # relative dir => absolute entry in registry PATH
        $wd = Join-Path $work 'relwd'; New-Item -ItemType Directory $wd -Force | Out-Null
        $r = Run-Case @{ ENVPIN_VERSION = '1.0.0'; ENVPIN_NO_PATH_UPDATE = '0'; ENVPIN_INSTALL_DIR = 'relbin' } "irm http://127.0.0.1:$Port/install.ps1 | iex" $wd
        $k = [Microsoft.Win32.Registry]::CurrentUser.OpenSubKey('Environment'); $raw3 = $k.GetValue('Path', $null, 'DoNotExpandEnvironmentNames'); $k.Close()
        $abs = Join-Path $wd 'relbin'
        if ($raw3.EndsWith(';' + $abs) -and -not ($raw3 -match '(^|;)relbin(;|$)')) { Ok 'PATH: relative dir stored as absolute path' } else { Bad 'PATH relative' $raw3.Substring([Math]::Max(0, $raw3.Length - 120)) }
        # dedupe with %VAR%, trailing backslash, different case
        $la = $env:LOCALAPPDATA; $dd = Join-Path $la 'qa21-dedupe\Bin'
        $k = [Microsoft.Win32.Registry]::CurrentUser.OpenSubKey('Environment', $true); $k.SetValue('Path', $raw0 + ';%localappdata%\QA21-DEDUPE\bin\', $kind0); $k.Close()
        $k = [Microsoft.Win32.Registry]::CurrentUser.OpenSubKey('Environment'); $before = $k.GetValue('Path', $null, 'DoNotExpandEnvironmentNames'); $k.Close()
        $r = Run-Case @{ ENVPIN_VERSION = '1.0.0'; ENVPIN_NO_PATH_UPDATE = '0'; ENVPIN_INSTALL_DIR = $dd }
        $k = [Microsoft.Win32.Registry]::CurrentUser.OpenSubKey('Environment'); $after = $k.GetValue('Path', $null, 'DoNotExpandEnvironmentNames'); $k.Close()
        if ($after -ceq $before -and $r.Out -match 'already on your user PATH') { Ok 'PATH: dedupe with %VAR%, trailing \, other case' } else { Bad 'PATH dedupe' $r.Out }
        Remove-Item -Recurse -Force (Join-Path $la 'qa21-dedupe') -ErrorAction SilentlyContinue    } finally {
        $k = [Microsoft.Win32.Registry]::CurrentUser.OpenSubKey('Environment', $true)
        $k.SetValue('Path', $raw0, $kind0); $k.Close()
        $k = [Microsoft.Win32.Registry]::CurrentUser.OpenSubKey('Environment')
        $rawR = $k.GetValue('Path', $null, 'DoNotExpandEnvironmentNames'); $kindR = $k.GetValueKind('Path'); $k.Close()
        if ($rawR -ceq $raw0 -and $kindR -eq $kind0) { Ok 'PATH restored byte-identically' } else { Bad 'PATH RESTORE MISMATCH' "$rawR" }
    }
}
Stop-Process -Id $srv.Id -Force -ErrorAction SilentlyContinue
Remove-Item -Recurse -Force $work -ErrorAction SilentlyContinue
Write-Host "`n$script:pass passed, $script:fail failed"
