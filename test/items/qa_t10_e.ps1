# QA T10 round-2 part E: ESC handling (pipe vs real console), exact bytes via pipe, copy generations/marker,
# default-Notepad path (non-TTY error, and interactive path with a fake "notepad" stub on PATH).
param([Parameter(Mandatory)][string]$Exe, [int]$Port = 17764)
. "$PSScriptRoot\qa_t10_lib.ps1"
. "$PSScriptRoot\qa_t10_console.ps1"
Start-QA $Exe $Port
$env:LOCALAPPDATA = "$tmp\home\Local"; New-Item -ItemType Directory -Force $env:LOCALAPPDATA | Out-Null
function ReadT($p) { $x = $null; if (Test-Path $p) { $x = Get-Content $p -Raw }; if ($null -eq $x) { "" } else { ([string]$x).Trim() } }
function MyHelpers { @(Get-CimInstance Win32_Process | ? { $_.Name -eq (Split-Path $Exe -Leaf) -and $_.CommandLine -match '__clipboard-clear' }) }
try {
  $E = [string][char]27; $ER = [regex]::Escape($E)
  $vEsc = "$E[2Jabcdefghijklmn"; $vEsc2 = "plainprefix-$E[31mred$E[0m-tail-tail"; $vPlain = "visible$E[31mRED$E[0m$E[2Jend"
  $null = EnvCli @("secrets","set","H_ESC",$vEsc); $null = EnvCli @("secrets","set","H_ESC2",$vEsc2)
  $null = EnvCli @("secrets","set","H_PLAIN",$vPlain,"--plain")
  $off = @{ ENVPIN_SECURITY = "off" }
  # ---------- pipe (non-TTY) ----------
  foreach ($sec in @($null, "off")) {
    $ee = @{}; if ($sec) { $ee = $off }
    $r = EnvCli @("show") $null $ee; Check "show sec=${sec}: no raw ESC" ($r.Out -notmatch $ER) ($r.Out -replace $ER,'<ESC>')
    Check "show sec=${sec}: ESC visible as \x1b" ($r.Out -match [regex]::Escape('\x1b'))
    $r = EnvCli @("secrets","history","H_ESC") $null $ee; Check "history H_ESC sec=${sec}: no raw ESC" ($r.Out -notmatch $ER) ($r.Out -replace $ER,'<ESC>')
    $r = EnvCli @("secrets","history","H_PLAIN") $null $ee; Check "history H_PLAIN sec=${sec}: no raw ESC" ($r.Out -notmatch $ER) ($r.Out -replace $ER,'<ESC>')
    $r = EnvCli @("show","--search","H_") $null $ee; Check "show --search sec=${sec} no raw ESC" ($r.Out -notmatch $ER)
  }
  $r = EnvCli @("secrets","get","H_ESC"); Check "get masked (sensitive, security on) piped: sanitized, no raw ESC" ($r.Out -notmatch $ER -and $r.Out -match '\\x1b') ($r.Out -replace $ER,'<ESC>')
  $r = EnvCli @("secrets","get","H_ESC2"); Check "get masked H_ESC2 piped: no raw ESC" ($r.Out -notmatch $ER)
  $r = EnvCli @("secrets","get","H_ESC") $null $off; Check "get security off piped: exact bytes" ($r.Out -ceq "$vEsc`n") ("[" + ($r.Out -replace $ER,'<ESC>') + "]")
  $r = EnvCli @("secrets","get","H_ESC2") $null $off; Check "get security off piped H_ESC2: exact bytes" ($r.Out -ceq "$vEsc2`n")
  $r = EnvCli @("secrets","get","H_PLAIN"); Check "get plain item (security on) piped: exact bytes" ($r.Out -ceq "$vPlain`n") ("[" + ($r.Out -replace $ER,'<ESC>') + "]")
  foreach ($c in @(@("secrets","get","H_ESC"),@("secrets","get","H_PLAIN"))) {
    foreach ($ee in @(@{}, $off)) {
      $r = EnvCli ($c + "--json") $null $ee; $j = $r.Out | ConvertFrom-Json
      Check ("get --json exact/valid: " + $c[2] + " sec=" + $ee.ENVPIN_SECURITY) ($r.Out -notmatch $ER -and ($j.value -ceq $vPlain -or $j.value -ceq $vEsc -or $j.masked)) $r.Out
    }
  }
  $j = (EnvCli @("secrets","get","H_ESC","--json") $null $off).Out | ConvertFrom-Json; Check "get --json security off: exact value" ($j.value -ceq $vEsc)
  $j = (EnvCli @("secrets","get","H_PLAIN","--json")).Out | ConvertFrom-Json; Check "get --json plain: exact value" ($j.value -ceq $vPlain)
  $j = (EnvCli @("show","--json") $null $off).Out | ConvertFrom-Json; Check "show --json sec off: exact value" (($j.items | ? key -eq "H_ESC").value -ceq $vEsc)
  $j = (EnvCli @("secrets","history","H_ESC","--json") $null $off).Out | ConvertFrom-Json; Check "history --json sec off: exact value" ($j.versions[0].value -ceq $vEsc)
  # $(...) emulation: capture via pwsh/cmd? use PowerShell native capture of stdout (a pipe)
  $env:ENVPIN_SECURITY = "off"; $cap = & $Exe secrets get H_ESC2; Remove-Item Env:ENVPIN_SECURITY
  Check "PowerShell capture of ep secrets get K gets exact bytes incl ESC" ($cap -ceq $vEsc2) ("[" + ($cap -replace $ER,'<ESC>') + "]")

  # ---------- real console (TTY) ----------
  $pc = Start-InConsole "`"$Exe`" secrets get H_PLAIN" 4; Start-Sleep 2; $scr = [QaCon]::Screen($pc.Id)
  "---- console: get H_PLAIN (security on) ----`n$scr"
  Check "TTY get plain: sanitized (literal \x1b visible, not interpreted)" ($scr -match [regex]::Escape('visible\x1b[31mRED\x1b[0m\x1b[2Jend')) $scr
  $pc.WaitForExit(15000) | Out-Null
  $env:ENVPIN_SECURITY = "off"
  $pc = Start-InConsole "`"$Exe`" secrets get H_ESC2" 4; Start-Sleep 2; $scr = [QaCon]::Screen($pc.Id)
  "---- console: get H_ESC2 (security off) ----`n$scr"
  Check "TTY get clear sensitive (sec off): sanitized" ($scr -match [regex]::Escape('plainprefix-\x1b[31mred\x1b[0m-tail-tail')) $scr
  $pc.WaitForExit(15000) | Out-Null
  $pc = Start-InConsole "`"$Exe`" show" 4; Start-Sleep 2; $scr = [QaCon]::Screen($pc.Id); "---- console: show (sec off) ----`n$scr"
  Check "TTY show (sec off): sanitized" ($scr -match [regex]::Escape('\x1b[31mRED'))
  $pc.WaitForExit(15000) | Out-Null
  Remove-Item Env:ENVPIN_SECURITY
  $pc = Start-InConsole "`"$Exe`" secrets get H_ESC" 4; Start-Sleep 2; $scr = [QaCon]::Screen($pc.Id); "---- console: get H_ESC masked ----`n$scr"
  Check "TTY get masked: sanitized, shows \x1b[2J literally" ($scr -match [regex]::Escape('\x1b[2J') -and $scr -match '\*{8}') $scr
  $pc.WaitForExit(15000) | Out-Null
  # control: confirm the console helper really sees interpreted output (raw ESC[2J clears the screen)
  $pc = Start-InConsole "echo before& echo ${E}[2Jafter" 4; Start-Sleep 2; $scr = [QaCon]::Screen($pc.Id)
  "  harness control (info only; hidden conhost may not interpret VT): screen cleared by raw ESC[2J = $($scr -notmatch 'before')"
  $pc.WaitForExit(15000) | Out-Null

  # ---------- copy generations / marker ----------
  while (@(MyHelpers).Count -gt 0) { Start-Sleep 2 }
  $SECRET = "CLIPSECRET-s3cret-Value-12345"
  $null = EnvCli @("secrets","set","CLIP_KEY",$SECRET); $null = EnvCli @("secrets","set","CLIP_OTHER","other-secret-value-999")
  $marker = "$env:LOCALAPPDATA\envpin\clipboard-gen"
  Check "no marker before first copy" (-not (Test-Path $marker))
  Set-Clipboard "x"
  $t0 = Get-Date; $r = EnvCli @("copy","CLIP_KEY"); Check "copy 1" ($r.Code -eq 0) $r.Err
  Check "marker exists in UserCacheDir\envpin" (Test-Path $marker) $marker
  $m1 = ReadT $marker; "  marker1: [$m1]"
  Check "marker is a 32-hex nonce, no value" ($m1 -match '^[0-9a-f]{32}$' -and $m1 -notmatch 'CLIPSECRET')
  Check "marker file contains no secret bytes" (-not ((Get-Content $marker -Raw) -match 'CLIPSECRET|s3cret'))
  $acl = (icacls $marker) -join " "; "  marker ACL: $acl"
  Check "marker owner-only (no Users/Everyone/Authenticated)" ($acl -notmatch 'BUILTIN\\Users|Everyone|Authenticated Users')
  $dirAcl = (icacls (Split-Path $marker)) -join " "; "  marker dir ACL: $dirAcl"
  $h = @(MyHelpers); Check "helper started with --nonce = marker nonce, no value" (@($h).Count -ge 1 -and $h[0].CommandLine -match "--nonce $m1" -and $h[0].CommandLine -notmatch 'CLIPSECRET'); "  helper: $($h[0].CommandLine)"
  $r = EnvCli @("copy","NOPE_KEY"); Check "failed copy does not change the marker" ((ReadT $marker) -eq $m1)
  Start-Sleep 12
  $r = EnvCli @("copy","CLIP_KEY"); $t1 = Get-Date; $m2 = ReadT $marker; Check "second copy rotates nonce" ($m2 -match '^[0-9a-f]{32}$' -and $m2 -ne $m1) "$m1 -> $m2"
  while (((Get-Date) - $t0).TotalSeconds -lt 23) { Start-Sleep -Milliseconds 200 }
  $c = Get-Clipboard -Raw
  Check "second copy: not cleared by the first helper (at 11s after 2nd copy)" ($c -match 'CLIPSECRET') "clipboard=[$c] (shared clipboard may have been changed by another app)"
  while (((Get-Date) - $t1).TotalSeconds -lt 19) { Start-Sleep -Milliseconds 200 }
  Check "second copy: still set at 19s after 2nd copy" ((Get-Clipboard -Raw) -match 'CLIPSECRET') "clipboard=[$(Get-Clipboard -Raw)]"
  while (((Get-Date) - $t1).TotalSeconds -lt 24) { Start-Sleep -Milliseconds 200 }
  Check "second copy: cleared ~20s after 2nd copy" ([string]::IsNullOrEmpty((Get-Clipboard -Raw))) "clipboard=[$(Get-Clipboard -Raw)]"
  Start-Sleep 1; Check "helpers exited" ((MyHelpers).Count -eq 0)
  Check "marker still contains no value" ((ReadT $marker) -notmatch 'CLIPSECRET')
  # a different value copied meanwhile is still not cleared
  $r = EnvCli @("copy","CLIP_KEY"); Start-Sleep 3; Set-Clipboard "user-copied-something-else"; Start-Sleep 20
  Check "newer foreign clipboard content not cleared" ((Get-Clipboard -Raw).Trim() -ceq "user-copied-something-else")
  # copy A then copy B(other value): A's helper must not clear B early nor after
  $r = EnvCli @("copy","CLIP_KEY"); Start-Sleep 5; $r = EnvCli @("copy","CLIP_OTHER"); $tb = Get-Date
  while (((Get-Date) - $tb).TotalSeconds -lt 18) { Start-Sleep -Milliseconds 200 }
  Check "copy A then B: B still on clipboard at 18s" ((Get-Clipboard -Raw) -match 'other-secret-value-999')
  while (((Get-Date) - $tb).TotalSeconds -lt 23) { Start-Sleep -Milliseconds 200 }
  Check "copy A then B: B cleared after its 20s" ([string]::IsNullOrEmpty((Get-Clipboard -Raw)))
  # marker unwritable (read-only dir): copy still works, falls back
  Remove-Item (Split-Path $marker) -Recurse -Force; New-Item -ItemType File (Split-Path $marker) | Out-Null  # a FILE where the dir should be
  $r = EnvCli @("copy","CLIP_KEY"); Check "copy works when marker cannot be written (fallback)" ($r.Code -eq 0 -and (Get-Clipboard -Raw) -match 'CLIPSECRET') "$($r.Out)$($r.Err)"; "  out: $($r.Out.Trim()) err: $($r.Err.Trim())"
  Start-Sleep 23; Check "fallback: still cleared by hash after 20s" ([string]::IsNullOrEmpty((Get-Clipboard -Raw)))
  Remove-Item (Split-Path $marker) -Force -ea 0

  # ---------- default Notepad ----------
  $w = "$tmp\work"; $fb = "$w\fakebin"; $log = "$w\log"; New-Item -ItemType Directory -Force $fb, $log | Out-Null
  $nt = "$tmp\clitemp"; New-Item -ItemType Directory -Force $nt | Out-Null
  # non-TTY stdin, no EDITOR/VISUAL -> clear error, nothing created
  $r = EnvCli @("notes","add","NPNonTty") "" @{ EDITOR = $null; VISUAL = $null; TEMP = $nt; TMP = $nt }
  Check "Notepad default + non-TTY stdin: clear error mentioning EDITOR" ($r.Code -ne 0 -and $r.Err -match 'EDITOR') "$($r.Out)$($r.Err)"; "  nontty: $($r.Err.Trim())"
  Check "non-TTY Notepad error: no temp file, nothing saved" ((Get-ChildItem $nt -Force | Measure-Object).Count -eq 0 -and (EnvCli @("secrets","get","NPNonTty")).Code -ne 0)
  $r = EnvCli @("notes","edit","H_ESC") "" @{ EDITOR = $null; VISUAL = $null }; Check "edit with Notepad default + non-TTY: error" ($r.Code -ne 0); "  edit nontty: $($r.Err.Trim())"
  $r = EnvCli @("notes","add","NPNonTty2") "" @{ EDITOR = "cmd /c exit 0"; VISUAL = $null; TEMP = $nt; TMP = $nt }; "  EDITOR set + non-TTY stdin still runs editor path (no Notepad error): code=$($r.Code) $($r.Err.Trim())"
  Check "EDITOR set + non-TTY does not trigger Notepad error" ($r.Err -notmatch 'Notepad returns')
  # interactive: fake notepad.cmd (returns immediately like the Win11 stub) first on PATH; stdin is a real console
  @"
@echo off
echo %~1> "$log\path.txt"
exit /b 0
"@ | Set-Content -Encoding ASCII "$fb\notepad.cmd"
  $oldPath = $env:Path; $env:Path = "$fb;$oldPath"; $oldE = $env:EDITOR; $oldV = $env:VISUAL; Remove-Item Env:EDITOR, Env:VISUAL -ea 0
  $oldT = $env:TEMP; $env:TEMP = $env:TMP = $nt
  $body = "np body line1`nwith ü 日本語 `"q`" `$x`n"
  $pc = Start-InConsole "`"$Exe`" notes add NPNote --tag np" 25
  $env:Path = $oldPath; $env:TEMP = $env:TMP = $oldT; if ($oldE) { $env:EDITOR = $oldE }; if ($oldV) { $env:VISUAL = $oldV }
  for ($i = 0; $i -lt 40 -and -not (Test-Path "$log\path.txt"); $i++) { Start-Sleep -Milliseconds 250 }
  Start-Sleep 2
  $tp = ReadT "$log\path.txt"; "  temp file: $tp"
  $scr = [QaCon]::Screen($pc.Id); "---- console while waiting ----`n$scr"
  Check "Notepad path: prompt 'save it and close the window, then press Enter'" ($scr -match 'save it and close the window' -and $scr -match 'press Enter')
  Check "Notepad path: temp file exists while waiting, owner-only" ($tp -and (Test-Path $tp) -and ((icacls $tp) -join ' ') -notmatch 'BUILTIN\\Users|Everyone|Authenticated Users')
  Check "Notepad path: still waiting after stub exited (nothing saved yet)" ((EnvCli @("secrets","get","NPNote")).Code -ne 0)
  [IO.File]::WriteAllText($tp, $body, (New-Object Text.UTF8Encoding($true)))   # the "user" edits and saves (with BOM like Notepad)
  Check "send Enter to console" ([QaCon]::SendEnter($pc.Id))
  for ($i = 0; $i -lt 30; $i++) { Start-Sleep -Milliseconds 300; $scr = [QaCon]::Screen($pc.Id); if ($scr -match 'Created note') { break } }
  "---- console after Enter ----`n$scr"
  Check "Notepad path: note created after Enter" ($scr -match 'Created note "NPNote"') $scr
  $j = (EnvCli @("secrets","get","NPNote","--json") $null $off).Out | ConvertFrom-Json
  Check "Notepad path: saved body exact (BOM stripped)" ($j.value -ceq $body -and ($j.tags -join ",") -eq "np") ($j | ConvertTo-Json -Compress)
  Check "Notepad path: temp file removed after save" (-not (Test-Path $tp) -and (Get-ChildItem $nt -Force | Measure-Object).Count -eq 0)
  $pc.WaitForExit(40000) | Out-Null
  # Enter without editing -> empty -> not saved, temp removed
  Remove-Item "$log\path.txt" -ea 0
  $env:Path = "$fb;$oldPath"; Remove-Item Env:EDITOR, Env:VISUAL -ea 0; $env:TEMP = $env:TMP = $nt
  $pc = Start-InConsole "`"$Exe`" notes add NPEmpty" 15
  $env:Path = $oldPath; $env:TEMP = $env:TMP = $oldT; if ($oldE) { $env:EDITOR = $oldE }; if ($oldV) { $env:VISUAL = $oldV }
  for ($i = 0; $i -lt 40 -and -not (Test-Path "$log\path.txt"); $i++) { Start-Sleep -Milliseconds 250 }; Start-Sleep 1
  $tp2 = ReadT "$log\path.txt"; $null = [QaCon]::SendEnter($pc.Id); Start-Sleep 2; $scr = [QaCon]::Screen($pc.Id); "---- console empty ----`n$scr"
  Check "Notepad path: Enter with empty file -> not saved" ($scr -match 'not saved' -and (EnvCli @("secrets","get","NPEmpty")).Code -ne 0)
  Check "Notepad path: temp removed on empty" (-not (Test-Path $tp2))
  $pc.WaitForExit(30000) | Out-Null
  # notes edit through the Notepad path
  Remove-Item "$log\path.txt" -ea 0
  $env:Path = "$fb;$oldPath"; Remove-Item Env:EDITOR, Env:VISUAL -ea 0; $env:TEMP = $env:TMP = $nt
  $pc = Start-InConsole "`"$Exe`" notes edit NPNote" 15
  $env:Path = $oldPath; $env:TEMP = $env:TMP = $oldT; if ($oldE) { $env:EDITOR = $oldE }; if ($oldV) { $env:VISUAL = $oldV }
  for ($i = 0; $i -lt 40 -and -not (Test-Path "$log\path.txt"); $i++) { Start-Sleep -Milliseconds 250 }; Start-Sleep 1
  $tp3 = ReadT "$log\path.txt"; $seen = if ($tp3 -and (Test-Path $tp3)) { [IO.File]::ReadAllText($tp3) } else { "" }
  Check "Notepad edit: temp file preloaded with current body" ($seen -match 'np body line1' -and $seen -match 'ü')
  [IO.File]::AppendAllText($tp3, "appended`n"); $null = [QaCon]::SendEnter($pc.Id); Start-Sleep 3; $scr = [QaCon]::Screen($pc.Id)
  $j = (EnvCli @("secrets","get","NPNote","--json") $null $off).Out | ConvertFrom-Json
  Check "Notepad edit: new version with appended text" ($scr -match 'Updated note' -and $j.value -match 'appended' -and $j.version -eq 2) $scr
  $pc.WaitForExit(30000) | Out-Null
} finally {
  Get-Process notepad -ea 0 | Out-Null
  Stop-QA
}
if ($script:fail) { "$($script:fail) check(s) failed"; exit 1 } else { "all passed" }
