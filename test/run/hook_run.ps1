# QA (D28): `ep run` through the PowerShell hook function, with and without "--".
# Run INSIDE the shell under test (powershell.exe or pwsh.exe) with PATH containing a dir that has ep.exe,
# ENVPIN_* set, ENVPIN_TOKEN = run-only token. Param: -Hook 1|0 (load the shell hook or call the program directly).
param([int]$Hook = 1, [string]$Dir)
$ErrorActionPreference = 'Continue'
$fail = 0
function Check($name, $ok) { if ($ok) { "PASS [$($PSVersionTable.PSVersion) hook=$Hook] $name" } else { "FAIL [$($PSVersionTable.PSVersion) hook=$Hook] $name"; $script:fail++ } }
if ($Hook -eq 1) {
  Invoke-Expression (& ep shell init powershell | Out-String)
  Check 'envpin resolves to the hook function' ((Get-Command ep).CommandType -eq 'Function')
} else {
  Check 'envpin resolves to the program (no hook)' ((Get-Command ep).CommandType -eq 'Application')
}
$pw7 = (Get-Command pwsh -ErrorAction SilentlyContinue).Source
Set-Content "$Dir\argv.ps1" 'foreach ($a in $args) { "ARG[$a]" }'

$o = (ep run --tag a -- cmd /c 'echo X=%SEC_A%' 2>$null | Out-String)
Check 'with --: cmd /c echo %SEC_A% redacted' ($o -match 'X=\[REDACTED:SEC_A\]' -and $LASTEXITCODE -eq 0)
$o = (ep run --tag a cmd /c 'echo X=%SEC_A%' 2>$null | Out-String)
Check 'without --: cmd /c echo %SEC_A% redacted' ($o -match 'X=\[REDACTED:SEC_A\]' -and $LASTEXITCODE -eq 0)
if ($pw7) {
  $o = (ep run --tag a -- $pw7 -NoProfile -Command '$env:SEC_A' 2>$null | Out-String)
  Check 'with --: pwsh child prints $env:SEC_A -> redacted' ($o -match '\[REDACTED:SEC_A\]' -and $o -notmatch 'alphaSecretValue111')
  $o = (ep run --tag a $pw7 -NoProfile -Command '$env:SEC_A' 2>$null | Out-String)
  Check 'without --: pwsh child prints $env:SEC_A -> redacted' ($o -match '\[REDACTED:SEC_A\]' -and $o -notmatch 'alphaSecretValue111')
}
$o = (ep run --tag a -- powershell -NoProfile -Command '$env:SEC_A' 2>$null | Out-String)
Check 'with --: powershell 5.1 child -> redacted' ($o -match '\[REDACTED:SEC_A\]' -and $o -notmatch 'alphaSecretValue111')
# tags: --tag a --tag b must give only SEC_AB, with or without --
$o = (ep run --tag a --tag b -- cmd /c set 2>$null | Select-String '^SEC_' | % { ($_.Line -split '=')[0] }) -join ','
Check 'with --: --tag a --tag b -> SEC_AB only' ($o -eq 'SEC_AB')
$o = (ep run --tag a --tag b cmd /c set 2>$null | Select-String '^SEC_' | % { ($_.Line -split '=')[0] }) -join ','
Check 'without --: --tag a --tag b -> SEC_AB only' ($o -eq 'SEC_AB')
# exit codes
foreach ($c in 0, 1, 42) {
  ep run --tag a -- cmd /c "exit $c" 2>$null; Check "with --: exit $c" ($LASTEXITCODE -eq $c)
  ep run --tag a cmd /c "exit $c" 2>$null; Check "without --: exit $c" ($LASTEXITCODE -eq $c)
}
ep run --tag a -- nosuchcmd_xyz 2>$null; Check 'not found -> 127' ($LASTEXITCODE -eq 127)
# argv reaches the child unchanged (flags after the command)
$o = @(ep run --tag a -- powershell -NoProfile -ExecutionPolicy Bypass -File "$Dir\argv.ps1" --watch -x 'a b' --tag zz 2>$null) -join '|'
Check "with --: child argv intact ($o)" ($o -eq 'ARG[--watch]|ARG[-x]|ARG[a b]|ARG[--tag]|ARG[zz]')
$o = @(ep run --tag a powershell -NoProfile -ExecutionPolicy Bypass -File "$Dir\argv.ps1" --watch -x 'a b' --tag zz 2>$null) -join '|'
Check "without --: child argv intact ($o)" ($o -eq 'ARG[--watch]|ARG[-x]|ARG[a b]|ARG[--tag]|ARG[zz]')
$o = @(ep run --tag a -- powershell -NoProfile -ExecutionPolicy Bypass -File "$Dir\argv.ps1" one -- two 2>$null) -join '|'
"INFO [$($PSVersionTable.PSVersion) hook=$Hook] later '--' in the command's args: child saw $o"
# usage
$m = (ep run --tag a 2>&1 | Out-String); Check 'no command -> "no command given", rc != 0' ($m -match 'no command given' -and $LASTEXITCODE -ne 0)
# stdin
$o = ('piped' | ep run --tag a -- cmd /c 'findstr /n .' 2>$null); Check 'stdin passthrough' ("$o" -match '1:piped')
# parent shell unchanged
Check 'parent shell has no SEC_A after runs' (-not $env:SEC_A)
if ($Hook -eq 1) {   # the function still hooks load/unload
  $savedTok = $env:ENVPIN_TOKEN; if ($env:QA_LOAD_TOKEN) { $env:ENVPIN_TOKEN = $env:QA_LOAD_TOKEN }   # run-only tokens cannot load (D10)
  ep load --tag a 2>$null
  Check 'hook: load still sets SEC_A in the shell' ([bool]$env:SEC_A)
  ep unload 2>$null
  Check 'hook: unload removes it' (-not $env:SEC_A)
  $env:ENVPIN_TOKEN = $savedTok
}
"failures=$fail"
