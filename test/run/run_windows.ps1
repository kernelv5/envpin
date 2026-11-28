# QA regression for `ep run` on Windows. Needs env set like setup.ps1 ($QA, $QAEXE, $Adm, $RunTok, $RoTok) and secrets from seed.ps1.
$ErrorActionPreference = 'Continue'
$u = $env:ENVPIN_SERVER
$e = $QAEXE
$script:fail = 0
function Check($name, $ok) { if ($ok) { "PASS $name" } else { "FAIL $name"; $script:fail++ } }
function Get-Val($k) { (Invoke-RestMethod -Uri "$u/api/v1/workspaces/default/items/$k" -Headers @{ Authorization = "Bearer $Adm" }).value }
$env:ENVPIN_TOKEN = $RunTok
$vals = @{}
foreach ($k in 'SEC_A','SEC_B','SEC_AB','SEC_NONE','SEC_QUOTE','SEC_NL','SEC_UNI','CFG_PLAIN') { $vals[$k] = Get-Val $k }
$vals['ENVPIN_TOKEN'] = $RunTok

# env content by tags (child = cmd set, ASCII keys only)
function EnvKeys($tags) {
  $a = @('run'); foreach ($t in $tags) { $a += '--tag'; $a += $t }; $a += @('--', 'cmd', '/c', 'set')
  (& $e @a 2>$null | ? { $_ -match '^(SEC_|CFG_|PATH_TOKEN|NOTE_)' } | % { ($_ -split '=')[0] }) -join ','
}
Check 'tag a injects a-tagged (incl. non-sensitive), not expired/other' ((EnvKeys @('a')) -eq 'CFG_PLAIN,SEC_A,SEC_AB,SEC_NL,SEC_QUOTE,SEC_SHORT,SEC_UNI')
Check 'tags AND (a,b) = SEC_AB only' ((EnvKeys @('a','b')) -eq 'SEC_AB')
Check 'unknown tag: nothing injected' ((EnvKeys @('nonexist')) -eq '')

# redaction with dump child, PS5 / pwsh 7, stdout+stderr
$kid = @'
$vars = 'SEC_A','SEC_AB','SEC_QUOTE','SEC_NL','SEC_UNI','CFG_PLAIN','ENVPIN_TOKEN'
$o=[Console]::OpenStandardOutput(); $er=[Console]::OpenStandardError()
function W($s,$st){ $b=[Text.Encoding]::UTF8.GetBytes($s); $st.Write($b,0,$b.Length); $st.Flush() }
foreach($v in $vars){ $val=[Environment]::GetEnvironmentVariable($v); if($val){
  W "echo ${v}: $val`n" $o; W "nonl ${v}:$val" $o; W "`n" $o; W "stderr ${v}: $val`n" $er
  $b=[Text.Encoding]::UTF8.GetBytes("bytewise ${v}: $val`n"); foreach($x in $b){ $o.WriteByte($x); $o.Flush() }
  $mid=[int]($val.Length/2); W "split ${v}: $($val.Substring(0,$mid))" $o; Start-Sleep -Milliseconds 20; W "$($val.Substring($mid))`n" $o
}}
'@
Set-Content -Encoding UTF8 "$QA\kids_dump.ps1" $kid
$pw7 = (Get-Command pwsh).Source
foreach ($host_ in @(@('ps5', 'powershell'), @('pwsh7', $pw7))) {
  $o = "$QA\o_$($host_[0]).txt"; $er = "$QA\e_$($host_[0]).txt"
  $p = Start-Process $e -ArgumentList 'run', '--tag', 'a', '--', $host_[1], '-NoProfile', '-File', "$QA\kids_dump.ps1" -RedirectStandardOutput $o -RedirectStandardError $er -Wait -PassThru -NoNewWindow
  $out = [IO.File]::ReadAllText($o, [Text.Encoding]::UTF8) + [IO.File]::ReadAllText($er, [Text.Encoding]::UTF8)
  Check "$($host_[0]) child rc=0" ($p.ExitCode -eq 0)
  foreach ($k in 'SEC_A','SEC_AB','SEC_QUOTE','SEC_NL','SEC_UNI','ENVPIN_TOKEN') {
    Check "$($host_[0]) $k hidden+marked x5" ((-not $out.Contains($vals[$k])) -and ([regex]::Matches($out, [regex]::Escape("[REDACTED:$k]")).Count -eq 5))
  }
  Check "$($host_[0]) non-sensitive visible" ($out.Contains($vals['CFG_PLAIN']))
  Check "$($host_[0]) expired warning" ($out.Contains('warning: skipped expired secret SEC_EXPIRED'))
}
# 1 MB secret
$o = (& $e run --tag big -- cmd /c 'echo %SEC_BIG:~0,10%' 2>$null | Out-String)
$big = Get-Val 'SEC_BIG'
$o7 = (& $e run --tag big -- $pw7 -NoProfile -File "$QA\kids_big.ps1" 2>$null | Out-String)
Set-Content "$QA\kids_big.ps1" '[Console]::Out.Write($env:SEC_BIG); [Console]::Out.Flush(); [Console]::Error.Write($env:SEC_BIG)'
$o7 = (& $e run --tag big -- $pw7 -NoProfile -File "$QA\kids_big.ps1" 2>&1 | Out-String)
Check '1MB secret hidden and marked' ((-not $o7.Contains($big.Substring(0, 200))) -and $o7.Contains('[REDACTED:SEC_BIG]'))

# exit codes
foreach ($c in 0, 1, 42, 255) { & $e run --tag a -- cmd /c "exit $c" 2>$null; Check "exit $c" ($LASTEXITCODE -eq $c) }
& $e run -- nosuchcmd_xyz 2>$null; Check 'not found 127' ($LASTEXITCODE -eq 127)
Set-Content "$QA\notexe.txt" 'x'; & $e run -- "$QA\notexe.txt" 2>$null; Check 'not executable 126' ($LASTEXITCODE -eq 126)
$msg = (& $e run -- "$QA" 2>&1 | Out-String); Check 'directory: 126 + "is a directory"' (($LASTEXITCODE -eq 126) -and $msg -match 'is a directory')
# usage
# D28: "--" is optional; only "no command given" is a usage error
foreach ($args_ in @(@('--tag', 'a'), @('--'))) { $m = (& $e run @args_ 2>&1 | Out-String); Check "usage error 'no command given': run $($args_ -join ' ')" (($LASTEXITCODE -ne 0) -and $m -match 'no command given') }
$o = (& $e run --tag a cmd /c echo hi 2>$null); Check 'no "--": command runs' (($LASTEXITCODE -eq 0) -and "$o" -match 'hi')
$o = (& $e run --tag a cmd /c echo hi --tag b 2>$null); Check 'no "--": later --tag goes to the command' ("$o" -match 'hi --tag b')
$o = (& $e run --tag a -- cmd /c echo hi -- x 2>$null); Check 'with "--": a later "--" goes to the command' ("$o" -match 'hi -- x')# parent env unchanged
$before = (Get-ChildItem Env: | % { "$($_.Name)=$($_.Value)" } | sort) -join "`n"
& $e run -- cmd /c 'echo %SEC_A%' 2>$null | Out-Null
$after = (Get-ChildItem Env: | % { "$($_.Name)=$($_.Value)" } | sort) -join "`n"
Check 'parent env unchanged' ($before -eq $after -and -not $env:SEC_A)
# stdin passthrough
$r = ('hello stdin' | & $e run --tag a -- cmd /c 'findstr /n .' 2>$null)
Check 'stdin passthrough' ($r -match '1:hello stdin')
# streaming
$slow = '1..3 | % { [Console]::Out.WriteLine("tick $_ $env:SEC_A"); [Console]::Out.Flush(); Start-Sleep -Seconds 1 }'
Set-Content "$QA\kids_slow.ps1" $slow
$sw = [Diagnostics.Stopwatch]::StartNew(); $times = @()
& $e run --tag a -- powershell -NoProfile -ExecutionPolicy Bypass -File "$QA\kids_slow.ps1" 2>$null | % { $times += $sw.Elapsed.TotalSeconds }
Check 'output streams live (first line < 1.5 s, last > 1.8 s)' ($times.Count -eq 3 -and $times[0] -lt 1.5 -and $times[2] -gt 1.8)
# tokens
$env:ENVPIN_TOKEN = $RoTok; $o = (& $e run --tag a --tag b -- cmd /c 'echo %SEC_AB%' 2>$null); Check 'read-only token can run' ($o -match 'REDACTED:SEC_AB')
$env:ENVPIN_TOKEN = 'epk_bogus'; & $e run -- cmd /c echo hi 2>$null | Out-Null; Check 'bogus token fails' ($LASTEXITCODE -ne 0)
$env:ENVPIN_TOKEN = $RunTok
function Code($m, $p, $b) { try { (Invoke-WebRequest -UseBasicParsing -Method $m -Uri "$u$p" -Headers @{ Authorization = "Bearer $RunTok" } -ContentType 'application/json' -Body $b).StatusCode } catch { $_.Exception.Response.StatusCode.value__ } }
Check 'run-only: GET item 403' ((Code GET '/api/v1/workspaces/default/items/SEC_A' $null) -eq 403)
Check 'run-only: list 403' ((Code GET '/api/v1/workspaces/default/items' $null) -eq 403)
Check 'run-only: env purpose=load 403' ((Code POST '/api/v1/env' '{"workspace":"default","shell":"json","purpose":"load"}') -eq 403)
Check 'run-only: env run bash 403' ((Code POST '/api/v1/env' '{"workspace":"default","shell":"bash","purpose":"run"}') -eq 403)
Check 'run-only: env run json 200' ((Code POST '/api/v1/env' '{"workspace":"default","shell":"json","purpose":"run","tags":["b"]}') -eq 200)
"failures=$fail"

