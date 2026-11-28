# QA T10 part D: Windows real clipboard + auto-clear + command lines; default Notepad editor.
param([Parameter(Mandatory)][string]$Exe, [int]$Port = 17763)
. "$PSScriptRoot\qa_t10_lib.ps1"
Start-QA $Exe $Port
while (@(Get-CimInstance Win32_Process | ? { $_.Name -like 'ep*' -and $_.CommandLine -match '__clipboard-clear' }).Count -gt 0) { Start-Sleep 2 }
function ReadT($p) { $x = $null; if (Test-Path $p) { $x = Get-Content $p -Raw }; if ($null -eq $x) { "" } else { ([string]$x).Trim() } }
function Cmdlines { Get-CimInstance Win32_Process | % { $_.CommandLine } | ? { $_ } }
try {
  $SECRET = "CLIPSECRET-s3cret-Value-12345"
  $null = EnvCli @("secrets","set","CLIP_KEY",$SECRET,"--tag","t")
  $null = EnvCli @("secrets","set","CLIP_HOSTILE","pa'ss`"w`$HOME``x`r`nline2 ü日本😀 &|<>") 
  $null = EnvCli @("secrets","set","CLIP_PLAIN","plainvalue","--plain")
  $before = Get-Clipboard -Raw -ea SilentlyContinue; "  clipboard before: [$before]"
  Set-Clipboard -Value "user-original"

  # --- copy + clear after 20s, with command-line scanning
  $t0 = Get-Date
  $psi = @{ FilePath = $Exe; ArgumentList = @("copy","CLIP_KEY"); PassThru = $true; WindowStyle = "Hidden"; RedirectStandardOutput = "$tmp\copy.out"; RedirectStandardError = "$tmp\copy.err" }
  $cp = Start-Process @psi; $null = $cp.Handle
  $leak = @(); $seenHelper = $false; $helperCmd = ""
  while (((Get-Date) - $t0).TotalSeconds -lt 3) {
    foreach ($c in (Cmdlines)) { if ($c -match 'CLIPSECRET|s3cret-Value') { $leak += $c } ; if ($c -match '__clipboard-clear') { $seenHelper = $true; $helperCmd = $c } }
    Start-Sleep -Milliseconds 40
  }
  $cp.WaitForExit(); "  copy exit: $($cp.ExitCode) out: $(ReadT "$tmp\copy.out") err: $(ReadT "$tmp\copy.err")"
  Check "copy exit 0" ($cp.ExitCode -eq 0)
  Check "clipboard has the value" ((Get-Clipboard -Raw).TrimEnd("`r","`n") -ceq $SECRET) "[$(Get-Clipboard -Raw)]"
  Check "value never in any process command line (3s sampling)" ($leak.Count -eq 0) ($leak -join "`n")
  Check "detached clear helper seen" $seenHelper; "  helper cmdline: $helperCmd"
  Check "helper cmdline has hash only, no value" ($helperCmd -notmatch 'CLIPSECRET')
  Check "helper still running after copy exited" (@(Get-CimInstance Win32_Process | ? { $_.Name -like 'ep*' -and $_.CommandLine -match '__clipboard-clear' }).Count -ge 1)
  # keep sampling through the clear
  while (((Get-Date) - $t0).TotalSeconds -lt 17) { foreach ($c in (Cmdlines)) { if ($c -match 'CLIPSECRET|s3cret-Value') { $leak += $c } }; Start-Sleep -Milliseconds 200 }
  $still = Get-Clipboard -Raw; Check "clipboard still set at ~17s" ($still -match 'CLIPSECRET')
  while (((Get-Date) - $t0).TotalSeconds -lt 19.0) { Start-Sleep -Milliseconds 100 }
  Check "clipboard still set just before 20s (not cleared early)" ((Get-Clipboard -Raw) -match 'CLIPSECRET')
  while (((Get-Date) - $t0).TotalSeconds -lt 24) { foreach ($c in (Cmdlines)) { if ($c -match 'CLIPSECRET|s3cret-Value') { $leak += $c } }; Start-Sleep -Milliseconds 200 }
  $after = Get-Clipboard -Raw; Check "clipboard cleared after ~22s" ([string]::IsNullOrEmpty($after)) "[$after]"
  Check "no leak in command lines through the clear" ($leak.Count -eq 0) ($leak -join "`n")
  Check "helper exited" (@(Get-CimInstance Win32_Process | ? { $_.Name -like 'ep*' -and $_.CommandLine -match '__clipboard-clear' }).Count -eq 0)

  # --- different value copied meanwhile is NOT cleared
  $r = EnvCli @("copy","CLIP_KEY"); Check "copy again" ($r.Code -eq 0) $r.Err
  Start-Sleep 3; Set-Clipboard -Value "user-copied-something-else"
  Start-Sleep 20
  Check "newer clipboard content NOT cleared" ((Get-Clipboard -Raw).Trim() -ceq "user-copied-something-else") "[$(Get-Clipboard -Raw)]"

  # --- --json / messages / expired warning / hostile roundtrip
  $r = EnvCli @("copy","CLIP_KEY","--json"); $j = $r.Out | ConvertFrom-Json; Check "copy --json shape, no value" ($j.copied -eq $true -and $r.Out -notmatch 'CLIPSECRET') $r.Out
  $r = EnvCli @("copy","CLIP_HOSTILE"); Check "copy hostile ok" ($r.Code -eq 0) $r.Err
  $got = Get-Clipboard -Raw; $exp = "pa'ss`"w`$HOME``x`r`nline2 ü日本😀 &|<>"
  Check "clipboard has hostile value exact" ($got.TrimEnd("`r","`n") -ceq $exp) "got=[$got]"
  $r = EnvCli @("copy","CLIP_PLAIN"); Check "copy plain item" ((Get-Clipboard -Raw).Trim() -ceq "plainvalue")
  $r = EnvCli @("copy","NOPE_KEY"); Check "copy missing key friendly, clipboard untouched" ($r.Code -ne 0 -and (Get-Clipboard -Raw).Trim() -ceq "plainvalue"); "  copy missing: $($r.Err.Trim())"
  $r = EnvCli @("copy"); Check "copy no args -> error" ($r.Code -ne 0)
  $null = EnvCli @("secrets","set","CLIP_EXP","expiredvalue1234","--expires","2020-01-01")
  $r = EnvCli @("copy","CLIP_EXP"); Check "copy expired warns" ($r.Err -match 'expired' -and $r.Code -eq 0) $r.Err
  $r = EnvCli @("copy","CLIP_KEY","-w","nosuch"); Check "copy nonexistent workspace" ($r.Code -ne 0); "  $($r.Err.Trim())"
  $null = EnvCli @("workspace","new","dev"); $null = EnvCli @("secrets","set","DEVCLIP","devclipvalue123","-w","dev")
  $r = EnvCli @("copy","DEVCLIP","-w","dev"); Check "copy --workspace dev" ($r.Code -eq 0 -and (Get-Clipboard -Raw).Trim() -ceq "devclipvalue123")
  $r = EnvCli @("copy","DEVCLIP"); Check "copy wrong workspace -> not found" ($r.Code -ne 0)
  # security off irrelevant: copy always clear value
  Set-Clipboard "x"; $r = EnvCli @("copy","CLIP_KEY") $null @{ ENVPIN_SECURITY = "on" }; Check "copy under security on yields clear value" ((Get-Clipboard -Raw).Trim() -ceq $SECRET)
  # clipboard_clear from client config (5s)
  $cfg = Get-Content $env:ENVPIN_CLIENT_CONFIG -Raw; Add-Content $env:ENVPIN_CLIENT_CONFIG "clipboard_clear: 4s"
  $r = EnvCli @("copy","CLIP_KEY"); Check "copy message mentions 4s" ($r.Out -match '4s') $r.Out
  Start-Sleep 7; Check "configured clipboard_clear 4s honoured" ([string]::IsNullOrEmpty((Get-Clipboard -Raw)))
  [IO.File]::WriteAllText($env:ENVPIN_CLIENT_CONFIG, $cfg)
  # double copy: first helper must not clear early
  $r = EnvCli @("copy","CLIP_KEY"); Start-Sleep 12; $r = EnvCli @("copy","CLIP_KEY"); $tc = Get-Date
  Start-Sleep 10   # first helper fires at ~T+20 = 8s after second copy... we are at 10s after second copy -> total 22
  $c = Get-Clipboard -Raw; $secs = ((Get-Date) - $tc).TotalSeconds
  "  second copy at +12s; at {0:N1}s after second copy clipboard has value: {1}" -f $secs, ($c -match 'CLIPSECRET')
  Check "second copy not cleared early by first copy's helper (<20s after 2nd copy)" ($c -match 'CLIPSECRET') "cleared after only $([int]$secs)s"
  Start-Sleep 14
  # audit shows reveal for copy (server side): check via audit API if available
} finally {
  Stop-QA
}
if ($script:fail) { "$($script:fail) check(s) failed"; exit 1 } else { "all passed" }
