# T11 QA round 2: SPEC 11 acceptance criteria 2, 3, 6, 10 end to end in Windows PowerShell 5.1 or pwsh 7 against a REAL server.
# Usage: powershell -NoProfile -File t11r2_accept.ps1 -Target powershell|pwsh -Bin <dir with ep.exe> -OldBin <dir with an ep.exe built with another -X ...Version>
#        -Port N -Token epk_.. -Work <dir> [-Port2 N -Token2 epk_..  (second server with a different version)] [-CodePage 65001|850] [-OutEnc default|utf8]
# Needs node on PATH (child process for criterion 6). All state under -Work (USERPROFILE/HOME/APPDATA redirected there).
param(
  [ValidateSet('powershell','pwsh')][string]$Target = 'powershell',
  [Parameter(Mandatory)][string]$Bin, [Parameter(Mandatory)][string]$OldBin, [Parameter(Mandatory)][int]$Port, [Parameter(Mandatory)][string]$Token,
  [Parameter(Mandatory)][string]$Work, [int]$Port2 = 0, [string]$Token2 = '',
  [int]$CodePage = 65001, [ValidateSet('default','utf8')][string]$OutEnc = 'default'
)
$ErrorActionPreference = 'Continue'
New-Item -ItemType Directory -Force $Work, "$Work\home" | Out-Null
$base = "http://127.0.0.1:$Port"
$u8 = New-Object Text.UTF8Encoding $false
function Rest($method, $path, $obj, $tok = $Token) {
  $wc = New-Object Net.WebClient; $wc.Headers['Authorization'] = "Bearer $tok"; $wc.Headers['Content-Type'] = 'application/json; charset=utf-8'
  $json = $obj | ConvertTo-Json -Depth 5 -Compress
  $u8.GetString($wc.UploadData("$base/api/v1$path", $method, $u8.GetBytes($json)))
}
$script:pass = 0; $script:fail = 0; $script:fails = @()
function Chk($n, $cond, $d) { if ($cond) { $script:pass++; Write-Host "PASS $n" } else { $script:fail++; $script:fails += $n; Write-Host "FAIL $n -- $d" } }
$global:allOutput = ''

# ---------- seed ----------
try { [void](Rest POST '/workspaces' @{ name = 'acc' }) } catch {}
$e1 = [string][char]0xE9; $cjk = [string][char]0x65E5 + [char]0x672C + [char]0x8A9E; $emoji = [char]::ConvertFromUtf32(0x1F600)
$want = [ordered]@{
  ACC_AB1 = @('plain-ab-one', @('a','b'))
  ACC_AB2 = @('it''s a "q" $HOME $(Remove-Item C:\t11r2_pwn) `Remove-Item x` \n ;|& <> !! ~ * %PATH% $env:PATH', @('a','b'))
  ACC_AB3 = @('tags-reversed', @('b','a'))
  ACC_ABC = @("multi`nline`r`nvalue`n", @('a','b','c'))
  ACC_UNI = @(("$e1$cjk$emoji " + [char]0x2713), @('a','b'))
}
foreach ($k in $want.Keys) { [void](Rest PUT "/workspaces/acc/items/$k" @{ value = $want[$k][0]; tags = $want[$k][1] }) }
[void](Rest PUT '/workspaces/acc/items/ACC_A' @{ value = 'only-a'; tags = @('a') })
[void](Rest PUT '/workspaces/acc/items/ACC_B' @{ value = 'only-b'; tags = @('b') })
[void](Rest PUT '/workspaces/acc/items/ACC_C' @{ value = 'only-c'; tags = @('c') })
[void](Rest PUT '/workspaces/acc/items/ACC_AC' @{ value = 'a-and-c'; tags = @('a','c') })
[void](Rest PUT '/workspaces/acc/items/ACC_NONE' @{ value = 'no-tags-here'; tags = @() })
[void](Rest PUT '/workspaces/acc/items/ACC_NOTE' @{ value = 'note body a b'; tags = @('a','b'); type = 'note' })
[void](Rest PUT '/workspaces/acc/items/ACC_EXP' @{ value = 'expired-secret-qq'; tags = @('a','b'); expires_at = '2000-01-01T00:00:00Z' })
[void](Rest PUT '/workspaces/acc/items/ACC_SHOWME' @{ value = 'showme-secret-value-123'; tags = @('s') })
[void](Rest PUT '/workspaces/acc/items/ACC_RUN_SPLIT' @{ value = 'splitvalue-XYZ-123456'; tags = @('run') })
[void](Rest PUT '/workspaces/acc/items/ACC_RUN_ML' @{ value = "mlline1-AAAA`nmlline2-BBBB`nmlline3-CCCC"; tags = @('run') })

# ---------- run a case in a fresh child shell with the hook ----------
$prelude = @"
`$ErrorActionPreference = 'Continue'
[Console]::OutputEncoding = [Text.Encoding]::GetEncoding($CodePage); [Console]::InputEncoding = [Text.Encoding]::GetEncoding($CodePage)
$(if ($OutEnc -eq 'utf8') { '$OutputEncoding = [Text.Encoding]::UTF8' })
function M(`$k, `$v) { [Console]::Out.WriteLine("M:`$k=`$v") }
function Dump(`$path) { `$h = [Environment]::GetEnvironmentVariables('Process'); `$lines = foreach (`$k in (`$h.Keys | sort)) { "`$k`t" + [Convert]::ToBase64String([Text.Encoding]::UTF8.GetBytes([string]`$h[`$k])) }; [IO.File]::WriteAllLines(`$path, [string[]]`$lines) }
function EV(`$k) { [Environment]::GetEnvironmentVariable(`$k) }
"@
function Prep-Psi([string]$code, [string]$binDir, [string]$srv, [string]$tok, [switch]$NoHook) {
  $f = Join-Path $Work ([guid]::NewGuid().ToString('n') + '.ps1')
  $hook = if ($NoHook) { '' } else { "Invoke-Expression (& ep shell init powershell | Out-String)`n" }
  [IO.File]::WriteAllText($f, ($prelude + "`n" + $hook + $code), (New-Object Text.UTF8Encoding $true))
  $psi = New-Object Diagnostics.ProcessStartInfo
  $psi.FileName = $Target + '.exe'; $psi.Arguments = "-NoProfile -ExecutionPolicy Bypass -File `"$f`""
  $psi.UseShellExecute = $false; $psi.RedirectStandardOutput = $true; $psi.RedirectStandardError = $true; $psi.RedirectStandardInput = $true
  $psi.StandardOutputEncoding = [Text.Encoding]::UTF8; $psi.StandardErrorEncoding = [Text.Encoding]::UTF8
  $e = $psi.EnvironmentVariables
  $e['PATH'] = "$binDir;" + $e['PATH']
  foreach ($k in 'USERPROFILE','HOME','APPDATA','LOCALAPPDATA') { $e[$k] = "$Work\home" }
  $e['ENVPIN_CLIENT_CONFIG'] = "$Work\no-client.yaml"; $e['ENVPIN_SERVER'] = $srv; $e['ENVPIN_TOKEN'] = $tok; $e['ENVPIN_WORKSPACE'] = 'acc'
  foreach ($k in 'ENVPIN_HOOK','ENVPIN_LOADED','ENVPIN_SECURITY') { [void]$e.Remove($k) }
  $psi
}
function Parse-M($o) { $m = @{}; foreach ($l in ($o -split "`r?`n")) { if ($l -match '^M:([^=]*)=(.*)$') { $m[$Matches[1]] = $Matches[2] } }; $m }
function Run-Case([string]$code, [string]$stdin = $null, [string]$tok = $Token, [string]$binDir = $Bin, [string]$srv = $base) {
  $psi = Prep-Psi $code $binDir $srv $tok
  $p = [Diagnostics.Process]::Start($psi)
  if ($stdin) { $b = [Text.Encoding]::UTF8.GetBytes($stdin); $p.StandardInput.BaseStream.Write($b, 0, $b.Length); $p.StandardInput.BaseStream.Flush() }
  $p.StandardInput.Close()
  $so = $p.StandardOutput.ReadToEndAsync(); $se = $p.StandardError.ReadToEndAsync()
  if (-not $p.WaitForExit(180000)) { $p.Kill() }
  $o = $so.Result; $er = $se.Result
  $global:allOutput += "`n$o`n$er"
  [pscustomobject]@{ Out = $o; Err = $er; Rc = $p.ExitCode; M = (Parse-M $o) }
}
function Start-Case([string]$code) {
  $psi = Prep-Psi $code $Bin $base $Token
  $p = [Diagnostics.Process]::Start($psi); $p.StandardInput.Close()
  [pscustomobject]@{ P = $p; So = $p.StandardOutput.ReadToEndAsync(); Se = $p.StandardError.ReadToEndAsync() }
}
function Read-Env($path) { $h = @{}; foreach ($l in [IO.File]::ReadAllLines($path)) { $p = $l -split "`t", 2; if ($p.Count -eq 2) { $h[$p[0]] = $u8.GetString([Convert]::FromBase64String($p[1])) } }; $h }
function Env-Exe([string]$exeDir, [string]$a, [string]$tok = $Token) {
  $psi = New-Object Diagnostics.ProcessStartInfo; $psi.FileName = "$exeDir\ep.exe"; $psi.Arguments = $a
  $psi.UseShellExecute = $false; $psi.RedirectStandardOutput = $true; $psi.RedirectStandardError = $true; $psi.RedirectStandardInput = $true
  $e = $psi.EnvironmentVariables
  foreach ($k in 'USERPROFILE','HOME','APPDATA','LOCALAPPDATA') { $e[$k] = "$Work\home" }
  $e['ENVPIN_CLIENT_CONFIG'] = "$Work\no-client.yaml"; $e['ENVPIN_SERVER'] = $base; $e['ENVPIN_TOKEN'] = $tok
  $p = [Diagnostics.Process]::Start($psi); $p.StandardInput.Close()
  $o = $p.StandardOutput.ReadToEndAsync(); $er = $p.StandardError.ReadToEndAsync(); $p.WaitForExit()
  [pscustomobject]@{ Out = $o.Result; Err = $er.Result; Rc = $p.ExitCode }
}
Write-Host "=== Target=$Target CodePage=$CodePage OutEnc=$OutEnc"

############ Criterion 2 ############
$bf = "$Work\before.txt"; $af = "$Work\after.txt"; $uf = "$Work\after_unload.txt"
$r = Run-Case ("Dump '$bf'; ep load --tag a --tag b; M RC `$LASTEXITCODE; Dump '$af'; ep unload; M RC2 `$LASTEXITCODE; Dump '$uf'")
$B = Read-Env $bf; $A = Read-Env $af; $U = Read-Env $uf
$added = @($A.Keys | ? { -not $B.ContainsKey($_) } | sort); $removed = @($B.Keys | ? { -not $A.ContainsKey($_) } | sort)
$changed = @($A.Keys | ? { $B.ContainsKey($_) -and $B[$_] -cne $A[$_] } | sort)
$wrong = @($want.Keys | ? { $A[$_] -cne $want[$_][0] })
$unexp = @($added | ? { -not $want.Contains($_) -and $_ -ne 'ENVPIN_LOADED' })
Write-Host "   INFO diff after load: added=$($added -join ',') removed=$($removed -join ',') changed=$($changed -join ',') wrong=$($wrong -join ',')"
Chk 'C2 load: rc 0' ($r.M['RC'] -eq '0') "rc=$($r.M['RC']) $($r.Err)"
Chk 'C2 load: exactly the 5 a+b secrets added (+ENVPIN_LOADED only), values exact, nothing removed/changed' ($unexp.Count -eq 0 -and $wrong.Count -eq 0 -and $removed.Count -eq 0 -and $changed.Count -eq 0 -and @($added | ? { $_ -like 'ACC_*' }).Count -eq 5) "added=$($added -join ',') wrong=$($wrong -join ',') removed=$($removed -join ',') changed=$($changed -join ',')"
$nm = @($r.Out -split "`r?`n" | ? { $_ -and $_ -notmatch '^M:' })
Chk 'C2 load: stdout carries nothing but test markers' ($nm.Count -eq 0) ($nm -join '|')
$errLines = @($r.Err -split "`r?`n" | ? { $_ })
Chk 'C2 load: prints the count ''Loaded 5 secrets from workspace "acc".''' (($errLines -contains 'Loaded 5 secrets from workspace "acc".') -and @($errLines | ? { $_ -cmatch '^Loaded' }).Count -eq 1) ($errLines -join ' | ')
Chk 'C2 load: stderr has no values (expired warning + count + the unload line of the same case)' ($r.Err -notmatch 'plain-ab|tags-reversed|multi|only-a|only-b|expired-secret|it''s a|showme' -and $errLines.Count -le 3) ($errLines -join ' | ')
Chk 'C2 load: hostile values executed nothing' (-not (Test-Path 'C:\t11r2_pwn') -and -not (Test-Path 'x')) ''
$ua = @($U.Keys | ? { -not $B.ContainsKey($_) }); $ur = @($B.Keys | ? { -not $U.ContainsKey($_) }); $uc = @($U.Keys | ? { $B.ContainsKey($_) -and $B[$_] -cne $U[$_] })
Chk 'C2 unload: environment identical to before (names and values)' ($ua.Count -eq 0 -and $ur.Count -eq 0 -and $uc.Count -eq 0 -and $r.M['RC2'] -eq '0') "added=$($ua -join ',') removed=$($ur -join ',') changed=$($uc -join ',')"
$r = Run-Case 'ep load --tag a --tag b --tag c; M L (EV ENVPIN_LOADED)'
Chk 'C2 load a+b+c => only ACC_ABC' ($r.M['L'] -eq 'ACC_ABC' -and $r.Err -match 'Loaded 1 secret from workspace "acc"\.') "L=$($r.M['L']) $($r.Err)"
$r = Run-Case 'ep load --tag nosuchtag; M RC $LASTEXITCODE; M L (EV ENVPIN_LOADED)'
Chk 'C2 load with a tag nobody has => 0 loaded, no ENVPIN_LOADED' (-not $r.M['L']) "L=$($r.M['L']) rc=$($r.M['RC']) $($r.Err)"

############ Criterion 3 ############
$sync = "$Work\sync-$([guid]::NewGuid().ToString('n'))"; New-Item -ItemType Directory $sync | Out-Null
$codeA = 'M A0 (ep secrets get ACC_SHOWME); "y" | ep security off; M ARC $LASTEXITCODE; M A_SEC (EV ENVPIN_SECURITY); New-Item "' + $sync + '\a.ready" -ItemType File | Out-Null; $t=0; while (-not (Test-Path "' + $sync + '\b.done") -and $t -lt 300) { Start-Sleep -Milliseconds 100; $t++ }; M A_GET (ep secrets get ACC_SHOWME); M A_SHOW ((ep show --tag s) -join " / "); ep security on; M A_SEC_ON (EV ENVPIN_SECURITY); M A_GET_ON (ep secrets get ACC_SHOWME)'
$codeB = 'M B0 (ep secrets get ACC_SHOWME); New-Item "' + $sync + '\b.started" -ItemType File | Out-Null; $t=0; while (-not (Test-Path "' + $sync + '\a.ready") -and $t -lt 300) { Start-Sleep -Milliseconds 100; $t++ }; M B_SEC (EV ENVPIN_SECURITY); M B_GET (ep secrets get ACC_SHOWME); M B_SHOW ((ep show --tag s) -join " / "); New-Item "' + $sync + '\b.done" -ItemType File | Out-Null'
$cb = Start-Case $codeB; $ca = Start-Case $codeA
if (-not $ca.P.WaitForExit(120000)) { $ca.P.Kill() }; if (-not $cb.P.WaitForExit(120000)) { $cb.P.Kill() }
$oa = $ca.So.Result; $ob = $cb.So.Result; $ma = Parse-M $oa; $mb = Parse-M $ob
Chk 'C3 default: get masks (first 4 + 8 stars) in shell A before off' ($ma['A0'] -ceq 'show********') "A0=$($ma['A0'])"
Chk 'C3 shell A: security off (confirmed by piped y) reveals clear value to get and show; env var off' ($ma['A_GET'] -ceq 'showme-secret-value-123' -and $ma['A_SHOW'] -match 'showme-secret-value-123' -and $ma['A_SEC'] -eq 'off' -and $ma['ARC'] -eq '0') "get=$($ma['A_GET']) show=$($ma['A_SHOW']) sec=$($ma['A_SEC']) rc=$($ma['ARC']) err=$($ca.Se.Result)"
Chk 'C3 concurrent shell B (same kind, open at the same time) stays masked and has no ENVPIN_SECURITY' ($mb['B_GET'] -ceq 'show********' -and -not $mb['B_SEC'] -and $mb['B_SHOW'] -notmatch 'showme-secret-value-123' -and $mb['B_SHOW'] -match 'show\*{8}') "B_GET=$($mb['B_GET']) B_SEC=$($mb['B_SEC']) B_SHOW=$($mb['B_SHOW']) B0=$($mb['B0'])"
Chk 'C3 shell A: security on restores masking' ($ma['A_GET_ON'] -ceq 'show********' -and -not $ma['A_SEC_ON']) "on=$($ma['A_GET_ON']) sec=$($ma['A_SEC_ON'])"
$r = Run-Case 'M NEWSEC (EV ENVPIN_SECURITY); ep secrets get ACC_SHOWME; ep show --tag s'
Chk 'C3 a NEW shell afterwards starts masked (get and show; table has no clear value)' (-not $r.M['NEWSEC'] -and $r.Out -match '(?m)^show\*{8}\r?$' -and $r.Out -notmatch 'showme-secret-value-123' -and $r.Out -match 'show\*{8}') $r.Out
$r = Run-Case 'ep security off; M RC $LASTEXITCODE; M SEC (EV ENVPIN_SECURITY)' "n`n"
Chk 'C3 security off declined: stays masked, rc!=0, warning printed' (-not $r.M['SEC'] -and $r.M['RC'] -ne '0' -and $r.Err -match 'WARNING') "rc=$($r.M['RC']) $($r.Err)"

############ Criterion 6 ############
$tk = (Env-Exe $Bin '--json token create --user admin --run-only --workspace acc --label qa-r2 --ttl 1h')
$RT = [regex]::Match($tk.Out + $tk.Err, 'epk_[A-Za-z0-9_-]+').Value
Chk 'C6 run-only token created' ($RT -ne '') "$($tk.Err)"
@'
const fs = require('fs');
const a = process.env.ACC_RUN_SPLIT, b = process.env.ACC_RUN_ML;
const ok = (a === 'splitvalue-XYZ-123456' && b === 'mlline1-AAAA\nmlline2-BBBB\nmlline3-CCCC');
fs.writeSync(1, 'ENVCHECK=' + (ok ? 'ok' : 'bad') + '\n');
const sleep = () => Atomics.wait(new Int32Array(new SharedArrayBuffer(4)), 0, 0, 150);
const w = (fd, s) => { fs.writeSync(fd, Buffer.from(s)); sleep(); };
for (const fd of [1, 2]) {
  w(fd, a.slice(0, 7)); w(fd, a.slice(7) + '\n');
  w(fd, b + '\n');
  for (const ch of a) w(fd, ch);
  w(fd, '\n');
  const p = b.split('\n'); w(fd, p[0] + '\n' + p[1]); w(fd, '\n' + p[2] + '\n');
}
process.exit(3);
'@ | Set-Content -Encoding ASCII "$Work\child.js"
$r = Run-Case ("ep run --tag run node '$Work\child.js'; M RC `$LASTEXITCODE; ep run --tag run -- node '$Work\child.js' | Out-Null; M RC2 `$LASTEXITCODE") -tok $RT
$r1 = Run-Case ("ep run --tag run -- node '$Work\child.js'; M RC `$LASTEXITCODE") -tok $RT
$allRun = $r1.Out + "`n" + $r1.Err
Chk 'C6 run-only: command ran with the secrets in its environment (ENVCHECK=ok, exact values), exit code 3 propagated (with --)' ($r1.Out -match 'ENVCHECK=ok' -and $r1.M['RC'] -eq '3') "rc=$($r1.M['RC']) out=$($r1.Out) err=$($r1.Err)"
Chk 'C6 run-only: same without -- (D28) and piped through the hook: rc 3 both' ($r.M['RC'] -eq '3' -and $r.M['RC2'] -eq '3') "rc=$($r.M['RC']),$($r.M['RC2'])"
foreach ($x in @(@('with --', $r1), @('without --', $r))) {
  $both = $x[1].Out + "`n" + $x[1].Err
  Chk "C6 run-only ($($x[0])): single-line value does not appear in stdout or stderr (split + char-by-char writes)" ($both -notmatch 'splitvalue-XYZ-123456') $both
  $n = $both -replace "`r`n", "`n"
  Chk "C6 run-only ($($x[0])): multi-line value (whole and split at a line boundary) does not appear in stdout or stderr" (-not $n.Contains("mlline1-AAAA`nmlline2-BBBB`nmlline3-CCCC")) $both
  Chk "C6 run-only ($($x[0])): redaction markers on both stdout and stderr" ($x[1].Out -match 'REDACTED:ACC_RUN_SPLIT' -and $x[1].Err -match 'REDACTED:ACC_RUN_SPLIT') "out=$($x[1].Out) err=$($x[1].Err)"
}
Write-Host "   INFO per-line echo of a multi-line secret: leftover mlline lines=$(@(($r1.Out + "`n" + $r1.Err) -split "`r?`n" | ? { $_ -match 'mlline[123]-' }).Count)"
$r = Run-Case 'ep secrets get ACC_SHOWME; M G $LASTEXITCODE; ep load --tag s; M L $LASTEXITCODE; ep show --tag s; M S $LASTEXITCODE; ep security off --yes; ep secrets get ACC_SHOWME; M G2 $LASTEXITCODE' -tok $RT
Chk 'C6 run-only: get/load/show never yield the value (incl. after security off)' (($r.Out + $r.Err) -notmatch 'showme-secret-value-123' -and $r.M['G'] -ne '0' -and $r.M['L'] -ne '0') "G=$($r.M['G']) L=$($r.M['L']) S=$($r.M['S']) out=$($r.Out) err=$($r.Err)"
$r = Run-Case 'ep run --tag run cmd /c "echo %ENVPIN_TOKEN%"' -tok $RT
Chk 'C6 run-only: the token itself is redacted from run output (D19)' (($r.Out + $r.Err) -notmatch [regex]::Escape($RT) -and $r.Out -match 'REDACTED') "out=$($r.Out)"

############ Criterion 10 ############
$r = Run-Case 'ep show version; M RC $LASTEXITCODE'
Chk 'C10 same versions: Client/Server lines, compatible, no warning' ($r.Out -match '(?m)^Client:\s+envpin 1\.0\.0' -and $r.Out -match '(?m)^Server:\s+envpin 1\.0\.0' -and $r.Out -match 'compatible' -and ($r.Out + $r.Err) -notmatch 'Warning') "$($r.Out) | $($r.Err)"
$r = Run-Case 'ep show version; M RC $LASTEXITCODE' -binDir $OldBin
Chk 'C10 client 0.1.0 vs server 1.0.0: both versions reported, INCOMPATIBLE and a Warning' ($r.Out -match 'envpin 0\.1\.0' -and $r.Out -match '(?m)^Server:\s+envpin 1\.0\.0' -and ($r.Out + $r.Err) -match 'INCOMPATIBLE' -and ($r.Out + $r.Err) -match 'Warning:') "$($r.Out) | $($r.Err)"
if ($Port2) {
  $r = Run-Case 'ep show version; M RC $LASTEXITCODE' -srv "http://127.0.0.1:$Port2" -tok $Token2
  Chk 'C10 client 1.0.0 vs server 2.x: both versions reported and a mismatch warning' ($r.Out -match '(?m)^Client:\s+envpin 1\.0\.0' -and $r.Out -match '(?m)^Server:\s+envpin 2\.' -and ($r.Out + $r.Err) -match 'Warning') "$($r.Out) | $($r.Err)"
} else { Write-Host 'NOT RUN C10 client-vs-newer-server (no second server given)' }
$leak = [regex]::Matches($global:allOutput, 'showme-secret-value-123|splitvalue-XYZ|only-a\b|expired-secret-qq') | % { $_.Value }
Chk 'leak scan: no value text in harness captured outputs (outside security off)' (@($leak).Count -eq 0) (($leak | select -Unique) -join ',')
Write-Host "RESULT-ACCEPT $Target cp=$CodePage oe=$OutEnc : pass=$script:pass fail=$script:fail $($script:fails -join '; ')"
