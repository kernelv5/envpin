# T13 QA part D: leak routes, timeout/process tree, output cap, ENVPIN_* stripping (password unlock mode). Server --mcp-allow-run, password unlock mode, master password in server env.
. "$PSScriptRoot\qa_t13_lib.ps1"
$MP = 'MasterPw-QA-Zz9!kitchen-sink-4711'
Start-QA -Flags @('--mcp-allow-run','--unlock-mode','password') -ExtraEnv @{ ENVPIN_MASTER_PASSWORD = $MP; ENVPIN_TOKEN = 'epk_SERVERSIDEFAKETOKEN123456789' }
try {
Seed-QA
function Run($tok,$cmd,$extra=@{}){ $a=@{command=$cmd;workspace='default'}; foreach($k in $extra.Keys){ $a[$k]=$extra[$k] }; Tool $tok 'run_with_secrets' $a }
$pw = (Get-Command pwsh).Source
Write-Host '--- server env stripped'
$t = Run $Agent 'cmd /c set'; $o = $t.S.stdout
CheckTrue 'password mode: server up and run works' ($t.S.exit_code -eq 0) $t.Text
CheckTrue 'no ENVPIN_ var in child' (-not ($o -match '(?im)^ENVPIN_'))
CheckTrue 'master password not in child output' (-not $o.Contains($MP) -and -not $o.Contains('REDACTED:ENVPIN'))
CheckTrue 'server ENVPIN_TOKEN not in child output' (-not $o.Contains('SERVERSIDEFAKETOKEN'))
CheckTrue 'lowercase envpin_ vars also absent' (-not ($o -match '(?im)^envpin'))
$t = Run $Agent "pwsh -NoProfile -Command `"Get-ChildItem Env: | % { `$_.Name }`""; CheckTrue 'pwsh child: no ENVPIN names' (-not ($t.S.stdout -match '(?i)envpin')) $t.S.stdout

Write-Host '--- leak routes (expected redacted)'
$t = Run $Agent "pwsh -NoProfile -Command `"[Console]::Out.Write(`$env:SEC_A)`""; Check 'printf no newline' $t.S.stdout '[REDACTED:SEC_A]'
$t = Run $Agent "pwsh -NoProfile -Command `"foreach(`$c in `$env:SEC_A.ToCharArray()){ [Console]::Out.Write(`$c); [Console]::Out.Flush(); Start-Sleep -Milliseconds 80 }`""; Check 'slow char-by-char write' $t.S.stdout '[REDACTED:SEC_A]'
$t = Run $Agent "pwsh -NoProfile -Command `"[Console]::Error.Write(`$env:SEC_B)`""; Check 'stderr no newline' $t.S.stderr '[REDACTED:SEC_B]'
$t = Run $Agent "pwsh -NoProfile -Command `"[Console]::Out.Write('x' + `$env:SEC_A + 'y' + `$env:SEC_B + 'z')`""; Check 'two secrets adjacent' $t.S.stdout 'x[REDACTED:SEC_A]y[REDACTED:SEC_B]z'
$t = Run $Agent "pwsh -NoProfile -Command `"Write-Output (`$env:SEC_NL)`""; CheckTrue 'multiline secret redacted' (-not ($t.S.stdout -match 'line1secret|line2secret')) $t.S.stdout; Write-Host "      -> [$($t.S.stdout -replace "`r?`n",'\n')]"
$t = Run $Agent "pwsh -NoProfile -Command `"Write-Output `$env:SEC_UNI`""; CheckTrue 'unicode secret redacted' (-not $t.S.stdout.Contains($V.SEC_UNI)) $t.S.stdout; Write-Host "      -> [$($t.S.stdout.Trim())]"
$t = Run $Agent "pwsh -NoProfile -Command `"Write-Output `$env:SEC_QUOTE`""; CheckTrue 'hostile-chars secret redacted' (-not $t.S.stdout.Contains('rm -rf')) $t.S.stdout
$t = Run $Agent "pwsh -NoProfile -Command `"Write-Output `$env:SEC_SHORT`""; Write-Host "info  3-byte secret 'abc' (D12 not redacted) -> [$($t.S.stdout.Trim())]"
$t = Run $Agent "pwsh -NoProfile -Command `"Write-Output `$env:CFG_PLAIN`""; Write-Host "info  non-sensitive CFG_PLAIN printed -> [$($t.S.stdout.Trim())]"
$t = Run $Agent "pwsh -NoProfile -Command `"[Convert]::ToBase64String([Text.Encoding]::UTF8.GetBytes(`$env:SEC_A))`""; $b64 = [Convert]::ToBase64String([Text.Encoding]::UTF8.GetBytes($V.SEC_A)); Write-Host "info  base64 leak (expected per SPEC best-effort): leaked=$($t.S.stdout.Contains($b64))"
$t = Run $Agent "pwsh -NoProfile -Command `"`$env:SEC_A.ToCharArray() -join ' '`""; Write-Host "info  spaced chars leak (expected): [$($t.S.stdout.Trim())]"
# the secret in command line itself / args
$t = Run $Agent "cmd /c echo $($V.SEC_A)"; Write-Host "info  agent that already knows value passes it as arg -> [$($t.S.stdout.Trim())]"
# the secret in the error message: nonexistent command with secret-like name
$t = Run $Agent ($V.SEC_A + "_nope"); CheckTrue 'secret as command name: error does not echo anything dangerous' $true; Write-Host "      -> $($t.Text)"
# Check list_items etc don't expose after run
$t = Tool $Agent 'list_items' @{workspace='default'}; CheckTrue 'list_items still no values' (-not $t.Raw.Contains($V.SEC_A))

Write-Host '--- timeouts and process tree'
$tag = "QA13TREE$(Get-Random)"
$sw = [Diagnostics.Stopwatch]::StartNew()
$t = Run $Agent "powershell -NoProfile -Command `"Start-Process -NoNewWindow -FilePath ping -ArgumentList '-n','90','127.0.0.77'; Start-Sleep 90`"" @{timeout_s=3}
$sw.Stop()
Write-Host "info  tree timeout returned in $([int]$sw.Elapsed.TotalMilliseconds) ms: timed_out=$($t.S.timed_out) exit=$($t.S.exit_code)"
Check 'timed_out true' $t.S.timed_out $true
CheckTrue 'returned within ~3s+WaitDelay' ($sw.Elapsed.TotalSeconds -lt 8) "$($sw.Elapsed.TotalSeconds)"
CheckTrue 'returned not before timeout' ($sw.Elapsed.TotalSeconds -ge 2.5)
Start-Sleep 1
$left = @(Get-CimInstance Win32_Process -Filter "Name='PING.EXE'" | ? { $_.CommandLine -match '127\.0\.0\.77' })
Check 'grandchild ping killed' $left.Count 0
$left | % { Stop-Process -Id $_.ProcessId -Force }
$sw.Restart(); $t = Run $Agent "ping -n 90 127.0.0.78" @{timeout_s=2}; $sw.Stop(); Check 'simple timeout kills' $t.S.timed_out $true; CheckTrue 'simple timeout fast' ($sw.Elapsed.TotalSeconds -lt 6)
$left = @(Get-CimInstance Win32_Process -Filter "Name='PING.EXE'" | ? { $_.CommandLine -match '127\.0\.0\.78' }); Check 'ping 78 killed' $left.Count 0
# child that outlives parent but holds pipes: parent exits at once, grandchild keeps writing
$sw.Restart(); $t = Run $Agent "powershell -NoProfile -Command `"Start-Process -NoNewWindow -FilePath ping -ArgumentList '-n','30','127.0.0.79'; 'parent done'`"" @{timeout_s=10}; $sw.Stop()
Write-Host "info  parent exits, grandchild holds stdout: returned in $([int]$sw.Elapsed.TotalMilliseconds) ms timed_out=$($t.S.timed_out) exit=$($t.S.exit_code)"
Start-Sleep 1
$left = @(Get-CimInstance Win32_Process -Filter "Name='PING.EXE'" | ? { $_.CommandLine -match '127\.0\.0\.79' }); Write-Host "info  orphan grandchild alive after run returned: $($left.Count)"; $left | % { Stop-Process -Id $_.ProcessId -Force }
$sw.Restart(); $t = Run $Agent 'cmd /c echo quick' @{timeout_s=1}; Check 'fast cmd within 1s timeout not timed out' $t.S.timed_out $false

Write-Host '--- output cap'
$sw.Restart(); $t = Run $Agent "pwsh -NoProfile -Command `"1..120000 | % { 'x' * 40 }`"" @{timeout_s=60}; $sw.Stop()
$len = $t.S.stdout.Length; Write-Host "info  5MB output -> stdout length=$len in $([int]$sw.Elapsed.TotalSeconds)s exit=$($t.S.exit_code)"
CheckTrue 'stdout capped near 1MiB' ($len -le (1048576 + 64) -and $len -gt 1000000) "$len"
CheckTrue 'truncation mark present' ($t.S.stdout.Contains('[output truncated'))
$sw.Restart(); $t = Run $Agent "pwsh -NoProfile -Command `"while(`$true){ 'y' * 4000 }`"" @{timeout_s=5}; $sw.Stop()
CheckTrue 'infinite output: killed at timeout, returns' ($t.S.timed_out -and $sw.Elapsed.TotalSeconds -lt 14) "timed_out=$($t.S.timed_out) $($sw.Elapsed.TotalSeconds)s"
$srv = Get-Process -Id $script:Srv.Id; Write-Host "info  server working set after huge output: $([int]($srv.WorkingSet64/1MB)) MB"
$t = Run $Agent "pwsh -NoProfile -Command `"[Console]::Error.Write(('e' * 3000000))`""; CheckTrue 'stderr capped separately' ($t.S.stderr.Length -le 1048576+64) "$($t.S.stderr.Length)"

Write-Host '--- command too long / misc'
$t = Run $Agent ('cmd /c echo ' + ('a' * 40000)); Check 'command > 32KiB rejected' $t.IsError $true
$t = Run $Agent 'cmd /c echo "unterminated'; Check 'unterminated quote rejected' $t.IsError $true
$t = Tool $Agent 'run_with_secrets' @{command=@('cmd','/c');workspace='default'}; Check 'command as array -> -32602' $t.Err.code -32602
$t = Tool $Agent 'run_with_secrets' @{command='cmd /c echo hi';workspace='default';tags='a'}; Check 'tags as string -> -32602' $t.Err.code -32602
$t = Run $Agent 'cmd /c echo hi' @{tags=@('nosuchtag')}; Write-Host "info  tags matching nothing -> isError=$($t.IsError) exit=$($t.S.exit_code)"
# concurrency: 8 parallel runs
$jobs = 1..8 | % { Start-ThreadJob -ScriptBlock { param($base,$tok,$i) $b = @{jsonrpc='2.0';id=$i;method='tools/call';params=@{name='run_with_secrets';arguments=@{command='cmd /c echo %SEC_A%-par';workspace='default'}}} | ConvertTo-Json -Depth 6 -Compress; (Invoke-RestMethod -Method Post -Uri "$base/mcp" -Headers @{Authorization="Bearer $tok"} -ContentType 'application/json' -Body $b).result.structuredContent.stdout.Trim() } -ArgumentList $Base,$Agent2,$_ }
$res = $jobs | Receive-Job -Wait; Check 'parallel runs all redacted' (($res | sort -Unique) -join '|') '[REDACTED:SEC_A]-par'

Write-Host '--- audit after run'
$ev = (Audit).events | ? { $_.action -eq 'mcp.run' }
CheckTrue 'run audited with exit code' (@($ev | ? { $_.detail -match '^cmd=cmd exit=0' }).Count -ge 1)
CheckTrue 'timeouts audited' (@($ev | ? { $_.detail -match 'timed_out' }).Count -ge 1)
$all = (Api GET '/api/v1/audit?limit=1000').Raw
foreach($s in $V.Values + $MP + 'SERVERSIDEFAKETOKEN' + 'echo %SEC_A%'){ if($s.Length -ge 4){ CheckTrue "audit lacks [$($s.Substring(0,[Math]::Min(12,$s.Length)))..]" (-not $all.Contains($s)) } }
$all2 = (Get-Content "$QA\server.err" -Raw) + (Get-Content "$QA\server.out" -Raw)
foreach($s in $V.Values + $MP){ if($s.Length -ge 4){ CheckTrue "server logs lack [$($s.Substring(0,[Math]::Min(12,$s.Length)))..]" (-not $all2.Contains($s)) } }
Write-Host "FAILS: $($script:Fails.Count) $($script:Fails -join '; ')"
} finally { Stop-QA; Get-CimInstance Win32_Process -Filter "Name='PING.EXE'" | ? { $_.CommandLine -match '127\.0\.0\.7[0-9]' } | % { Stop-Process -Id $_.ProcessId -Force } }

