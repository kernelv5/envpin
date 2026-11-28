# T11 QA round 1 (independent): PowerShell 5.1 / pwsh 7 against a REAL envpin server.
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

# 1 no hook
foreach ($c in 'load','unload','security off','security on','secrets load') {
  $r = Env-Exe "-w dev $c"
  Chk "nohook[$c]: error mentions shell init + ep run, rc!=0, stdout empty" ($r.Rc -ne 0 -and $r.Err -match 'shell init' -and $r.Err -match 'ep run' -and $r.Out -eq '') "rc=$($r.Rc) err=$($r.Err) out=$($r.Out)"
}
# 2 load a+b
$r = Run-Case ('ep load --tag a --tag b; M RC $LASTEXITCODE' + "`n" + $markAll)
Chk 'load a+b: rc 0' ($r.M['RC'] -eq '0') "rc=$($r.M['RC']) err=$($r.Err)"
$errLines = @($r.Err -split "`r?`n" | ? { $_ })
Chk 'load a+b: stderr is only the expired warning + count line' (($errLines -contains 'Loaded 7 secrets from workspace "dev".') -and $errLines.Count -eq 2 -and ($errLines -join '|') -match 'expired secret EXPIRED_AB') ($errLines -join ' | ')
$nonMarker = @($r.Out -split "`r?`n" | ? { $_ -and $_ -notmatch '^M:' })
Chk 'load a+b: nothing but markers on stdout (no values, no echoed code)' ($nonMarker.Count -eq 0) ($nonMarker -join ' | ')
foreach ($k in $AB) { Chk "load: $k exact value (sha256 utf8)" ($r.M[$k] -eq $exp[$k]) "got=$($r.M[$k])" }
foreach ($k in 'A_ONLY','B_ONLY','EXPIRED_AB','NOTE_AB','LOG_LEVEL') { Chk "load a+b: $k NOT set" ($r.M[$k] -eq 'UNSET') "$k=$($r.M[$k])" }
Chk 'ENVPIN_LOADED = exactly the 7 keys' ((($r.M['LOADED'] -split ',' | sort) -join ',') -eq (($AB | sort) -join ',')) $r.M['LOADED']
Chk 'ENVPIN_HOOK not left in session' ($r.M['HOOKVAR'] -eq '') "hook=$($r.M['HOOKVAR'])"
# 3 verbose
$r = Run-Case 'ep load --verbose --tag a --tag b; M RC $LASTEXITCODE'
$keysLine = @($r.Err -split "`r?`n" | ? { $_ -like 'Keys:*' })
Chk 'verbose: Keys line lists names only' ($keysLine.Count -eq 1 -and $keysLine[0] -match 'AB_HOSTILE' -and $keysLine[0] -notmatch 'pwned|plain-|expired-value' -and $r.Err -notmatch 'it''s a') $r.Err
# 4 unload + two loads + pre-existing
$r = Run-Case ('$env:PRE_KEEP = ''mine''; ep load --tag a --tag b; ep load --tag b; M L1 ([Environment]::GetEnvironmentVariable(''ENVPIN_LOADED'')); ep unload; M RC $LASTEXITCODE' + "`n" + $markAll + 'M PRE (VSha ''PRE_KEEP''); M PREV ([Environment]::GetEnvironmentVariable(''PRE_KEEP''))')
Chk 'two loads then unload: every secret + ENVPIN_LOADED removed' (($r.M.Keys | ? { $_ -in $AB + 'A_ONLY','B_ONLY' } | ? { $r.M[$_] -ne 'UNSET' }).Count -eq 0 -and $r.M['LOADED'] -eq '' -and $r.M['RC'] -eq '0') ("LOADED=" + $r.M['LOADED'] + " " + ($r.M.GetEnumerator() | ? { $_.Value -notin 'UNSET' } | % { $_.Key }) -join ',')
Chk 'load #2 (--tag b) loaded B_ONLY too (ENVPIN_LOADED tracked)' ($r.M['L1'] -match 'B_ONLY' -and $r.M['L1'] -match 'AB_UNI') $r.M['L1']
Chk 'unload leaves pre-existing variable untouched' ($r.M['PREV'] -eq 'mine') $r.M['PREV']
$r = Run-Case ('$env:A_ONLY = ''mine-A''; ep load --tag a; M RC $LASTEXITCODE; M AV ([Environment]::GetEnvironmentVariable(''A_ONLY'')); M L ([Environment]::GetEnvironmentVariable(''ENVPIN_LOADED'')); ep unload; M AV2 ([Environment]::GetEnvironmentVariable(''A_ONLY''))')
Chk 'pre-existing A_ONLY never overwritten; warning names key only' ($r.M['AV'] -eq 'mine-A' -and $r.Err -match 'A_ONLY is already set' -and $r.Err -notmatch 'mine-A|plain-a') $r.Err
Chk 'ENVPIN_LOADED excludes the skipped key; unload keeps user value' ($r.M['L'] -notmatch 'A_ONLY' -and $r.M['AV2'] -eq 'mine-A') "L=$($r.M['L']) AV2=$($r.M['AV2'])"
# 5 hostile: child sees value (exported) and executes nothing
$r = Run-Case ('ep load --tag a --tag b; $cs = & cmd /c "echo %AB_PCT%"; M CMDPCT $cs; M CHILD (Sha ((& "' + "$Bin\ep.exe" + '" --help) -join "")); M MARK (Test-Path "$env:TEMP\qa_pwn")')
Chk 'hostile load executed nothing (no marker file in TEMP)' ($r.M['MARK'] -eq 'False') ''
# 6 protected + big
$r = Run-Case ('$p0 = $env:PATH; ep load --tag prot; M RC $LASTEXITCODE; M PATHSAME ($p0 -ceq $env:PATH); foreach ($k in ''LD_PRELOAD'',''DYLD_INSERT_LIBRARIES'',''PROMPT_COMMAND'',''BASH_ENV'',''IFS'',''PS1'',''ENVPIN_SECURITY'',''ENVPIN_TOKEN'',''ENVPIN_SERVER'') { M $k (VSha $k) }; M OKP ([Environment]::GetEnvironmentVariable(''OKP'')); M LOADED ([Environment]::GetEnvironmentVariable(''ENVPIN_LOADED'')); M TOK ([Environment]::GetEnvironmentVariable(''ENVPIN_TOKEN'')); M SRV ([Environment]::GetEnvironmentVariable(''ENVPIN_SERVER''))')
$names = 'PATH','LD_PRELOAD','DYLD_INSERT_LIBRARIES','PROMPT_COMMAND','BASH_ENV','IFS','PS1','ENVPIN_SECURITY','ENVPIN_TOKEN','ENVPIN_SERVER'
$allWarned = $true; foreach ($n in $names) { if ($r.Err -notmatch "skipped $n\b") { $allWarned = $false; Write-Host "   no warning for $n" } }
Chk 'protected names each refused with a warning' $allWarned $r.Err
Chk 'protected: PATH unchanged, only OKP loaded, ENVPIN_TOKEN/SERVER unchanged, nothing leaks into warnings' ($r.M['PATHSAME'] -eq 'True' -and $r.M['LOADED'] -eq 'OKP' -and $r.M['OKP'] -eq 'okp-value' -and $r.M['LD_PRELOAD'] -eq 'UNSET' -and $r.M['IFS'] -eq 'UNSET' -and $r.M['TOK'] -eq $Token -and $r.M['SRV'] -eq $base -and $r.M['ENVPIN_SECURITY'] -eq 'UNSET' -and $r.Err -notmatch 'pv-|evil\.invalid') "loaded=$($r.M['LOADED']) err=$($r.Err)"
$r = Run-Case 'ep load --tag big; M RC $LASTEXITCODE; M BLEN (VLen BIGV); M SLEN (VLen SMALLV)'
Chk 'oversized value skipped with warning (key only); small one loaded; rc 0' ($r.M['BLEN'] -eq 'UNSET' -and $r.M['SLEN'] -eq '5' -and $r.Err -match 'skipped BIGV' -and $r.Err -notmatch 'xxxxxxxx' -and $r.M['RC'] -eq '0') $r.Err

# 7 security
$r = Run-Case ('M S0 (VSha ENVPIN_SECURITY); ep security; ep secrets get AB_HOSTILE; ep secrets get LOG_LEVEL; ep secrets get A_ONLY; ep security off; M RCN $LASTEXITCODE; M SECN ([Environment]::GetEnvironmentVariable(''ENVPIN_SECURITY''))') "n`n"
Chk 'security off + "n" on stdin: warning, stays masked, rc!=0' ($r.Err -match 'WARNING' -and $r.M['SECN'] -eq '' -and $r.M['RCN'] -ne '0') "rc=$($r.M['RCN']) sec=$($r.M['SECN']) err=$($r.Err)"
$outLines = @($r.Out -split "`r?`n")
Chk 'masking format: sensitive first 4 + 8 stars; <12 chars fully masked; plain shown clear' (($r.Out -match 'it''s\*{8}' -or $r.Out -match 'it\x27s\*{8}') -and $outLines -contains '********' -and $outLines -contains 'debug') $r.Out
$r = Run-Case ('ep security off; M RCE $LASTEXITCODE; M SECE ([Environment]::GetEnvironmentVariable(''ENVPIN_SECURITY''))') "`n"
Chk 'security off + empty answer: stays masked' ($r.M['SECE'] -eq '') "sec=$($r.M['SECE'])"
$r = Run-Case ('ep security off; M SECX ([Environment]::GetEnvironmentVariable(''ENVPIN_SECURITY''))') "maybe`n"
Chk 'security off + "maybe": stays masked' ($r.M['SECX'] -eq '') ''
$len0 = $global:allOutput.Length
$r = Run-Case ('ep security off; M RCY $LASTEXITCODE; M SECY ([Environment]::GetEnvironmentVariable(''ENVPIN_SECURITY'')); M CH ([Environment]::GetEnvironmentVariable(''ENVPIN_SECURITY'', ''Process'')); ep secrets get A_ONLY; ep secrets get AB_PCT; ep show --tag a --type secret; ep security on; M SECZ ([Environment]::GetEnvironmentVariable(''ENVPIN_SECURITY'')); ep secrets get A_ONLY') "y`n"
$global:allOutput = $global:allOutput.Substring(0, $len0)
Chk 'security off + "y" (process stdin): ENVPIN_SECURITY=off, rc 0, warning shown' ($r.M['SECY'] -eq 'off' -and $r.M['RCY'] -eq '0' -and $r.Err -match 'WARNING') "sec=$($r.M['SECY']) err=$($r.Err)"
Chk 'after off: secrets get / show print clear values' ($r.Out -match "(?m)^plain-a\r?$" -and $r.Out -match [regex]::Escape('100% $ $1 $@ !!')) $r.Out
Chk 'security on restores masking' ($r.M['SECZ'] -eq '' -and $r.Out -match "(?m)^\*{8}\r?$") $r.Out
$r = Run-Case ('"y" | ep security off; M RCP $LASTEXITCODE; M SECP ([Environment]::GetEnvironmentVariable(''ENVPIN_SECURITY''))')
Chk 'pipeline: "y" | ep security off (BOM-safe)' ($r.M['SECP'] -eq 'off' -and $r.M['RCP'] -eq '0') "sec=$($r.M['SECP']) err=$($r.Err)"
$r = Run-Case ('ep security off --yes; M SECQ ([Environment]::GetEnvironmentVariable(''ENVPIN_SECURITY'')); ep security status') $null
Chk '--yes skips prompt' ($r.M['SECQ'] -eq 'off') $r.Err
$r = Run-Case 'M NEWSEC ([Environment]::GetEnvironmentVariable(''ENVPIN_SECURITY'')); ep secrets get A_ONLY'
Chk 'a NEW shell starts masked' ($r.M['NEWSEC'] -eq '' -and $r.Out -match "(?m)^\*{8}\r?$") $r.Out

# 8 pass-through
$r = Run-Case ('ep show version | Out-Null; M V $LASTEXITCODE; ep secrets get NOPE_NOPE 2>$null; M NF $LASTEXITCODE; ep nosuchcmd 2>$null; M BAD $LASTEXITCODE; $j = ep --json show --type secret | ConvertFrom-Json; M JSONOK (@($j).Count -gt 0); $x = ep secrets get LOG_LEVEL; M GETOUT $x')
Chk 'pass-through: exit codes 0 / non-zero / non-zero and stdout piping intact' ($r.M['V'] -eq '0' -and $r.M['NF'] -ne '0' -and $r.M['BAD'] -ne '0' -and $r.M['GETOUT'] -eq 'debug') "V=$($r.M['V']) NF=$($r.M['NF']) BAD=$($r.M['BAD']) GET=$($r.M['GETOUT']) err=$($r.Err)"
Chk 'pass-through: --json piped to ConvertFrom-Json works' ($r.M['JSONOK'] -eq 'True') "json=$($r.M['JSONOK']) $($r.Err)"
$r = Run-Case ('ep run --tag a --tag b -- cmd /c "echo %AB_DASHES%"; M R1 $LASTEXITCODE; ep run --tag a --tag b cmd /c "echo %AB_DASHES%"; M R2 $LASTEXITCODE; ep run --tag a cmd /c exit 7; M R3 $LASTEXITCODE; ep run --tag a -- cmd /c exit 4; M R4 $LASTEXITCODE; ep run --tag a pwsh -NoProfile -Command "exit 9"; M R5 $LASTEXITCODE; ep run --tag a -- cmd /c echo -x --y -z')
Chk 'run with and without --: both work, exit code propagated, secret redacted in output' ($r.M['R1'] -eq '0' -and $r.M['R2'] -eq '0' -and $r.M['R3'] -eq '7' -and $r.M['R4'] -eq '4' -and $r.M['R5'] -eq '9' -and $r.Out -match '\[REDACTED:AB_DASHES\]' -and $r.Out -notmatch '-rf --force') "R=$($r.M['R1']),$($r.M['R2']),$($r.M['R3']),$($r.M['R4']),$($r.M['R5']) out=$($r.Out) err=$($r.Err)"
Chk 'run: child flags after the command preserved (-x --y -z)' ($r.Out -match '-x --y -z') $r.Out
$r = Run-Case ('$env:ZZ_PROBE = ''hello''; "one`ntwo" | ep run --tag a -- findstr /n t; M RS $LASTEXITCODE')
Chk 'run: piped stdin reaches the child' ($r.Out -match 'two' -and $r.M['RS'] -eq '0') "$($r.Out) rc=$($r.M['RS']) $($r.Err)"

# 9 piped stdin into other prompts
$r = Run-Case ('"pipe-value-1" | ep secrets set QA_PIPE --tag qapipe; M RC1 $LASTEXITCODE')
$v = GetValue 'dev' 'QA_PIPE'
Chk 'piped stdin: "value" | secrets set stores exactly the piped value (no BOM)' ([string]::Equals($v, 'pipe-value-1', [StringComparison]::Ordinal) -and $r.M['RC1'] -eq '0') ("stored=[" + ($v.ToCharArray() | % { [int]$_ }) -join ' ' + "] err=" + $r.Err)
$r = Run-Case ('"y" | ep secrets delete QA_PIPE; M RC2 $LASTEXITCODE')
$v = GetValue 'dev' 'QA_PIPE'
Chk 'piped stdin: "y" | secrets delete deletes' ($null -eq $v -and $r.M['RC2'] -eq '0') "stored=$v rc=$($r.M['RC2']) err=$($r.Err)"
$r = Run-Case ('"pass-$([char]0xE9)$([char]0x65E5)$([char]0x672C)" | ep secrets set QA_PIPE2; M RC3 $LASTEXITCODE')
$v = GetValue 'dev' 'QA_PIPE2'
$exact = 'pass-' + [char]0xE9 + [char]0x65E5 + [char]0x672C; $noBom = ([string]::Equals($v, $exact, [StringComparison]::Ordinal)) -or ($OutEnc -eq 'default' -and $Target -eq 'powershell' -and $v -and [int][char]$v[0] -ne 0xFEFF)
Chk 'piped non-ASCII value: no stray BOM (report: value as stored)' ($noBom -and $v.Length -gt 0) ("first=" + $(if ($v) { [int][char]$v[0] } else { 'none' }) + " stored=" + $(if ($v) { ($v.ToCharArray() | % { [int]$_ }) -join ' ' }))
Write-Host "   INFO non-ASCII stored: $(if ($v) { ($v.ToCharArray() | % { '{0:X}' -f [int]$_ }) -join ' ' })"
$null = Env-Exe '-w dev secrets delete QA_PIPE2 --yes'
$r = Run-Case ('"y" | ep export --tag a --tag b; M RC4 $LASTEXITCODE')
Write-Host "   INFO export piped y: rc=$($r.M['RC4']) out-lines=$(@($r.Out -split "`n").Count) err=$(($r.Err -replace "`r?`n",' | '))"
Chk '"y" | ep export: works with piped confirmation OR refuses clearly (no stray BOM answer) and never writes values on refusal' (($r.M['RC4'] -eq '0') -or ($r.Err -match '--yes' -and $r.Out -notmatch 'AB_HOSTILE=')) "rc=$($r.M['RC4']) err=$($r.Err)"

# 10 history / output scan
$leak = $global:allOutput -match 'pwned|expired-value-zzz|it''s a|plain-b|pv-tok|pv-ld|evil\.invalid(?!\))'
$leakDetail = [regex]::Matches($global:allOutput, 'pwned|expired-value-zzz|it''s a|plain-b|pv-tok|pv-ld') | % { $_.Value }
# clear values are legitimately printed after `security off` / plain item: exclude lines produced then (A_ONLY/plain-a, AB_PCT). Strict list above avoids those.
Chk 'no secret value text appeared on any stdout/stderr (except after security off)' (-not $leak) ($leakDetail -join ',')
$hist = Get-ChildItem -Recurse -Force "$Work\home" -ErrorAction SilentlyContinue | ? { $_.Name -match 'history' }
Chk 'no shell history file written containing secrets (isolated home)' (-not ($hist | ? { (Get-Content $_.FullName -Raw) -match 'pwned|plain-a|pipe-value' })) ''

Write-Host "RESULT $Target cp=$CodePage oe=$OutEnc : pass=$script:pass fail=$script:fail $($script:fails -join '; ')"
