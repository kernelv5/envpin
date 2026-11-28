. "$PSScriptRoot\qa_t13_lib.ps1"
Start-QA -Flags @('--mcp-allow-run')
try {
Seed-QA
function Run($tok,$cmd,$extra=@{}){ $a=@{command=$cmd;workspace='default'}; foreach($k in $extra.Keys){ $a[$k]=$extra[$k] }; Tool $tok 'run_with_secrets' $a }
function Pings($n){ @(Get-CimInstance Win32_Process -Filter "Name='PING.EXE'" | ? { $_.CommandLine -match "127\.0\.0\.$n" }) }
$cases = @(
 @(81,'cmd /c ping -n 60 127.0.0.81'),
 @(82,'cmd /c start /b ping -n 60 127.0.0.82'),
 @(83,"pwsh -NoProfile -Command `"& ping -n 60 127.0.0.83`""),
 @(84,"pwsh -NoProfile -Command `"Start-Process -NoNewWindow ping -ArgumentList '-n','60','127.0.0.84'; Start-Sleep 60`""),
 @(85,"pwsh -NoProfile -Command `"Start-Process ping -ArgumentList '-n','60','127.0.0.85'; Start-Sleep 60`""),
 @(86,"cmd /c cmd /c ping -n 60 127.0.0.86")
)
foreach($c in $cases){
  $sw=[Diagnostics.Stopwatch]::StartNew(); $t = Run $Agent $c[1] @{timeout_s=3}; $sw.Stop()
  Start-Sleep 1; $left = Pings $c[0]
  Write-Host ("{0,-90} timed_out={1} {2}ms leftover_ping={3}" -f $c[1], $t.S.timed_out, [int]$sw.Elapsed.TotalMilliseconds, $left.Count)
  $left | % { Stop-Process -Id $_.ProcessId -Force }
}
# After normal exit: does the job kill leftovers? (cmd start /b then exit)
$t = Run $Agent 'cmd /c start /b ping -n 60 127.0.0.87'; Start-Sleep 1; Write-Host "after normal exit (cmd start /b): exit=$($t.S.exit_code) leftover=$((Pings 87).Count)"; Pings 87 | % { Stop-Process -Id $_.ProcessId -Force }
} finally { Stop-QA; Get-CimInstance Win32_Process -Filter "Name='PING.EXE'" | ? { $_.CommandLine -match '127\.0\.0\.8[0-9]' } | % { Stop-Process -Id $_.ProcessId -Force } }
