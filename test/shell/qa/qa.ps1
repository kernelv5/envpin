# QA (T11) end-to-end for Windows PowerShell 5.1 and pwsh 7 against a REAL envpin server.
# Usage: powershell -File qa.ps1 -Target powershell|pwsh [-Variant plain|strict] [-FakePort 7853]
# Each case runs in a fresh child shell (stdout/stderr/exit captured at process level, like a terminal).
param(
  [ValidateSet('powershell','pwsh')][string]$Target = 'powershell',
  [ValidateSet('plain','strict')][string]$Variant = 'plain',
  [string]$Root = 'C:\path\to\temp\qa11',
  [int]$FakePort = 0
)
$ErrorActionPreference = 'Continue'
$bin = Join-Path $Root 'bin'
$w = Join-Path $Root 'win'
$work = Join-Path $Root ("work-" + $Target + "-" + $Variant); New-Item -ItemType Directory -Force $work | Out-Null
$expected = @{}
Get-Content (Join-Path $Root 'expected.txt') | % { $p = $_ -split ' '; $expected[$p[0]] = $p[1] }
$script:pass = 0; $script:fail = 0
function Ok($n) { $script:pass++; Write-Host "PASS $n" }
function Bad($n, $d) { $script:fail++; Write-Host "FAIL $n -- $d" }
function Chk($n, $cond, $d) { if ($cond) { Ok $n } else { Bad $n $d } }

$prelude = @'
$ErrorActionPreference = 'Continue'
function Sha($s) { $sha = [Security.Cryptography.SHA256]::Create(); (($sha.ComputeHash([Text.Encoding]::UTF8.GetBytes($s)) | % { $_.ToString('x2') }) -join '') }
function Mark($k, $v) { [Console]::Out.WriteLine("M:$k=$v") }
function IsSet($k) { return ($null -ne [Environment]::GetEnvironmentVariable($k)) }
function VSha($k) { $v = [Environment]::GetEnvironmentVariable($k); if ($null -eq $v) { 'UNSET' } else { Sha $v } }
'@
$strictPre = "`$ErrorActionPreference = 'Stop'; Set-StrictMode -Version Latest`n"

function Run-Case([string]$code, [string]$stdin = $null, [hashtable]$env = @{}, [switch]$NoHook, [switch]$NoStrict) {
  $f = Join-Path $work ([guid]::NewGuid().ToString('n') + '.ps1')
  $hook = if ($NoHook) { '' } else { "Invoke-Expression (& ep shell init powershell | Out-String)`n" }
  $pre = if ($Variant -eq 'strict' -and -not $NoStrict) { $strictPre } else { '' }
  if ($Variant -eq 'strict') { $code = $code.Replace(' 2>$null','') }  # PS 5.1 + $ErrorActionPreference=Stop turns any native stderr redirect into a terminating error (not the hook''s doing)
  [IO.File]::WriteAllText($f, ($prelude + "`n" + $hook + $pre + $code), (New-Object Text.UTF8Encoding $true))
  $psi = New-Object Diagnostics.ProcessStartInfo
  $psi.FileName = $Target + '.exe'
  $psi.Arguments = "-NoProfile -ExecutionPolicy Bypass -File `"$f`""
  $psi.UseShellExecute = $false
  $psi.RedirectStandardOutput = $true; $psi.RedirectStandardError = $true; $psi.RedirectStandardInput = $true
  $psi.StandardOutputEncoding = [Text.Encoding]::UTF8; $psi.StandardErrorEncoding = [Text.Encoding]::UTF8
  $psi.EnvironmentVariables['PATH'] = "$bin;" + $psi.EnvironmentVariables['PATH']
  $psi.EnvironmentVariables['USERPROFILE'] = "$w\home"; $psi.EnvironmentVariables['HOME'] = "$w\home"
  $psi.EnvironmentVariables['APPDATA'] = "$w\appdata"; $psi.EnvironmentVariables['LOCALAPPDATA'] = "$w\appdata"
  $psi.EnvironmentVariables['ENVPIN_CONFIG'] = "$w\server.yaml"; $psi.EnvironmentVariables['ENVPIN_CLIENT_CONFIG'] = "$w\client.yaml"
  foreach ($k in 'ENVPIN_HOOK','ENVPIN_LOADED','ENVPIN_SECURITY','ENVPIN_TOKEN','ENVPIN_SERVER','ENVPIN_WORKSPACE') { [void]$psi.EnvironmentVariables.Remove($k) }
  foreach ($k in $env.Keys) { $psi.EnvironmentVariables[$k] = $env[$k] }
  $p = [Diagnostics.Process]::Start($psi)
  if ($stdin) { $p.StandardInput.Write($stdin) }
  $p.StandardInput.Close()
  $so = $p.StandardOutput.ReadToEndAsync(); $se = $p.StandardError.ReadToEndAsync()
  if (-not $p.WaitForExit(120000)) { $p.Kill() }
  $o = $so.Result; $e = $se.Result
  $m = @{}; foreach ($l in ($o -split "`r?`n")) { if ($l -match '^M:([^=]*)=(.*)$') { $m[$Matches[1]] = $Matches[2] } }
  [pscustomobject]@{ Out = $o; Err = $e; Rc = $p.ExitCode; M = $m; Script = $f }
}
$AB = 'AB_HOSTILE','AB_LINES','AB_UNI','AB_HEREDOC','AB_CRLF','AB_DASHES','AB_PCT'
$NOTAB = 'A_ONLY','B_ONLY','EXPIRED_AB','NOTE_AB','LOG_LEVEL'
$markAB = '$AB = ' + "'" + ($AB -join "','") + "'" + "; foreach (`$k in `$AB) { Mark `$k (VSha `$k) }; foreach (`$k in 'A_ONLY','B_ONLY','EXPIRED_AB','NOTE_AB','LOG_LEVEL','ENVPIN_HOOK') { Mark `$k (VSha `$k) }; Mark LOADED ([Environment]::GetEnvironmentVariable('ENVPIN_LOADED')); Mark SEC ([Environment]::GetEnvironmentVariable('ENVPIN_SECURITY'))`n"
function Env-Exe($args2, $env = @{}) { # run ep.exe directly (no hook), process-level capture
  $psi = New-Object Diagnostics.ProcessStartInfo; $psi.FileName = Join-Path $bin 'ep.exe'; $psi.Arguments = $args2
  $psi.UseShellExecute = $false; $psi.RedirectStandardOutput = $true; $psi.RedirectStandardError = $true; $psi.RedirectStandardInput = $true
  foreach ($k in $env.Keys) { $psi.EnvironmentVariables[$k] = $env[$k] }
  $psi.EnvironmentVariables['USERPROFILE'] = "$w\home"; $psi.EnvironmentVariables['APPDATA'] = "$w\appdata"
  $psi.EnvironmentVariables['ENVPIN_CONFIG'] = "$w\server.yaml"; $psi.EnvironmentVariables['ENVPIN_CLIENT_CONFIG'] = "$w\client.yaml"
  foreach ($k in 'ENVPIN_HOOK','ENVPIN_LOADED','ENVPIN_SECURITY','ENVPIN_TOKEN','ENVPIN_SERVER','ENVPIN_WORKSPACE') { if (-not $env.ContainsKey($k)) { [void]$psi.EnvironmentVariables.Remove($k) } }
  $p = [Diagnostics.Process]::Start($psi); $p.StandardInput.Close()
  $o = $p.StandardOutput.ReadToEnd(); $e = $p.StandardError.ReadToEnd(); $p.WaitForExit()
  [pscustomobject]@{ Out = $o; Err = $e; Rc = $p.ExitCode }
}

Write-Host "=== Target=$Target Variant=$Variant"
# ---- 1. no hook --------------------------------------------------------------------------------
foreach ($c in 'load','unload','security off','security on','secrets load','secrets unload') {
  $r = Env-Exe "-w dev $c"
  Chk "nohook[$c] error+run hint+no stdout (rc=$($r.Rc))" ($r.Rc -ne 0 -and $r.Err -match 'ep run' -and $r.Err -match 'shell init' -and $r.Out -eq '') "err=$($r.Err) out=$($r.Out)"
}
$r = Run-Case -NoHook 'ep -w dev load; "after rc=$LASTEXITCODE"; Mark RC $LASTEXITCODE'
Chk "nohook in PS (exe call): rc!=0, hint on stderr" ($r.M['RC'] -ne '0' -and $r.Err -match 'ep run') "rc=$($r.M['RC']) err=$($r.Err)"

# ---- 2. load --tag a --tag b --------------------------------------------------------------------------
$r = Run-Case ('ep -w dev load --tag a --tag b; Mark RC $LASTEXITCODE; Mark QM $?; ' + $markAB + 'Mark OUTTYPE (Get-Command ep).CommandType')
$m = $r.M
Chk "hook defines function ep" ($m['OUTTYPE'] -eq 'Function') "type=$($m['OUTTYPE'])"
Chk "load rc=0, `$? true" ($m['RC'] -eq '0' -and $m['QM'] -eq 'True') "rc=$($m['RC']) q=$($m['QM']) err=$($r.Err)"
Chk "load: stderr = expired warning + 'Loaded 7 secrets' line only" ($r.Err -match 'Loaded 7 secrets from workspace "dev"\.' -and ($r.Err.Trim() -split "`r?`n").Count -eq 2) "err=[$($r.Err)]"
Write-Host "   stderr was: $(($r.Err.Trim() -split "`r?`n") -join '|')"
$stdoutNoMarkers = (($r.Out -split "`r?`n") | ? { $_ -and $_ -notmatch '^M:' }) -join "`n"
Chk "load: nothing but markers on stdout (no values, no code echoed)" ($stdoutNoMarkers -eq '') "stdout=[$stdoutNoMarkers]"
foreach ($k in $AB) { Chk "load: $k exact value" ($m[$k] -eq $expected[$k]) "got=$($m[$k]) want=$($expected[$k])" }
foreach ($k in $NOTAB) { Chk "load: $k NOT set" ($m[$k] -eq 'UNSET') "$k=$($m[$k])" }
Chk "ENVPIN_LOADED = AB keys" ((($m['LOADED'] -split ',' | sort) -join ',') -eq (($AB | sort) -join ',')) "loaded=$($m['LOADED'])"
Chk "ENVPIN_HOOK not left behind" ($m['ENVPIN_HOOK'] -eq 'UNSET') "hook=$($m['ENVPIN_HOOK'])"
Chk "load: no value fragments in stderr" ($r.Err -notmatch "it's a|pwned|plain-|expired-value|HOME|touch") "err=$($r.Err)"

# ---- 3. unload; twice; load twice then unload; flags ------------------------------------------------------
$r = Run-Case ('ep -w dev load --tag a --tag b 2>$null; ep unload; Mark RC $LASTEXITCODE; ' + $markAB + 'ep unload; Mark RC2 $LASTEXITCODE')
$m = $r.M
Chk "unload removes all AB + ENVPIN_LOADED" (($AB | ? { $m[$_] -ne 'UNSET' }).Count -eq 0 -and -not $m['LOADED'] -and $m['RC'] -eq '0') "m=$($m.GetEnumerator() | % { $_.Key + '=' + $_.Value })"
Chk "unload message + unload twice rc=0" ($r.Err -match 'Unloaded 7 secrets\.' -and $r.Err -match 'Unloaded 0 secrets\.' -and $m['RC2'] -eq '0') "err=$($r.Err)"
$r = Run-Case ('ep -w dev load --tag a 2>$null; ep -w dev load --tag b 2>$null; Mark HAVE ((IsSet "A_ONLY") -and (IsSet "B_ONLY") -and (IsSet "AB_PCT") -and (IsSet "LOG_LEVEL")); Mark LL $env:LOG_LEVEL; ep unload 2>$null; ' + $markAB + 'Mark LEFT @(@("A_ONLY","B_ONLY","LOG_LEVEL","AB_PCT") | ? { IsSet $_ }).Count')
Chk "load a then load b then unload: everything removed (D18)" ($r.M['HAVE'] -eq 'True' -and $r.M['LL'] -eq 'debug' -and $r.M['LEFT'] -eq '0' -and -not $r.M['LOADED']) "m=$($r.M.GetEnumerator() | % { $_.Key + '=' + $_.Value }) err=$($r.Err)"
$r = Run-Case ('ep --workspace=dev --verbose load --tag a --tag b; Mark S1 (IsSet "AB_PCT"); ep unload 2>$null; ep load -w dev --tag a --tag b --verbose 2>$null; Mark S2 (IsSet "AB_PCT"); ep unload 2>$null; ep -w dev secrets load --tag a --tag b 2>$null; Mark S3 (IsSet "AB_PCT"); ep -w dev secrets unload 2>$null; Mark S4 (IsSet "AB_PCT"); $env:ENVPIN_WORKSPACE = "dev"; ep load --tag a --tag b 2>$null; Mark S5 (IsSet "AB_PCT"); ep unload 2>$null; Remove-Item Env:ENVPIN_WORKSPACE; ep --json -w dev load --tag a --tag b 2>$null; Mark S6 (IsSet "AB_PCT"); ep unload 2>$null; ep -w prod load 2>$null; Mark S7 $env:PROD_KEY; ep unload 2>$null')
$m = $r.M
Chk "--workspace=dev --verbose: loaded; Keys line lists names, no values" ($m['S1'] -eq 'True' -and $r.Err -match 'Keys: AB_CRLF, AB_DASHES' -and $r.Err -notmatch "pwned|it's a") "err=$($r.Err)"
Chk "flags after command; secrets load/unload; ENVPIN_WORKSPACE; --json; prod" ($m['S2'] -eq 'True' -and $m['S3'] -eq 'True' -and $m['S4'] -eq 'False' -and $m['S5'] -eq 'True' -and $m['S6'] -eq 'True' -and $m['S7'] -eq 'prod-value-9') "m=$($m.GetEnumerator() | % { $_.Key + '=' + $_.Value })"

# ---- 4. zero matches ------------------------------------------------------------------------------------------
$r = Run-Case ('ep -w dev load --tag nosuchtag; Mark RC $LASTEXITCODE; Mark LOADED (IsSet "ENVPIN_LOADED")')
Chk "zero matches: rc 0, 'Loaded 0 secrets', no ENVPIN_LOADED" ($r.M['RC'] -eq '0' -and $r.Err -match 'Loaded 0 secrets from workspace "dev"' -and $r.M['LOADED'] -eq 'False') "err=$($r.Err)"

# ---- 5. failures ------------------------------------------------------------------------------------------------------
$r = Run-Case ('$env:AB_PCT = "precious"; $env:ENVPIN_TOKEN = "epk_bogus"; ep -w dev load --tag a --tag b 2>$null; Mark RC $LASTEXITCODE; Mark Q $?; Mark V $env:AB_PCT; Mark L (IsSet "ENVPIN_LOADED"); Remove-Item Env:ENVPIN_TOKEN; ep -w nosuchws load 2>$null; Mark RC2 $LASTEXITCODE; Mark V2 $env:AB_PCT; $env:ENVPIN_SERVER = "http://127.0.0.1:1"; ep -w dev load 2>$null; Mark RC3 $LASTEXITCODE; Mark V3 $env:AB_PCT; Remove-Item Env:ENVPIN_SERVER; ep load --bogusflag 2>$null; Mark RC4 $LASTEXITCODE; ep load extra 2>$null; Mark RC5 $LASTEXITCODE; ep load --help | Out-Null; Mark RC6 $LASTEXITCODE; Mark V6 $env:AB_PCT') 
$m = $r.M
Chk "failure: rc!=0 and nothing evaluated (bad token, nosuchws, unreachable)" ($m['RC'] -ne '0' -and $m['RC2'] -ne '0' -and $m['RC3'] -ne '0' -and $m['V'] -eq 'precious' -and $m['V2'] -eq 'precious' -and $m['V3'] -eq 'precious' -and $m['L'] -eq 'False') "m=$($m.GetEnumerator() | % { $_.Key + '=' + $_.Value }) err=$($r.Err)"
Chk "failure: bad flag / extra arg rc!=0; --help rc 0 and no eval" ($m['RC4'] -ne '0' -and $m['RC5'] -ne '0' -and $m['RC6'] -eq '0' -and $m['V6'] -eq 'precious') "m=$($m.GetEnumerator() | % { $_.Key + '=' + $_.Value })"
Write-Host "   INFO (accepted limitation D24/4): `$? after failed hooked load = $($m['Q']); LASTEXITCODE carries rc=$($m['RC'])"
if ($Target -eq 'pwsh') {
  $r = Run-Case ('ep -w nosuchws load 2>$null && Write-Output "M:REACHED=yes"; ep -w dev load --tag nosuchtag 2>$null && Write-Output "M:OKCHAIN=yes"')
  Write-Host "   INFO (accepted limitation): pwsh 7 'failing load && next' ran next = $($r.M['REACHED'])"
  Chk "pwsh 7: 'succeeding ep load && next' runs next" ($r.M['OKCHAIN'] -eq 'yes') "OKCHAIN=$($r.M['OKCHAIN'])"
}

# ---- 6. security -----------------------------------------------------------------------------------------------------------
$cmdShowGet = 'ep -w dev secrets get A_ONLY | % { Mark GET $_ }; $t = (ep -w dev show --type secret | Out-String); Mark SHOWLEAK ($t -match "plain-a"); Mark SHOWHOST ($t -match "AB_HOSTILE")' + "`n"
$r = Run-Case ('ep security; ' + $cmdShowGet + 'Mark SEC ([Environment]::GetEnvironmentVariable("ENVPIN_SECURITY"))')
Chk "default: status says on; show/get masked" ($r.Err -match 'Security is on' -and $r.M['GET'] -eq '********' -and $r.M['SHOWLEAK'] -eq 'False' -and $r.M['SHOWHOST'] -eq 'True') "m=$($r.M.GetEnumerator() | % { $_.Key + '=' + $_.Value }) err=$($r.Err)"
$r = Run-Case ('ep security off; Mark RC $LASTEXITCODE; Mark SEC ([Environment]::GetEnvironmentVariable("ENVPIN_SECURITY"))') -stdin "n`n"
Chk "security off answering n: warning, rc!=0, stays masked" ($r.M['RC'] -ne '0' -and -not $r.M['SEC'] -and $r.Err -match 'WARNING') "rc=$($r.M['RC']) sec=$($r.M['SEC']) err=$($r.Err)"
$r = Run-Case ('ep security off; Mark RC $LASTEXITCODE; Mark SEC ([Environment]::GetEnvironmentVariable("ENVPIN_SECURITY"))') -stdin ''
Chk "security off on EOF: refused, rc!=0, stays masked" ($r.M['RC'] -ne '0' -and -not $r.M['SEC']) "rc=$($r.M['RC']) sec=$($r.M['SEC']) err=$($r.Err)"
Write-Host "   EOF stderr: $(($r.Err.Trim() -split "`r?`n") -join '|')"
$r = Run-Case ('ep security off; Mark RC $LASTEXITCODE; Mark SEC ([Environment]::GetEnvironmentVariable("ENVPIN_SECURITY"))') -stdin "maybe`n"
Chk "security off answering 'maybe': stays masked" ($r.M['RC'] -ne '0' -and -not $r.M['SEC']) "sec=$($r.M['SEC'])"
$r = Run-Case ('ep security off; Mark RC $LASTEXITCODE; Mark SEC ([Environment]::GetEnvironmentVariable("ENVPIN_SECURITY")); ep security; ' + $cmdShowGet + '$env:ENVPIN_SECURITY | Out-Null; ep security off; Mark RC2 $LASTEXITCODE; Mark CHILD (& ' + $Target + ' -NoProfile -Command ''[Environment]::GetEnvironmentVariable("ENVPIN_SECURITY")''); ep security on; Mark SEC2 ([Environment]::GetEnvironmentVariable("ENVPIN_SECURITY")); ep -w dev secrets get A_ONLY | % { Mark GET2 $_ }; ep security off --yes; Mark SEC3 ([Environment]::GetEnvironmentVariable("ENVPIN_SECURITY")); ep security on; ep security bogus 2>$null; Mark RC4 $LASTEXITCODE; "ok"') -stdin "y`n"
$m = $r.M
Chk "security off answering y: warning shown, ENVPIN_SECURITY=off, rc 0" ($m['RC'] -eq '0' -and $m['SEC'] -eq 'off' -and $r.Err -match 'WARNING' -and $r.Err -match 'Security is off') "m=$($m.GetEnumerator() | % { $_.Key + '=' + $_.Value }) err=$($r.Err)"
Chk "after off: show / secrets get show clear value" ($m['GET'] -eq 'plain-a' -and $m['SHOWLEAK'] -eq 'True') "get=$($m['GET'])"
Chk "security off twice: second doesn't prompt (rc 0)" ($m['RC2'] -eq '0' -and $r.Err -match 'already off') "rc2=$($m['RC2'])"
Write-Host "   NOTE: child $Target process of an off session inherits ENVPIN_SECURITY = '$($m['CHILD'])'"
Chk "security on: unset; masked again" (-not $m['SEC2'] -and $m['GET2'] -eq '********') "sec2=$($m['SEC2']) get2=$($m['GET2'])"
Chk "security off --yes; bogus subcommand rc!=0" ($m['SEC3'] -eq 'off' -and $m['RC4'] -ne '0') "sec3=$($m['SEC3']) rc4=$($m['RC4'])"
$r = Run-Case ('"y" | ep security off; Mark SECP ([Environment]::GetEnvironmentVariable("ENVPIN_SECURITY"))')
Chk "pipeline input to hooked 'security off' works ('y' | ep security off)" ($r.M['SECP'] -eq 'off') "secp=$($r.M['SECP']) err=$($r.Err)"
$r = Run-Case ($cmdShowGet) -stdin ''
Chk "new terminal (fresh process) starts masked" ($r.M['GET'] -eq '********' -and $r.M['SHOWLEAK'] -eq 'False') "get=$($r.M['GET'])"

# ---- 7. passthrough ------------------------------------------------------------------------------------------------------------
$r = Run-Case ('$v = ep show version; Mark VER ($v -join "|"); Mark RCV $LASTEXITCODE; "piped-ps-1" | ep -w dev secrets set QA_PIPE --tag zz | Out-Null; Mark RCP $LASTEXITCODE; $env:ENVPIN_SECURITY = "off"; Mark GP (ep -w dev secrets get QA_PIPE); Remove-Item Env:ENVPIN_SECURITY; ep -w dev secrets delete QA_PIPE --yes | Out-Null; ep nosuchcmd 2>$null; Mark RCN $LASTEXITCODE; $c = envpin __complete se 2>$null; Mark COMP ($c -join ",")')
$m = $r.M
Chk "passthrough: show version, rc" ($m['RCV'] -eq '0' -and $m['VER'] -match 'envpin|\d+\.\d+') "ver=$($m['VER']) err=$($r.Err)"
Chk "passthrough: pipeline stdin reaches 'secrets set' (and value stored)" ($m['RCP'] -eq '0' -and $m['GP'] -eq 'piped-ps-1') "rcp=$($m['RCP']) gp=$($m['GP']) err=$($r.Err)"
Chk "passthrough: rc propagates; __complete works" ($m['RCN'] -ne '0' -and $m['COMP'] -match 'secrets' -and $m['COMP'] -match 'security') "rcn=$($m['RCN']) comp=$($m['COMP'])"
# completion alongside the hook
$r = Run-Case ('ep completion powershell | Out-String | Invoke-Expression; $res = TabExpansion2 -inputScript "envpin sec" -cursorColumn 11; Mark TAB (($res.CompletionMatches | % { $_.CompletionText }) -join ","); $res = TabExpansion2 -inputScript "ep shell init " -cursorColumn 18; Mark TAB2 (($res.CompletionMatches | % { $_.CompletionText }) -join ","); Mark CT (Get-Command ep).CommandType')
Chk "tab completion alongside hook (ep sec<TAB>)" ($r.M['TAB'] -match 'secrets' -and $r.M['TAB'] -match 'security' -and $r.M['CT'] -eq 'Function') "tab=$($r.M['TAB']) tab2=$($r.M['TAB2']) ct=$($r.M['CT']) err=$($r.Err)"
Write-Host "   tab2 (shell init <TAB>): $($r.M['TAB2'])"

# ---- 8. tokens ------------------------------------------------------------------------------------------------------------------------
$adm = ((Get-Content (Join-Path $w 'data\admin-token.txt')) | ? { $_ -match '^admin_token=' }) -replace 'admin_token=',''
$t = Env-Exe 'token create --user admin --run-only --label qa-run-ps' @{ ENVPIN_TOKEN = $adm }
$runTok = [regex]::Match($t.Out, 'epk_[A-Za-z0-9_-]+').Value
$t = Env-Exe 'token create --user admin --read-only --label qa-ro-ps' @{ ENVPIN_TOKEN = $adm }
$roTok = [regex]::Match($t.Out, 'epk_[A-Za-z0-9_-]+').Value
Chk "created run-only and read-only tokens" ($runTok -and $roTok) "run=$runTok ro=$roTok"
$r = Run-Case ('$env:ENVPIN_TOKEN = "' + $runTok + '"; ep -w dev load --tag a --tag b; Mark RC $LASTEXITCODE; Mark SET (IsSet "AB_PCT"); $env:ENVPIN_SECURITY = "off"; ep -w dev secrets get A_ONLY 2>$null | % { Mark GETV $_ }; Mark RCG $LASTEXITCODE')
Chk "run-only token: load refused with run hint, nothing set" ($r.M['RC'] -ne '0' -and $r.M['SET'] -eq 'False' -and $r.Err -match 'ep run') "rc=$($r.M['RC']) err=$($r.Err)"
Write-Host "   run-only stderr: $(($r.Err.Trim() -split "`r?`n") -join '|')"
Chk "run-only token + security off: secrets get shows no value" ($r.M['RCG'] -ne '0' -and -not $r.M['GETV'] -and $r.Out -notmatch 'plain-a' -and $r.Err -notmatch 'plain-a') "rcg=$($r.M['RCG']) getv=$($r.M['GETV'])"
$r = Run-Case ('$env:ENVPIN_TOKEN = "' + $roTok + '"; ep -w dev load --tag a --tag b 2>$null; Mark RC $LASTEXITCODE; Mark SET (IsSet "AB_PCT")')
Chk "read-only token: load works" ($r.M['RC'] -eq '0' -and $r.M['SET'] -eq 'True') "err=$($r.Err)"

# ---- 9. strict/odd: errors inside the user's session --------------------------------------------------------------------------------------
$r = Run-Case ('try { ep -w nosuchws load 2>$null; Mark AFTER "continued rc=$LASTEXITCODE" } catch { Mark AFTER "threw: $($_.Exception.Message)" }; Mark EAP $ErrorActionPreference')
Write-Host "   failing load in this variant -> $($r.M['AFTER']) (EAP=$($r.M['EAP']))"

# ---- 10. spoofed server (D23) ---------------------------------------------------------------------------------------------------------
if ($FakePort) {
  $mk = Join-Path $Root "markers-win"; New-Item -ItemType Directory -Force $mk | Out-Null; Get-ChildItem $mk | Remove-Item -Force
  $cfg = Join-Path $work 'fake-client.yaml'; "server: http://127.0.0.1:$FakePort`ntoken: epk_fake`n" | Set-Content -Encoding ascii $cfg
  $mkf = $mk -replace '\\','/'
  $spoofCode = @"
Write-Output 'pre'
`$P0 = `$env:PATH; `$PS0 = `$env:PSModulePath; `$CS0 = `$env:ComSpec; `$PE0 = `$env:PATHEXT
ep -w dev load; Mark RC `$LASTEXITCODE; Mark PSM (`$env:PSModulePath -eq `$PS0 -and `$env:ComSpec -eq `$CS0 -and `$env:PATHEXT -eq `$PE0); Mark PATHOK (`$env:PATH -eq `$P0); Mark SCRIPTED (IsSet 'SCRIPTED'); Mark GOOD ([Environment]::GetEnvironmentVariable('GOOD')); Mark NULV (IsSet 'NULV'); Mark LOADED ([Environment]::GetEnvironmentVariable('ENVPIN_LOADED')); Mark OKAY ([Environment]::GetEnvironmentVariable('OKAY'))
Mark PROT ((@('ENVPIN_SERVER','ENVPIN_SECURITY','Envpin_Token','ENVPIN_HOOK','LD_PRELOAD','ld_preload','PROMPT_COMMAND','HISTFILE','ZDOTDIR','BASH_FUNC_x','BIGV') | ? { IsSet `$_ }) -join ',')
`$env:ENVPIN_LOADED = 'GOOD,X; New-Item -ItemType File -Force ''$mkf/pwn_unl'',`$(New-Item -ItemType File -Force ''$mkf/pwn_unl2''),A B'
ep unload; Mark RCU `$LASTEXITCODE
"@
  $r = Run-Case $spoofCode -env @{ ENVPIN_CLIENT_CONFIG = $cfg }
  Write-Host "   spoof stderr:"; ($r.Err.Trim() -split "`r?`n") | % { Write-Host "     $_" }
  $made = @(Get-ChildItem $mk -ErrorAction SilentlyContinue)
  Chk "spoofed server: no code executed (markers: $($made.Name -join ' '))" ($made.Count -eq 0) ''
  Chk "spoofed server: script field ignored, NUL skipped, GOOD literal, LOADED=GOOD" ($r.M['SCRIPTED'] -eq 'False' -and $r.M['NULV'] -eq 'False' -and $r.M['LOADED'] -eq 'GOOD,OKAY' -and $r.M['OKAY'] -eq 'fine' -and $r.M['GOOD'].Length -gt 8) "m=$($r.M.GetEnumerator() | % { $_.Key + '=' + $_.Value })"
  Chk "spoofed server: PATH/Path/path, PSModulePath, ComSpec, PATHEXT unchanged; ENVPIN_*, LD_*, PROMPT_COMMAND... not set; BIGV skipped" ($r.M['PATHOK'] -eq 'True' -and $r.M['PSM'] -eq 'True' -and -not $r.M['PROT']) "pathok=$($r.M['PATHOK']) psm=$($r.M['PSM']) prot=$($r.M['PROT'])"
  Chk "spoofed server: warnings name keys only (no values)" ($r.Err -notmatch '\\\\evil|evil\.example|echo pwn|/evil') "err"
  Chk "spoofed server: no raw ESC on stderr" (-not $r.Err.Contains([string][char]27)) ''
}


# ---- 11. D24: never overwrite user's variables; size limits ---------------------------------------------------------------
$r = Run-Case ('$env:AB_PCT = "precious"; $env:AB_UNI = "mine"; ep -w dev load --tag a --tag b; Mark RC $LASTEXITCODE; Mark P1 $env:AB_PCT; Mark P2 $env:AB_UNI; Mark L ([Environment]::GetEnvironmentVariable("ENVPIN_LOADED")); ep -w dev load --tag a --tag b 2>$null; ep unload; Mark P3 $env:AB_PCT; Mark P4 $env:AB_UNI; Mark H (IsSet "AB_HOSTILE"); $env:ab_pcT = "lower"; Mark P5 $env:AB_PCT')
$m = $r.M
Chk "pre-existing vars not overwritten (also case-insensitive name), warning names key, count 5" ($m['P1'] -eq 'precious' -and $m['P2'] -eq 'mine' -and $r.Err -match 'Warning: AB_PCT is already set' -and $r.Err -match 'Warning: AB_UNI is already set' -and $r.Err -match 'Loaded 5 secrets') "m=$($m.GetEnumerator() | % { $_.Key + '=' + $_.Value }) err=$($r.Err)"
Chk "ENVPIN_LOADED excludes not-overwritten keys; unload keeps user's vars, removes envpin's" (($m['L'] -split ',') -notcontains 'AB_PCT' -and ($m['L'] -split ',') -notcontains 'AB_UNI' -and $m['P3'] -eq 'precious' -and $m['P4'] -eq 'mine' -and $m['H'] -eq 'False' -and $r.Err -match 'Unloaded 5 secrets') "L=$($m['L']) m=$($m.GetEnumerator() | % { $_.Key + '=' + $_.Value })"
$adm = ((Get-Content (Join-Path $w 'data\admin-token.txt')) | ? { $_ -match '^admin_token=' }) -replace 'admin_token=',''
$hh = @{ Authorization = "Bearer $adm" }
function Put-Secret($key, $value, $tag) { $b = [Text.Encoding]::UTF8.GetBytes((@{ value = $value; tags = @($tag) } | ConvertTo-Json -Compress)); $null = Invoke-RestMethod -Method PUT -Uri "http://127.0.0.1:7851/api/v1/workspaces/dev/items/$key" -Headers $hh -Body $b -ContentType 'application/json; charset=utf-8' }
function Del-Secret($key) { try { $null = Invoke-RestMethod -Method DELETE -Uri "http://127.0.0.1:7851/api/v1/workspaces/dev/items/$key" -Headers $hh } catch {} }
# protected names stored on the real server, in several cases
$prot = 'Path','PATH','path','ComSpec','COMSPEC','PATHEXT','PSModulePath','psmodulepath','ENVPIN_X','envpin_server','Envpin_Security','LD_PRELOAD','ld_preload','PROMPT','Prompt_Command','IFS','ps1','ZDOTDIR','BASH_FUNC_z'
foreach ($k in $prot) { Put-Secret $k 'x' 'prot2' }
$r = Run-Case ('$P0 = $env:PATH; ep -w dev load --tag prot2; Mark RC $LASTEXITCODE; Mark PATHOK ($env:PATH -eq $P0); Mark X ((@("ENVPIN_X","envpin_server","ENVPIN_SECURITY","LD_PRELOAD","ld_preload","PROMPT","IFS","ps1","ZDOTDIR","BASH_FUNC_z") | ? { IsSet $_ }) -join ","); Mark LOADED (IsSet "ENVPIN_LOADED"); Mark CS $env:ComSpec')
Chk "real server: Path/PATH/path/ComSpec/PATHEXT/PSModulePath/ENVPIN_*/LD_*/PROMPT... in any case are skipped (0 loaded)" ($r.M['RC'] -eq '0' -and $r.M['PATHOK'] -eq 'True' -and -not $r.M['X'] -and $r.M['LOADED'] -eq 'False' -and $r.Err -match 'Loaded 0 secrets' -and ([regex]::Matches($r.Err, 'changes how envpin')).Count -eq $prot.Count) "n=$(([regex]::Matches($r.Err, 'changes how envpin')).Count)/$($prot.Count) m=$($r.M.GetEnumerator() | % { $_.Key + '=' + $_.Value }) err=$($r.Err)"
$r = Run-Case ('ep -w dev run --tag prot2 -- cmd /c "echo child-sees-ENVPIN_X=%ENVPIN_X%" | % { Mark RUN $_ }')
Write-Host "   ep run child: $($r.M['RUN'])"
foreach ($k in $prot) { Del-Secret $k }
# size boundary: Windows limit = 32766 UTF-16 code units for KEY=value
$emoji = [char]::ConvertFromUtf32(0x1F600)
$cases = @(
  @{ n = 'ASCII 32766'; v = ('q' * 32759) ; load = $true },
  @{ n = 'ASCII 32767'; v = ('q' * 32760) ; load = $false },
  @{ n = 'emoji 32766 units'; v = ($emoji * 16379) + 'q'; load = $true },   # 16379*2+1 = 32759 value units
  @{ n = 'emoji 32768 units (16380 emoji; 16380*2=32760 value units)'; v = ($emoji * 16380); load = $false },
  @{ n = 'ASCII 140000'; v = ('q' * 140000); load = $false }
)
foreach ($cs in $cases) {
  Put-Secret 'QA_BIG' $cs.v 'big2'
  $r = Run-Case ('ep -w dev load --tag big2; Mark RC $LASTEXITCODE; Mark LEN ([Environment]::GetEnvironmentVariable("QA_BIG") | % { if ($_) { $_.Length } else { "unset" } }); Mark LOADED ([Environment]::GetEnvironmentVariable("ENVPIN_LOADED")); & cmd /c echo exec-ok | % { Mark EXEC $_ }; ep unload; Mark AFTER (IsSet "QA_BIG")')
  $isLoaded = $r.M['LEN'] -ne 'unset'
  Chk "size $($cs.n): $(if ($cs.load) {'loaded'} else {'skipped with warning, no raw error'}) (len=$($r.M['LEN']), count line ok)" (($isLoaded -eq $cs.load) -and $r.M['EXEC'] -eq 'exec-ok' -and $r.M['RC'] -eq '0' -and $r.Err -notmatch 'too long\.|At line|CategoryInfo' -and (($cs.load -and $r.Err -match 'Loaded 1 secret ') -or (-not $cs.load -and $r.Err -match 'Loaded 0 secrets' -and $r.Err -match 'skipped QA_BIG: value is too large' -and $r.M['LOADED'] -eq ''))) "m=$($r.M.GetEnumerator() | % { $_.Key + '=' + $_.Value }) err=$($r.Err.Substring(0, [Math]::Min(300, $r.Err.Length)))"
  Del-Secret 'QA_BIG'
}

# ---- 12. documentation of the $? limitation -------------------------------------------------------------------------------
$h = & (Join-Path $bin 'ep.exe') shell init --help | Out-String
$hook = & (Join-Path $bin 'ep.exe') shell init powershell | Out-String
Chk "shell init --help documents `$LASTEXITCODE / `$? limitation" ($h -match 'LASTEXITCODE' -and $h -match '\$\?') "help lacks it: $($h.Substring(0, [Math]::Min(200,$h.Length)))"
Chk "PowerShell hook comment documents `$LASTEXITCODE / `$? limitation" ($hook -match 'LASTEXITCODE' -and $hook -match '\$\?') ""
$r = Run-Case ('ep -w dev load --tag nosuchtag; Mark R0 $LASTEXITCODE; ep -w nosuchws load 2>$null; Mark R1 $LASTEXITCODE; ep security bogus 2>$null; Mark R2 $LASTEXITCODE; ep unload; Mark R3 $LASTEXITCODE; ep load --bogus 2>$null; Mark R4 $LASTEXITCODE; ep load --tag a --tag b 2>$null; Mark R5 $LASTEXITCODE; ep show version | Out-Null; Mark R6 $LASTEXITCODE; ep nosuchcmd 2>$null; Mark R7 $LASTEXITCODE; ep unload 2>$null')
Chk "`$LASTEXITCODE is correct: success 0 (load/unload/passthrough), failure non-zero (bad ws, bad subcommand, bad flag, unknown cmd)" ($r.M['R0'] -eq '0' -and $r.M['R1'] -ne '0' -and $r.M['R2'] -ne '0' -and $r.M['R3'] -eq '0' -and $r.M['R4'] -ne '0' -and $r.M['R5'] -eq '0' -and $r.M['R6'] -eq '0' -and $r.M['R7'] -ne '0') "m=$($r.M.GetEnumerator() | % { $_.Key + '=' + $_.Value })"
Write-Host "RESULT ${Target}/${Variant}: pass=$($script:pass) fail=$($script:fail)"
Remove-Item $work -Recurse -Force -ErrorAction SilentlyContinue
exit $script:fail
