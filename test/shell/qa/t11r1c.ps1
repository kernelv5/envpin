# T11 QA round 1c: t11r1b with L9-precise non-ASCII checks (B6/B7 tightened) + L5 check. Run AFTER t11r1.ps1 -Setup / seed.ps1. Same parameters as t11r1b.ps1: PowerShell 5.1 / pwsh 7 against a REAL envpin server.
# Usage: powershell -File t11r1.ps1 -Target powershell|pwsh -Bin <dir with ep.exe> -Port N -Token epk_.. -Expected <expected.txt> -Work <dir>
#        [-CodePage 65001|850] [-OutEnc default|utf8] [-Setup]
# -Setup seeds extra items (protected names, big value) over REST (once per server).
param(
  [ValidateSet('powershell','pwsh')][string]$Target = 'powershell',
  [Parameter(Mandatory)][string]$Bin, [Parameter(Mandatory)][int]$Port, [Parameter(Mandatory)][string]$Token,
  [Parameter(Mandatory)][string]$Expected, [Parameter(Mandatory)][string]$Work,
  [int]$CodePage = 65001, [ValidateSet('default','utf8','utf8nobom')][string]$OutEnc = 'default', [switch]$Setup
)
$ErrorActionPreference = 'Continue'
New-Item -ItemType Directory -Force $Work | Out-Null
$base = "http://127.0.0.1:$Port"
function RestBytes($method, $path, $obj) {
  $wc = New-Object Net.WebClient; $wc.Headers['Authorization'] = "Bearer $Token"; $wc.Headers['Content-Type'] = 'application/json; charset=utf-8'
  if ($method -eq 'GET') { return [Text.Encoding]::UTF8.GetString($wc.DownloadData("$base/api/v1$path")) }
  $json = $obj | ConvertTo-Json -Depth 5 -Compress
  [Text.Encoding]::UTF8.GetString($wc.UploadData("$base/api/v1$path", $method, [Text.Encoding]::UTF8.GetBytes($json)))
}
function GetValue($ws, $key) { try { (RestBytes GET "/workspaces/$ws/items/$key" $null | ConvertFrom-Json).value } catch { $null } }
if ($Setup) {
  $big = 'x' * 200000
  $items = @(
    @('PATH','pv-path'),@('LD_PRELOAD','pv-ld'),@('DYLD_INSERT_LIBRARIES','pv-dyld'),@('PROMPT_COMMAND','pv-pc'),
    @('BASH_ENV','pv-bash'),@('IFS','pv-ifs'),@('PS1','pv-ps1'),@('ENVPIN_SECURITY','off'),@('ENVPIN_TOKEN','pv-tok'),
    @('ENVPIN_SERVER','http://evil.invalid'),@('OKP','okp-value'))
  foreach ($i in $items) { RestBytes PUT "/workspaces/dev/items/$($i[0])" @{ value = $i[1]; tags = @('prot') } | Out-Null }
  RestBytes PUT '/workspaces/dev/items/BIGV' @{ value = $big; tags = @('big') } | Out-Null
  RestBytes PUT '/workspaces/dev/items/SMALLV' @{ value = 'small'; tags = @('big') } | Out-Null
  Write-Host 'seeded extra'; exit 0
}
$exp = @{}; Get-Content $Expected | % { $p = $_ -split ' '; $exp[$p[0]] = $p[1] }
$script:pass = 0; $script:fail = 0; $script:fails = @()
function Chk($n, $cond, $d) { if ($cond) { $script:pass++; Write-Host "PASS $n" } else { $script:fail++; $script:fails += $n; Write-Host "FAIL $n -- $d" } }
$AB = 'AB_HOSTILE','AB_LINES','AB_UNI','AB_HEREDOC','AB_CRLF','AB_DASHES','AB_PCT'

$prelude = @"
`$ErrorActionPreference = 'Continue'
[Console]::OutputEncoding = [Text.Encoding]::GetEncoding($CodePage); [Console]::InputEncoding = [Text.Encoding]::GetEncoding($CodePage)
$(if ($OutEnc -eq 'utf8') { '$OutputEncoding = [Text.Encoding]::UTF8' })
$(if ($OutEnc -eq 'utf8nobom') { '$OutputEncoding = New-Object Text.UTF8Encoding $false' })
function Sha(`$s) { `$sha = [Security.Cryptography.SHA256]::Create(); ((`$sha.ComputeHash([Text.Encoding]::UTF8.GetBytes(`$s)) | % { `$_.ToString('x2') }) -join '') }
function M(`$k, `$v) { [Console]::Out.WriteLine("M:`$k=`$v") }
function VSha(`$k) { `$v = [Environment]::GetEnvironmentVariable(`$k); if (`$null -eq `$v) { 'UNSET' } else { Sha `$v } }
function VLen(`$k) { `$v = [Environment]::GetEnvironmentVariable(`$k); if (`$null -eq `$v) { 'UNSET' } else { `$v.Length } }
"@
function Run-Case([string]$code, [string]$stdin = $null, [switch]$NoHook, [hashtable]$env = @{}, [string]$tok = $Token) {
  $f = Join-Path $Work ([guid]::NewGuid().ToString('n') + '.ps1')
  $hook = if ($NoHook) { '' } else { "Invoke-Expression (& ep shell init powershell | Out-String)`n" }
  [IO.File]::WriteAllText($f, ($prelude + "`n" + $hook + $code), (New-Object Text.UTF8Encoding $true))
  $psi = New-Object Diagnostics.ProcessStartInfo
  $psi.FileName = $Target + '.exe'; $psi.Arguments = "-NoProfile -ExecutionPolicy Bypass -File `"$f`""
  $psi.UseShellExecute = $false; $psi.RedirectStandardOutput = $true; $psi.RedirectStandardError = $true; $psi.RedirectStandardInput = $true
  $psi.StandardOutputEncoding = [Text.Encoding]::UTF8; $psi.StandardErrorEncoding = [Text.Encoding]::UTF8
  $e = $psi.EnvironmentVariables
  $e['PATH'] = "$Bin;" + $e['PATH']
  foreach ($k in 'USERPROFILE','HOME','APPDATA','LOCALAPPDATA') { $e[$k] = "$Work\home" }
  New-Item -ItemType Directory -Force "$Work\home" | Out-Null
  $e['ENVPIN_CLIENT_CONFIG'] = "$Work\no-client.yaml"; $e['ENVPIN_SERVER'] = $base; $e['ENVPIN_TOKEN'] = $tok; $e['ENVPIN_WORKSPACE'] = 'dev'
  foreach ($k in 'ENVPIN_HOOK','ENVPIN_LOADED','ENVPIN_SECURITY') { [void]$e.Remove($k) }
  foreach ($k in $env.Keys) { $e[$k] = $env[$k] }
  $p = [Diagnostics.Process]::Start($psi)
  if ($stdin) { $b = [Text.Encoding]::UTF8.GetBytes($stdin); $p.StandardInput.BaseStream.Write($b, 0, $b.Length); $p.StandardInput.BaseStream.Flush() }
  $p.StandardInput.Close()
  $so = $p.StandardOutput.ReadToEndAsync(); $se = $p.StandardError.ReadToEndAsync()
  if (-not $p.WaitForExit(180000)) { $p.Kill() }
  $o = $so.Result; $er = $se.Result
  $m = @{}; foreach ($l in ($o -split "`r?`n")) { if ($l -match '^M:([^=]*)=(.*)$') { $m[$Matches[1]] = $Matches[2] } }
  $global:allOutput += "`n$o`n$er"
  [pscustomobject]@{ Out = $o; Err = $er; Rc = $p.ExitCode; M = $m }
}
function Env-Exe([string]$a, [string]$in = '') {
  $psi = New-Object Diagnostics.ProcessStartInfo; $psi.FileName = "$Bin\ep.exe"; $psi.Arguments = $a
  $psi.UseShellExecute = $false; $psi.RedirectStandardOutput = $true; $psi.RedirectStandardError = $true; $psi.RedirectStandardInput = $true
  $e = $psi.EnvironmentVariables
  foreach ($k in 'USERPROFILE','HOME','APPDATA','LOCALAPPDATA') { $e[$k] = "$Work\home" }
  $e['ENVPIN_CLIENT_CONFIG'] = "$Work\no-client.yaml"; $e['ENVPIN_SERVER'] = $base; $e['ENVPIN_TOKEN'] = $Token
  foreach ($k in 'ENVPIN_HOOK','ENVPIN_LOADED','ENVPIN_SECURITY') { [void]$e.Remove($k) }
  $p = [Diagnostics.Process]::Start($psi); $p.StandardInput.Close()
  $o = $p.StandardOutput.ReadToEnd(); $er = $p.StandardError.ReadToEnd(); $p.WaitForExit()
  [pscustomobject]@{ Out = $o; Err = $er; Rc = $p.ExitCode }
}
$global:allOutput = ''
Write-Host "=== Target=$Target CodePage=$CodePage OutEnc=$OutEnc"
$markAll = '$AB = ' + "'" + ($AB -join "','") + "'" + '; foreach ($k in $AB) { M $k (VSha $k) }; foreach ($k in ''A_ONLY'',''B_ONLY'',''EXPIRED_AB'',''NOTE_AB'',''LOG_LEVEL'') { M $k (VSha $k) }; M LOADED ([Environment]::GetEnvironmentVariable(''ENVPIN_LOADED'')); M SEC ([Environment]::GetEnvironmentVariable(''ENVPIN_SECURITY'')); M HOOKVAR ([Environment]::GetEnvironmentVariable(''ENVPIN_HOOK''))' + "`n"


function Hex($s) { if ($null -eq $s) { 'NULL' } else { (([Text.Encoding]::UTF8.GetBytes($s)) | % { $_.ToString('x2') }) -join ' ' } }
function Ex($c) { [string]::Join('', ($c | % { [char]::ConvertFromUtf32($_) })) }
function StoredEq($key, $expected) { $v = GetValue 'dev' $key; [pscustomobject]@{ Ok = [string]::Equals($v, $expected, [StringComparison]::Ordinal); Hex = (Hex $v) } }
$u8 = [Text.Encoding]::UTF8
$r0 = Run-Case 'M OE ([string]$OutputEncoding.WebName); M OEBOM (($OutputEncoding.GetPreamble().Length))'
Write-Host "   INFO OutputEncoding=$($r0.M['OE']) preambleLen=$($r0.M['OEBOM'])"
$wc = New-Object Net.WebClient; $wc.Headers['Authorization'] = "Bearer $Token"; $wc.Headers['Content-Type'] = 'application/json; charset=utf-8'

# ---------- B: piped stdin exactness ----------
$r = Run-Case ('"y" | ep security off; M RC $LASTEXITCODE; M SEC ([Environment]::GetEnvironmentVariable(''ENVPIN_SECURITY''))')
Chk 'B1 "y" | security off => off' ($r.M['SEC'] -eq 'off' -and $r.M['RC'] -eq '0') "sec=$($r.M['SEC']) err=$($r.Err)"
$r = Run-Case ('"n" | ep security off; M RC $LASTEXITCODE; M SEC ([Environment]::GetEnvironmentVariable(''ENVPIN_SECURITY''))')
Chk 'B2 "n" | security off => stays on (masked)' ($r.M['SEC'] -eq '' -and $r.M['RC'] -ne '0') "sec=$($r.M['SEC']) rc=$($r.M['RC']) err=$($r.Err)"
$r = Run-Case ('"" | ep security off; M RC $LASTEXITCODE; M SEC ([Environment]::GetEnvironmentVariable(''ENVPIN_SECURITY''))')
Chk 'B3 empty line | security off => stays on' ($r.M['SEC'] -eq '') "sec=$($r.M['SEC']) rc=$($r.M['RC']) err=$($r.Err)"
[void]$wc.UploadData("$base/api/v1/workspaces/dev/items/QA_DEL1", 'PUT', $u8.GetBytes('{"value":"to-delete","tags":["qb"]}'))
$r = Run-Case ('"y" | ep secrets delete QA_DEL1; M RC $LASTEXITCODE')
Chk 'B4 "y" | secrets delete KEY deletes' ($null -eq (GetValue 'dev' 'QA_DEL1') -and $r.M['RC'] -eq '0') "rc=$($r.M['RC']) err=$($r.Err)"
[void]$wc.UploadData("$base/api/v1/workspaces/dev/items/QA_DEL2", 'PUT', $u8.GetBytes('{"value":"keep-me","tags":["qb"]}'))
$r = Run-Case ('"n" | ep secrets delete QA_DEL2; M RC $LASTEXITCODE')
Chk 'B4b "n" | secrets delete KEY does NOT delete' ((GetValue 'dev' 'QA_DEL2') -eq 'keep-me') "rc=$($r.M['RC']) err=$($r.Err)"
$null = Env-Exe '-w dev secrets delete QA_DEL2 --yes'
$r = Run-Case ('"value" | ep secrets set QA_SET1; M RC $LASTEXITCODE')
$s = StoredEq 'QA_SET1' 'value'
Chk 'B5 "value" | secrets set stores exactly "value" (no U+FEFF, no CR/LF)' ($s.Ok -and $r.M['RC'] -eq '0') "stored bytes=[$($s.Hex)] rc=$($r.M['RC']) err=$($r.Err)"
$r = Run-Case ('"line1`nline2" | ep secrets set QA_SET1B; M RC $LASTEXITCODE')
Write-Host "   INFO multi-line piped value stored bytes=[$(Hex (GetValue 'dev' 'QA_SET1B'))] rc=$($r.M['RC'])"
$na = 'e' + [char]0xE9 + ' ' + [char]0x65E5 + [char]0x672C + ' ' + (Ex @(0x1F600))
$naCode = '$na = ''e'' + [char]0xE9 + '' '' + [char]0x65E5 + [char]0x672C + '' '' + [char]::ConvertFromUtf32(0x1F600); '
$r = Run-Case ($naCode + '$na | ep secrets set QA_NA1; M RC $LASTEXITCODE')
$s = StoredEq 'QA_NA1' $na
$isLossy = ($Target -eq 'powershell' -and $OutEnc -eq 'default')   # L9: PS 5.1 default $OutputEncoding is ASCII
$naAscii = [Text.Encoding]::ASCII.GetString([Text.Encoding]::ASCII.GetBytes($na))
if ($isLossy) {
  $hv = GetValue 'dev' 'QA_NA1'; $hb = [Text.Encoding]::UTF8.GetBytes([string]$hv)
  $onlyAscii = (@($hb | ? { $_ -ge 0x80 }).Count -eq 0)
  Chk "B6 [L9] PS5.1 default OutputEncoding: stored bytes are exactly the ASCII '?' substitution of the value (cp=$CodePage)" ($onlyAscii -and $hv -ceq $naAscii -and $hv.Contains('?') -and $r.M['RC'] -eq '0') "expected=[$(Hex $naAscii)] stored=[$(Hex $hv)] rc=$($r.M['RC'])"
} else {
  Chk "B6 [L9] non-ASCII (e-acute, CJK, emoji) stored EXACTLY [OutputEncoding=$($r0.M['OE']) cp=$CodePage]" $s.Ok "expected=[$(Hex $na)] stored=[$($s.Hex)] rc=$($r.M['RC']) err=$($r.Err)"
}
$bm = 'ab' + [char]0xFEFF + 'cd'
$r = Run-Case ('$bm = ''ab'' + [char]0xFEFF + ''cd''; $bm | ep secrets set QA_BOM1; M RC $LASTEXITCODE')
$s = StoredEq 'QA_BOM1' $bm
if ($isLossy) {
  $hv = GetValue 'dev' 'QA_BOM1'
  Chk 'B7 [L9] U+FEFF in the middle becomes ? in PS5.1 default OutputEncoding (stored exactly ab?cd)' ($hv -ceq 'ab?cd') "stored=[$(Hex $hv)]"
} else {
  Chk 'B7 U+FEFF in the MIDDLE preserved exactly' $s.Ok "expected=[$(Hex $bm)] stored=[$($s.Hex)] err=$($r.Err)"
}
$r = Run-Case ('$bs = [string][char]0xFEFF + ''start''; $bs | ep secrets set QA_BOM2; M RC $LASTEXITCODE')
Write-Host "   INFO leading-BOM piped value stored=[$(Hex (GetValue 'dev' 'QA_BOM2'))]"
foreach ($k in 'QA_SET1','QA_SET1B','QA_NA1','QA_BOM1','QA_BOM2') { $null = Env-Exe "-w dev secrets delete $k --yes" }
$cfg = "$Work\login-$([guid]::NewGuid().ToString('n')).yaml"
$r = Run-Case ('Remove-Item Env:ENVPIN_TOKEN; Remove-Item Env:ENVPIN_SERVER; ep configure --host 127.0.0.1 --port ' + $Port + ' --scheme http --yes | Out-Null; M CRC $LASTEXITCODE; "' + $Token + '" | ep login | Out-Null; M RC $LASTEXITCODE; $x = ep secrets get LOG_LEVEL; M GOT $x; M RC2 $LASTEXITCODE') $null -env @{ ENVPIN_CLIENT_CONFIG = $cfg }
Chk 'B8 piped token | ep login accepted and stored (later call works without ENVPIN_TOKEN)' ($r.M['RC'] -eq '0' -and $r.M['GOT'] -eq 'debug') "rc=$($r.M['RC']) got=$($r.M['GOT']) err=$($r.Err) out=$($r.Out)"
Chk 'B8b login never prints the token' (-not ($r.Out + $r.Err).Contains($Token)) ''
$cfg2 = "$Work\login2-$([guid]::NewGuid().ToString('n')).yaml"
$r = Run-Case ('Remove-Item Env:ENVPIN_TOKEN; Remove-Item Env:ENVPIN_SERVER; ep configure --host 127.0.0.1 --port ' + $Port + ' --scheme http --yes | Out-Null; "epk_notavalidtoken" | ep login; M RC $LASTEXITCODE; M STORED ((Get-Content $env:ENVPIN_CLIENT_CONFIG -Raw) -match ''notavalid'')') $null -env @{ ENVPIN_CLIENT_CONFIG = $cfg2 }
Chk 'B8c piped bad token rejected (rc!=0, nothing stored)' ($r.M['RC'] -ne '0' -and $r.M['STORED'] -eq 'False') "rc=$($r.M['RC']) err=$($r.Err) exists=$(Test-Path $cfg2)"

# ---------- C ----------
$r = Run-Case ('ep security off --yes; M RC0 $LASTEXITCODE; ep load --tag a --tag b; M RC $LASTEXITCODE; ep load --verbose --tag a; M SEC ([Environment]::GetEnvironmentVariable(''ENVPIN_SECURITY''))')
$nm = @($r.Out -split "`r?`n" | ? { $_ -and $_ -notmatch '^M:' })
$allt = $r.Out + $r.Err
$leakAfterOff = $allt -match 'pwned|plain-a|plain-b|expired-value|it''s a|-rf --force|100% \$'
Chk 'C1 load AFTER security off: stdout only markers, no values on stdout/stderr, rc 0' ($nm.Count -eq 0 -and -not $leakAfterOff -and $r.M['RC'] -eq '0' -and $r.M['SEC'] -eq 'off') "nonmarker=$($nm -join '|') err=$($r.Err)"
$r = Run-Case ('ep unload; M RC $LASTEXITCODE; ep secrets unload; M RC2 $LASTEXITCODE; M L ([Environment]::GetEnvironmentVariable(''ENVPIN_LOADED''))')
$nm = @($r.Out -split "`r?`n" | ? { $_ -and $_ -notmatch '^M:' })
Chk 'C2 unload with nothing loaded: exit 0, no stdout noise, no error text' ($r.M['RC'] -eq '0' -and $r.M['RC2'] -eq '0' -and $nm.Count -eq 0 -and $r.Err -notmatch 'rror|panic|Exception') "rc=$($r.M['RC']),$($r.M['RC2']) out=$($nm -join '|') err=$($r.Err)"

$sync = "$Work\sync-$([guid]::NewGuid().ToString('n'))"; New-Item -ItemType Directory $sync | Out-Null
$codeA = 'ep security off --yes; M A_SEC ([Environment]::GetEnvironmentVariable(''ENVPIN_SECURITY'')); New-Item "' + $sync + '\a.ready" -ItemType File | Out-Null; $t=0; while (-not (Test-Path "' + $sync + '\b.done") -and $t -lt 600) { Start-Sleep -Milliseconds 100; $t++ }; M A_SEC2 ([Environment]::GetEnvironmentVariable(''ENVPIN_SECURITY'')); ep secrets get A_ONLY'
$codeB = '$t=0; while (-not (Test-Path "' + $sync + '\a.ready") -and $t -lt 600) { Start-Sleep -Milliseconds 100; $t++ }; M B_SEC ([Environment]::GetEnvironmentVariable(''ENVPIN_SECURITY'')); ep secrets get A_ONLY; ep secrets get AB_PCT; New-Item "' + $sync + '\b.done" -ItemType File | Out-Null'
function Start-Case([string]$code) {
  $f = Join-Path $Work ([guid]::NewGuid().ToString('n') + '.ps1')
  [IO.File]::WriteAllText($f, ($prelude + "`nInvoke-Expression (& ep shell init powershell | Out-String)`n" + $code), (New-Object Text.UTF8Encoding $true))
  $psi = New-Object Diagnostics.ProcessStartInfo; $psi.FileName = $Target + '.exe'; $psi.Arguments = "-NoProfile -ExecutionPolicy Bypass -File `"$f`""
  $psi.UseShellExecute = $false; $psi.RedirectStandardOutput = $true; $psi.RedirectStandardError = $true; $psi.RedirectStandardInput = $true
  $psi.StandardOutputEncoding = [Text.Encoding]::UTF8; $psi.StandardErrorEncoding = [Text.Encoding]::UTF8
  $e = $psi.EnvironmentVariables; $e['PATH'] = "$Bin;" + $e['PATH']
  foreach ($k in 'USERPROFILE','HOME','APPDATA','LOCALAPPDATA') { $e[$k] = "$Work\home" }
  $e['ENVPIN_CLIENT_CONFIG'] = "$Work\no-client.yaml"; $e['ENVPIN_SERVER'] = $base; $e['ENVPIN_TOKEN'] = $Token; $e['ENVPIN_WORKSPACE'] = 'dev'
  foreach ($k in 'ENVPIN_HOOK','ENVPIN_LOADED','ENVPIN_SECURITY') { [void]$e.Remove($k) }
  $p = [Diagnostics.Process]::Start($psi); $p.StandardInput.Close()
  [pscustomobject]@{ P = $p; So = $p.StandardOutput.ReadToEndAsync(); Se = $p.StandardError.ReadToEndAsync() }
}
$ca = Start-Case $codeA; $cb = Start-Case $codeB
if (-not $ca.P.WaitForExit(120000)) { $ca.P.Kill() }; if (-not $cb.P.WaitForExit(120000)) { $cb.P.Kill() }
$oa = $ca.So.Result; $ob = $cb.So.Result
$ma = @{}; foreach ($l in ($oa -split "`r?`n")) { if ($l -match '^M:([^=]*)=(.*)$') { $ma[$Matches[1]] = $Matches[2] } }
$mb = @{}; foreach ($l in ($ob -split "`r?`n")) { if ($l -match '^M:([^=]*)=(.*)$') { $mb[$Matches[1]] = $Matches[2] } }
$bLines = @($ob -split "`r?`n")
Chk 'C3 two shells side by side: A security off; B stays masked (env var empty, values masked); A stays off' ($ma['A_SEC'] -eq 'off' -and $ma['A_SEC2'] -eq 'off' -and $mb['B_SEC'] -eq '' -and ($bLines -contains '********') -and ($ob -notmatch 'plain-a') -and ($oa -match '(?m)^plain-a')) "A=$($ma['A_SEC']),$($ma['A_SEC2']) B=$($mb['B_SEC']) Bout=$ob Aout=$oa"

$r = Run-Case ('Set-StrictMode -Version Latest; ep load --tag a --tag b; M RC $LASTEXITCODE; M HOSTILE (VSha AB_HOSTILE); ep unload; M RC2 $LASTEXITCODE; ep security status; M RC3 $LASTEXITCODE; ep secrets get LOG_LEVEL; ep security off --yes; M RC4 $LASTEXITCODE; ep security on; M RC5 $LASTEXITCODE; M DONE 1')
Chk 'C4 hook survives Set-StrictMode -Version Latest set AFTER init (load/unload/security on/off)' ($r.M['RC'] -eq '0' -and $r.M['RC2'] -eq '0' -and $r.M['RC4'] -eq '0' -and $r.M['RC5'] -eq '0' -and $r.M['HOSTILE'] -eq $exp['AB_HOSTILE'] -and $r.M['DONE'] -eq '1' -and $r.Err -notmatch 'cannot be retrieved|strict|Exception|PropertyNotFound|VariableIsUndefined') "rc=$($r.M['RC']),$($r.M['RC2']),$($r.M['RC4']),$($r.M['RC5']) err=$($r.Err)"
$r = Run-Case ('Set-StrictMode -Version Latest; $ErrorActionPreference = ''Stop''; Invoke-Expression (& ep shell init powershell | Out-String); ep load --tag a --tag b; M RC $LASTEXITCODE; M HOSTILE (VSha AB_HOSTILE); ep unload; M RC2 $LASTEXITCODE; "y" | ep security off; M RC3 $LASTEXITCODE; M SEC ([Environment]::GetEnvironmentVariable(''ENVPIN_SECURITY''))') -NoHook
Chk 'C5 hook defined UNDER Set-StrictMode Latest + ErrorActionPreference=Stop works' ($r.M['RC'] -eq '0' -and $r.M['RC2'] -eq '0' -and $r.M['RC3'] -eq '0' -and $r.M['SEC'] -eq 'off' -and $r.M['HOSTILE'] -eq $exp['AB_HOSTILE']) "rc=$($r.M['RC']),$($r.M['RC2']),$($r.M['RC3']) err=$($r.Err)"
$r = Run-Case ('Set-StrictMode -Version Latest; ep load --tag nosuchtag_zzz; M RC $LASTEXITCODE; ep -w nosuchws_zzz load; M RC2 $LASTEXITCODE; M DONE 1')
Chk 'C6 load failures under StrictMode: script continues, rc set, no strict-mode errors' ($r.M['DONE'] -eq '1' -and $r.M['RC2'] -ne '0' -and $r.Err -notmatch 'PropertyNotFound|VariableIsUndefined|cannot be retrieved') "rc=$($r.M['RC']),$($r.M['RC2']) err=$($r.Err)"

$r = Run-Case ('ep -w nosuchws_zzz load 2>$null; M Q $?; M RC $LASTEXITCODE; ep load --tag a --tag b 2>$null; M Q2 $?; M RC2 $LASTEXITCODE')
Chk 'C8 [L5] after a failed hooked load $? stays True but $LASTEXITCODE is non-zero; after success both fine' ($r.M['Q'] -eq 'True' -and $r.M['RC'] -ne '0' -and $r.M['RC2'] -eq '0' -and $r.M['Q2'] -eq 'True') "q=$($r.M['Q']) rc=$($r.M['RC']) q2=$($r.M['Q2']) rc2=$($r.M['RC2'])"
$r = Run-Case ('ep run --tag a --tag b -- cmd /c "echo %AB_DASHES%"; M R1 $LASTEXITCODE; ep run --tag a --tag b cmd /c "echo %AB_DASHES%"; M R2 $LASTEXITCODE; ep run --tag a -- cmd /c exit 5; M R3 $LASTEXITCODE; ep run --tag a cmd /c exit 6; M R4 $LASTEXITCODE')
Chk 'C9 [D28] run with and without -- works through the hook; exit codes 0/0/5/6; output redacted' ($r.M['R1'] -eq '0' -and $r.M['R2'] -eq '0' -and $r.M['R3'] -eq '5' -and $r.M['R4'] -eq '6' -and ([regex]::Matches($r.Out,'\[REDACTED:AB_DASHES\]').Count -eq 2) -and $r.Out -notmatch '-rf --force') "out=$($r.Out) err=$($r.Err)"
Chk 'C7 no secret value text leaked on any output in this script (outside security off)' (-not ($global:allOutput -match 'pwned|expired-value-zzz|it''s a|plain-b|pv-tok|pv-ld')) ''
Write-Host "RESULT-EXTRA $Target cp=$CodePage oe=$OutEnc : pass=$script:pass fail=$script:fail $($script:fails -join '; ')"
