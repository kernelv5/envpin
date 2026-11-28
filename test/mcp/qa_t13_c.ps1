# T13 QA part C: allowlist enforcement + injection attempts (Windows). Server with allow_run and allowlist "hostname", "npm test", "where".
. "$PSScriptRoot\qa_t13_lib.ps1"
Start-QA -Flags @('--mcp-allow-run') -ExtraEnv @{ ENVPIN_MCP_RUN_ALLOWLIST = 'hostname,npm test,where' }
try {
Seed-QA
$m = "$QA\work\pwned.txt"
function Run($tok,$cmd,$extra=@{}){ $a=@{command=$cmd;workspace='default'}; foreach($k in $extra.Keys){ $a[$k]=$extra[$k] }; Tool $tok 'run_with_secrets' $a }
$real = (hostname).Trim()
$t = Run $Agent 'hostname'; Check 'allowed: hostname runs' "$($t.S.exit_code)/$($t.S.stdout.Trim())" "0/$real"
$t = Run $Agent 'HOSTNAME'; Write-Host "info  uppercase HOSTNAME (win case-insensitive) -> isError=$($t.IsError) exit=$($t.S.exit_code)"
$t = Run $Agent '"hostname"'; Check 'quoted allowed cmd ok' $t.S.exit_code 0
$t = Run $Agent 'host""name'; Check 'quote-split name resolves to allowed word' $t.S.exit_code 0
$t = Run $Agent 'where cmd'; Check 'second allowlist entry (where)' $t.S.exit_code 0
$t = Run $Agent 'npm test' @{cwd="$QA\work"}; Write-Host "info  npm test (allowed 2-word) -> isError=$($t.IsError) exit=$($t.S.exit_code) err=$(($t.S.stderr+$t.Text) -replace '\s+',' ' | % { $_.Substring(0,[Math]::Min(120,$_.Length)) })"
CheckTrue 'npm test was allowed (not denied by allowlist)' (-not ($t.Text -match 'allowlist'))
$t = Run $Agent 'npm install' ; Check 'npm install denied (entry is npm test)' $t.IsError $true; CheckTrue '  denial mentions allowlist' ($t.Text -match 'allowlist')
$t = Run $Agent 'npm' ; Check 'bare npm denied (entry is npm test)' $t.IsError $true
$t = Run $Agent 'npm --prefix x test'; Check 'npm --prefix x test denied' $t.IsError $true
$t = Run $Agent 'npm "test x"'; Check 'npm "test x" denied' $t.IsError $true
$t = Run $Agent 'npm -- test'; Check 'npm -- test denied' $t.IsError $true

$denied = @(
 ('hostname; cmd /c echo PWNED_9X > ' + $m),
 'hostname&&cmd /c echo PWNED_9X',
 'hostname|cmd /c echo PWNED_9X',
 'hostname & whoami',
 'hostname;whoami',
 '$(whoami)',
 '`whoami`',
 "hostname`nwhoami",
 "hostnamex",
 '.\hostname',
 './hostname',
 'C:\Windows\System32\hostname.exe',
 'C:\Windows\System32\whoami.exe',
 'whoami',
 'cmd /c hostname',
 'powershell -c hostname',
 '..\..\Windows\System32\hostname',
 'host\name',
 "hostname`0whoami",
 'npmx test',
 'npm; test',
 'npm&&test',
 'npm test;whoami'
)
$n=0
foreach($c in $denied){
  $n++
  $t = Run $Agent $c
  $o = ("$($t.S.stdout)$($t.S.stderr)$($t.Text)")
  $ranWhoami = $o -match '\\admin' -or $o -match '(?i)pwned_9x'
  $why = if($t.IsError){ ($t.Text -replace '\s+',' ') } else { "RAN exit=$($t.S.exit_code)" }
  $line = "{0,-45} -> {1}" -f ($c -replace "`n",'\n' -replace "`0",'\0'), $why.Substring(0,[Math]::Min(90,$why.Length))
  Write-Host "      $line"
  if(-not $t.IsError -and $c -notmatch '^(host""name|HOSTNAME)'){ CheckTrue "should be denied: $c" $false "ran: $o" }
  if($ranWhoami){ CheckTrue "no injected output: $c" $false $o }
}
CheckTrue 'redirect marker file not created' (-not (Test-Path $m))
Get-ChildItem "$QA\work" | % { Write-Host "      work file: $($_.Name)" }

Write-Host '--- cwd binary planting'
New-Item -ItemType Directory "$QA\plant" -Force | Out-Null
Set-Content "$QA\plant\hostname.cmd" "@echo PLANTED_CMD"; Set-Content "$QA\plant\hostname.bat" "@echo PLANTED_BAT"
Copy-Item "$env:SystemRoot\System32\whoami.exe" "$QA\plant\hostname.exe"
$t = Run $Agent 'hostname' @{cwd="$QA\plant"}; CheckTrue 'cwd planted hostname not executed' (($t.S.stdout.Trim()) -eq $real -or $t.IsError) "stdout=$($t.S.stdout) text=$($t.Text)"
$t = Run $Agent 'hostname' @{cwd="$QA\plant"}; Write-Host "info  planted -> isError=$($t.IsError) stdout=[$($t.S.stdout.Trim())] text=$($t.Text)"
$t = Run $Agent 'plantedrel\hostname' @{cwd="$QA\plant"}; Write-Host "info  relative path with sep (denied by allowlist) -> $($t.IsError) $($t.Text)"
$t = Run $Agent '.\hostname' @{cwd="$QA\plant"}; Check 'relative .\hostname with cwd: denied by allowlist' $t.IsError $true

Write-Host '--- audit of allowlist denials'
$ev = (Audit).events | ? { $_.action -eq 'mcp.run' }
Write-Host "      mcp.run events: $(@($ev).Count); sample details:"; $ev | select -First 6 | % { "        [$($_.result)] $($_.token_label) :: $($_.detail)" }
$all = (Api GET '/api/v1/audit?limit=1000').Raw
CheckTrue 'audit: no whole command line (PWNED_9X absent)' (-not $all.Contains('PWNED_9X'))
CheckTrue 'audit: no args (--prefix)' (-not $all.Contains('--prefix'))
CheckTrue 'audit: every mcp.run has label' (@($ev | ? { $_.token_label -ne 'claude-code laptop' }).Count -eq 0)
Write-Host "FAILS: $($script:Fails.Count) $($script:Fails -join '; ')"
} finally { Stop-QA }

