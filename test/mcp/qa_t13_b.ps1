# T13 QA part B: auth failures, allow_run disabled, revoke isolation, audit, on-disk leaks. Server WITHOUT --mcp-allow-run.
. "$PSScriptRoot\qa_t13_lib.ps1"
Start-QA
try {
Seed-QA
Start-Sleep -Seconds 3  # let the 2s token expire
Write-Host '--- auth (<=10 failures to stay under the limiter)'
$ping = @{jsonrpc='2.0';id=1;method='ping'}
$r = Mcp $null $ping; Check 'no token -> 401' $r.Status 401
Check 'no token WWW-Authenticate' ($r.Headers['WWW-Authenticate'] -join '') 'Bearer realm="envpin"'
Check 'no token jsonrpc error' $r.Json.error.code -32001
$r = Mcp 'epk_notarealtoken0000000000000000' $ping; Check 'garbage token -> 401' $r.Status 401
$r = Mcp $Revoked $ping; Check 'revoked token -> 401' $r.Status 401
$r = Mcp $Expiring $ping; Check 'expired token -> 401' $r.Status 401
$r = Mcp $null $ping -Headers @{Authorization='Basic YWRtaW46eA=='}; Check 'Basic auth -> 401' $r.Status 401
$r = Mcp $null $ping -Headers @{Authorization="bearer $Agent"}; Write-Host "info  lowercase 'bearer' scheme -> $($r.Status)"
$r = Mcp $Agent $ping; Check 'valid token ok' $r.Status 200
$r = Mcp $null $ping -Path "/mcp?token=$Agent"; Check 'token in query string not accepted' $r.Status 401
$r = Mcp $null (@{jsonrpc='2.0';id=1;method='initialize';params=@{protocolVersion='2025-06-18'}}); Check 'initialize without token -> 401' $r.Status 401
$r = Mcp $Revoked -Raw '{bad'; Check 'revoked token + bad JSON -> 401 first' $r.Status 401
$r = Mcp $Revoked -Method GET; Write-Host "info  GET without valid token -> $($r.Status) (405 before auth)"
$r = Mcp $Agent $ping; Write-Host "info  valid token after 7 failures -> $($r.Status)"

Write-Host '--- run disabled (allow_run false)'
$marker = "$QA\work\ran.txt"
$t = Tool $Agent 'run_with_secrets' @{command="cmd /c echo x > `"$marker`"";workspace='default'}
Check 'run disabled -> isError' $t.IsError $true
CheckTrue 'run disabled msg' ($t.Text -match 'disabled')
CheckTrue 'disabled: command did NOT execute' (-not (Test-Path $marker))
$t = Tool $Adm 'run_with_secrets' @{command="cmd /c echo x > `"$marker`"";workspace='default'}
Check 'run disabled even for admin' $t.IsError $true
CheckTrue 'disabled admin: not executed' (-not (Test-Path $marker))
$t = Tool $Agent 'run_with_secrets' @{command='';workspace='default'}; Check 'disabled + empty command still disabled msg' ($t.Text -match 'disabled') $true
$t = Tool $Agent 'run_with_secrets' @{command='x';workspace='default';timeout_s=99999}; Check 'disabled + bad timeout still disabled' ($t.Text -match 'disabled') $true

Write-Host '--- revoke one agent, other unaffected'
$a = Tool $Agent 'list_items' @{workspace='default';tags=@('b')}; Check 'agent1 works before revoke' $a.IsError $false
$a2 = Tool $Agent2 'list_workspaces' @{}; Check 'agent2 works before revoke' $a2.IsError $false
$d = Api DELETE "/api/v1/tokens/$AgentId"; Check 'revoke agent1' $d.Status 204
$r = Rpc $Agent 'ping'; Check 'agent1 -> 401 after revoke' $r.Status 401
$r = Rpc $Agent2 'ping'; Check 'agent2 still 200' $r.Status 200
$r = Rpc $Reader 'ping'; Check 'reader still 200' $r.Status 200
$r = Rpc $Adm 'ping'; Check 'admin still 200' $r.Status 200
$t = Tool $Agent2 'list_items' @{workspace='default'}; Check 'agent2 list_items after revoke' $t.IsError $false

Write-Host '--- audit'
$t = Tool $Agent2 'get_secret' @{workspace='default';key='SEC_A'}
$t = Tool $Agent2 'read_note' @{workspace='default';title='MY_NOTE'}
$t = Tool $Reader 'get_secret' @{workspace='default';key='SEC_A'}
$t = Tool $Reader 'read_note' @{workspace='default';title='MY_NOTE'}
$t = Tool $Agent2 'run_with_secrets' @{command='hostname MARKER_ARG_12345';workspace='default'}
$ev = (Audit).events | ? { $_.action -like 'mcp.*' }
$acts = @($ev | % action | sort -Unique) -join ','
Check 'audit actions' $acts 'mcp.get_secret,mcp.list_items,mcp.list_workspaces,mcp.read_note,mcp.run'
$byLabel = @($ev | ? { $_.token_label -eq 'claude-code laptop' }).Count
CheckTrue 'audit has events with label claude-code laptop' ($byLabel -ge 1) "$byLabel"
CheckTrue 'every mcp.* event has token_label' (@($ev | ? { -not $_.token_label }).Count -eq 0)
CheckTrue 'every mcp.* event has token_id' (@($ev | ? { -not $_.token_id }).Count -eq 0)
$e = $ev | ? { $_.action -eq 'mcp.get_secret' -and $_.token_label -eq 'second agent' } | select -First 1
Check 'run-only get_secret audited denied' $e.result 'denied'; Write-Host "      detail=[$($e.detail)] key=[$($e.key)]"
$e = $ev | ? { $_.action -eq 'mcp.get_secret' -and $_.token_label -eq 'reader-laptop' } | select -First 1
Check 'reader get_secret audited ok' $e.result 'ok'
$e = $ev | ? { $_.action -eq 'mcp.run' } | select -First 1
Check 'run (disabled) audited' $e.result 'denied'; Write-Host "      run detail=[$($e.detail)]"
$all = (Api GET '/api/v1/audit?limit=1000').Raw
CheckTrue 'audit no MARKER_ARG (no cmd args)' (-not $all.Contains('MARKER_ARG_12345'))
foreach($k in $V.Keys){ if($V[$k].Length -ge 4){ CheckTrue "audit has no value of $k" (-not $all.Contains($V[$k])) } }
CheckTrue 'audit has no tokens' (-not ($all -match 'epk_[A-Za-z0-9_-]{20,}'))
$bad = $ev | ? { $_.action -eq 'mcp.list_items' } | select -First 1; Write-Host "      list_items audit: $($bad | ConvertTo-Json -Compress)"
$r = Api GET '/api/v1/audit?action=mcp.run'; Write-Host "info  audit filter action=mcp.run -> $($r.Status) count=$($r.Json.count)"

Write-Host '--- rate limit / DoS cross-check'
1..11 | % { Mcp 'epk_bad' $ping | Out-Null }
$r = Mcp $Agent2 $ping; Write-Host "info  valid token after >10 bad attempts from same IP -> $($r.Status)"
$r = Mcp 'epk_bad' $ping; Write-Host "info  bad token during block -> $($r.Status) code $($r.Json.error.code)"

Write-Host '--- on-disk / log leak scan'
Stop-QA -Keep
$hits = @()
foreach($f in Get-ChildItem $QA -Recurse -File){
  $bytes = [IO.File]::ReadAllBytes($f.FullName); $txt = [Text.Encoding]::Latin1.GetString($bytes)
  foreach($k in $V.Keys){ if($V[$k].Length -ge 4 -and $txt.Contains($V[$k])){ if($f.Name -ne 'admin-token.txt'){ $hits += "$($f.FullName.Replace($QA,'')) has $k" } } }
  foreach($s in 'noteBodyTextXYZ','plainConfigValue555','expiredSecretValue666'){ if($txt.Contains($s)){ $hits += "$($f.Name) has $s" } }
  foreach($tk in $Agent,$Agent2,$Reader,$Revoked,$Expiring,$AdmRO){ if($tk -and $txt.Contains($tk) -and $f.Name -ne 'admin-token.txt'){ $hits += "$($f.Name) has a plain token" } }
}
Check 'no clear secret/token in data dir or logs' ($hits -join '; ') ''
Get-ChildItem $QA -Recurse -File | % { "      file $($_.FullName.Replace($QA,'')) $($_.Length)" }
Write-Host "FAILS: $($script:Fails.Count) $($script:Fails -join '; ')"
} finally { Stop-QA }

