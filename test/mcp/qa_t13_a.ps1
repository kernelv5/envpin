# T13 QA part A: protocol, auth, tools, access control. Server started WITH --mcp-allow-run (no allowlist).
. "$PSScriptRoot\qa_t13_lib.ps1"
Start-QA -Flags @('--mcp-allow-run')
try {
Seed-QA
$init = @{protocolVersion='2025-06-18';capabilities=@{};clientInfo=@{name='qa';version='1'}}

Write-Host '--- protocol'
$r = Rpc $Agent 'initialize' $init
Check 'initialize 200' $r.Status 200
Check 'initialize protocolVersion' $r.Json.result.protocolVersion '2025-06-18'
Check 'initialize serverInfo' $r.Json.result.serverInfo.name 'envpin'
Check 'initialize content-type' ($r.Headers['Content-Type'] -join '') 'application/json'
$r = Rpc $Agent 'initialize' @{protocolVersion='1999-01-01'}
Check 'initialize unknown version -> server latest' $r.Json.result.protocolVersion '2025-06-18'
$r = Rpc $Agent 'initialize' @{}
Check 'initialize no version -> -32602' $r.Json.error.code -32602
$r = Rpc $Agent 'ping'; Check 'ping' $r.Raw.Contains('"result":{}') $true
$r = Rpc $Agent 'tools/list'
$names = @($r.Json.result.tools | % name) | sort
Check 'tools/list 5 tools' ($names -join ',') 'get_secret,list_items,list_workspaces,read_note,run_with_secrets'
$bad = 0; foreach($t in $r.Json.result.tools){ if($t.inputSchema.type -ne 'object'){ $bad++ } }; Check 'tools have object inputSchema' $bad 0
$r = Rpc $Agent 'nosuch/method'; Check 'unknown method -32601' $r.Json.error.code -32601
$r = Mcp $Agent -Raw '{"jsonrpc":"2.0","method":"notifications/initialized"}'; Check 'notification -> 202' $r.Status 202; Check 'notification empty body' $r.Raw.Length 0
$r = Mcp $Agent -Raw '{"jsonrpc":"2.0","id":9,"result":{}}'; Check 'client response -> 202' $r.Status 202
foreach($m in 'GET','DELETE','PUT'){ $r = Mcp $Agent -Method $m; Check "$m /mcp -> 405" $r.Status 405 }
$r = Mcp $Agent -Method GET; Check 'GET Allow header' ($r.Headers['Allow'] -join '') 'POST'
$r = Mcp $Agent -Raw '{bad json'; Check 'invalid JSON -> 400 parse' "$($r.Status) $($r.Json.error.code)" '400 -32700'
$r = Mcp $Agent -Raw ''; Check 'empty body -> 400' $r.Status 400
$r = Mcp $Agent -Raw '[{"jsonrpc":"2.0","id":1,"method":"ping"},{"jsonrpc":"2.0","id":2,"method":"ping"}]'; Check 'batch refused' $r.Status 400
$r = Mcp $Agent -Raw '{"jsonrpc":"1.0","id":1,"method":"ping"}'; Check 'jsonrpc 1.0 refused' $r.Status 400
$r = Mcp $Agent -Raw '{"jsonrpc":"2.0","id":{"a":1},"method":"ping"}'; Check 'object id refused' $r.Status 400
$r = Mcp $Agent -Raw '{"jsonrpc":"2.0","id":"abc","method":"ping"}'; Check 'string id echoed' $r.Json.id 'abc'
$r = Mcp $Agent -Raw '{"jsonrpc":"2.0","id":1,"method":"tools/call","params":"x"}'; Check 'params string -> -32602' $r.Json.error.code -32602
$r = Mcp $Agent -Raw '"just a string"'; Check 'string body refused' $r.Status 400
$r = Mcp $Agent -Raw 'null'; Write-Host "info  body null -> $($r.Status) $($r.Raw)"
$r = Mcp $Agent -Raw ('{"jsonrpc":"2.0","id":1,"method":"ping","params":{"x":"' + ('A'*(1100*1024)) + '"}}'); Check 'oversized body (1.1MB) -> 413' $r.Status 413
$r = Mcp $Agent -Raw ('{"jsonrpc":"2.0","id":1,"method":"ping","params":{"x":"' + ('A'*(900*1024)) + '"}}'); Check '900KB body ok' $r.Status 200
$r = Rpc $Agent 'tools/call' @{name='nosuch';arguments=@{}}; Check 'unknown tool -32602' $r.Json.error.code -32602
$r = Rpc $Agent 'tools/call' @{arguments=@{}}; Check 'tools/call no name -32602' $r.Json.error.code -32602
$r = Rpc $Agent 'tools/call' @{name='list_items';arguments=@{workspace=5}}; Check 'wrong arg type -32602' $r.Json.error.code -32602
$r = Rpc $Agent 'tools/call' @{name='list_items'}; Check 'missing args -> tool error' $r.Json.result.isError $true
$r = Rpc $Agent 'tools/call' @{name='list_items';arguments=@{workspace='default';bogus=1}}; Write-Host "info  extra arg -> $($r.Json.result.isError) $($r.Raw.Substring(0,[Math]::Min(120,$r.Raw.Length)))"

Write-Host '--- Origin'
$r = Rpc $Agent 'ping' $null @{Origin='http://evil.example'}; Check 'Origin evil -> 403' $r.Status 403
$r = Rpc $Agent 'ping' $null @{Origin="http://127.0.0.1:$Port"}; Check 'Origin same host:port -> 200' $r.Status 200
$r = Rpc $Agent 'ping' $null @{Origin="http://127.0.0.1:1"}; Check 'Origin same host other port -> 403' $r.Status 403
$r = Rpc $Agent 'ping' $null @{Origin="http://localhost:$Port"}; Check 'Origin localhost (Host 127.0.0.1) -> 403' $r.Status 403
$r = Rpc $Agent 'ping' $null @{Origin='null'}; Check 'Origin null -> 403' $r.Status 403
$r = Rpc $Agent 'ping' $null @{Origin="http://127.0.0.1:$Port.evil.example"}; Check 'Origin suffix trick -> 403' $r.Status 403
$r = Rpc $Agent 'ping' $null @{Origin="http://evil.example#@127.0.0.1:$Port"}; Check 'Origin userinfo trick -> 403' $r.Status 403
$r = Rpc $Agent 'ping' $null @{Origin="https://127.0.0.1:$Port"}; Write-Host "info  Origin https same host:port -> $($r.Status)"
# Host header spoof: Host: evil.example + Origin: http://evil.example (attacker page after DNS rebinding) - note only
$r = Rpc $Agent 'ping' $null @{Origin='http://evil.example'; Host='evil.example'}; Write-Host "info  rebinding style (Host=Origin=evil.example) -> $($r.Status)"

Write-Host '--- list_workspaces / list_items'
$t = Tool $Agent 'list_workspaces' @{}
Check 'agent list_workspaces only default' (($t.S.workspaces | % name) -join ',') 'default'
Check 'agent access shows run' ($t.S.workspaces[0].access) 'run'
$t = Tool $Adm 'list_workspaces' @{}; Check 'admin sees 2 workspaces' (($t.S.workspaces | % name | sort) -join ',') 'default,other'
$t = Tool $Reader 'list_workspaces' @{}; Check 'reader sees default read' "$(($t.S.workspaces | % name) -join ',')/$($t.S.workspaces[0].access)" 'default/read'
$t = Tool $Agent 'list_items' @{workspace='default'}
$all = $t.Raw; foreach($k in $V.Keys){ if($V[$k].Length -ge 3 -and $all.Contains($V[$k])){ Write-Host "FAIL  list_items leaks $k"; $script:Fails += "leak $k" } }
CheckTrue 'list_items no plainConfigValue555' (-not $all.Contains('plainConfigValue555'))
CheckTrue 'list_items no note body' (-not $all.Contains('noteBodyTextXYZ'))
CheckTrue 'list_items has no "value" field' (-not ($all -match '"value"'))
Check 'list_items count' $t.S.count 10
$t = Tool $Agent 'list_items' @{workspace='default';tags=@('a')}; Check 'list_items tags=a' (($t.S.items | % key | sort) -join ',') 'CFG_PLAIN,SEC_A,SEC_EXPIRED,SEC_NL,SEC_QUOTE,SEC_SHORT,SEC_UNI'
$t = Tool $Agent 'list_items' @{workspace='default';tags=@('a','b')}; Check 'list_items tags=a,b AND' $t.S.count 0
$t = Tool $Agent 'list_items' @{workspace='default';type='note'}; Check 'list_items type=note' (($t.S.items | % key) -join ',') 'MY_NOTE'
$t = Tool $Agent 'list_items' @{workspace='default';type='bogus'}; Check 'list_items bad type -> isError' $t.IsError $true
$t = Tool $Agent 'list_items' @{workspace='other'}; Check 'agent cannot see other ws' $t.IsError $true; Check 'other ws msg same as nonexistent' $t.Text 'workspace not found'
$t2 = Tool $Agent 'list_items' @{workspace='nonexistent'}; Check 'nonexistent ws msg identical' $t2.Text $t.Text
$t = Tool $Reader 'list_items' @{workspace='other'}; Check 'reader cannot see other' $t.IsError $true

Write-Host '--- get_secret / read_note'
$t = Tool $Agent 'get_secret' @{workspace='default';key='SEC_A'}; Check 'run-only get_secret denied' $t.IsError $true
CheckTrue 'run-only get_secret no value in response' (-not $t.Raw.Contains($V.SEC_A))
$t = Tool $Agent 'read_note' @{workspace='default';title='MY_NOTE'}; Check 'run-only read_note denied' $t.IsError $true
CheckTrue 'run-only read_note no body' (-not $t.Raw.Contains('noteBodyTextXYZ'))
$t = Tool $Agent 'get_secret' @{workspace='other';key='SEC_OTHER'}; Check 'run-only get_secret other ws denied' $t.IsError $true
CheckTrue 'run-only other ws no value' (-not $t.Raw.Contains('otherWorkspaceSecret999'))
$t = Tool $Reader 'get_secret' @{workspace='default';key='SEC_A'}; Check 'reader get_secret ok' $t.S.value $V.SEC_A
$t = Tool $Reader 'get_secret' @{workspace='default';key='SEC_QUOTE'}; Check 'reader get_secret hostile value intact' $t.S.value $V.SEC_QUOTE
$t = Tool $Reader 'get_secret' @{workspace='default';key='SEC_UNI'}; Check 'reader get_secret unicode' $t.S.value $V.SEC_UNI
$t = Tool $Reader 'get_secret' @{workspace='default';key='MY_NOTE'}; Check 'get_secret on a note -> error' $t.IsError $true
$t = Tool $Reader 'get_secret' @{workspace='default';key='NOPE'}; Check 'get_secret missing key -> error' $t.IsError $true
$t = Tool $Reader 'get_secret' @{workspace='other';key='SEC_OTHER'}; Check 'reader get_secret other ws denied' $t.IsError $true
$t = Tool $Reader 'read_note' @{workspace='default';title='MY_NOTE'}; Check 'reader read_note ok' $t.S.text $NoteBody
$t = Tool $Reader 'read_note' @{workspace='default';title='SEC_A'}; Check 'read_note on secret -> error' $t.IsError $true
$t = Tool $Adm 'get_secret' @{workspace='other';key='SEC_OTHER'}; Check 'admin get_secret' $t.S.value $V.SEC_OTHER
$t = Tool $AdmRO 'get_secret' @{workspace='other';key='SEC_OTHER'}; Check 'admin read-only token get_secret' $t.S.value $V.SEC_OTHER
$t = Tool $Reader 'get_secret' @{workspace='default'}; Check 'get_secret no key -> error' $t.IsError $true

Write-Host '--- REST: run-only still blocked (acceptance cross-check)'
$r = Api GET '/api/v1/workspaces/default/items/SEC_A' $null $Agent; Check 'REST run-only item read 403' $r.Status 403

Write-Host '--- run_with_secrets (allow_run on, no allowlist)'
$ws = @{workspace='default'}
function Run($tok,$cmd,$extra=@{}){ $a=@{command=$cmd;workspace='default'}; foreach($k in $extra.Keys){ $a[$k]=$extra[$k] }; Tool $tok 'run_with_secrets' $a }
$exe = (Get-Command pwsh).Source
$t = Run $Agent 'cmd /c echo hello'; Check 'run echo ok' $t.S.exit_code 0; CheckTrue 'run echo stdout' ($t.S.stdout -match 'hello')
$t = Run $Agent 'cmd /c exit 7'; Check 'exit code 7' $t.S.exit_code 7
$t = Run $Agent 'cmd /c echo %SEC_A%'; Check 'echo secret redacted' ($t.S.stdout.Trim()) '[REDACTED:SEC_A]'
$t = Run $Agent 'cmd /c echo %SEC_A% 1>&2'; Check 'stderr secret redacted' ($t.S.stderr.Trim()) '[REDACTED:SEC_A]'
$t = Run $Agent 'cmd /c set'; $o=$t.S.stdout; CheckTrue 'set dump: no SEC_A value' (-not $o.Contains($V.SEC_A)); CheckTrue 'set dump has [REDACTED:SEC_A]' ($o.Contains('[REDACTED:SEC_A]')); CheckTrue 'set dump no SEC_B value' (-not $o.Contains($V.SEC_B)); CheckTrue 'set dump no SEC_QUOTE' (-not $o.Contains('rm -rf')); CheckTrue 'set dump no SEC_NONE' (-not $o.Contains($V.SEC_NONE)); CheckTrue 'set dump no unicode secret' (-not $o.Contains($V.SEC_UNI))
CheckTrue 'set dump: expired secret NOT injected' (-not $o.Contains('SEC_EXPIRED') -and -not $o.Contains('expiredSecretValue666'))
CheckTrue 'set dump: other workspace not injected' (-not $o.Contains('SEC_OTHER'))
CheckTrue 'set dump: note not injected' (-not $o.Contains('MY_NOTE'))
CheckTrue 'set dump: plain (non-sensitive) CFG_PLAIN injected' $o.Contains('CFG_PLAIN=plainConfigValue555')
$t = Run $Agent 'cmd /c set' @{tags=@('b')}; $o=$t.S.stdout; CheckTrue 'tags=b injects only SEC_B' ($o.Contains('SEC_B=') -or $o.Contains('[REDACTED:SEC_B]')); CheckTrue 'tags=b excludes SEC_A' (-not ($o -match 'SEC_A='))
$t = Run $Agent 'cmd /c set'; CheckTrue 'no ENVPIN_ var in child env' (-not ($t.S.stdout -match '(?im)^ENVPIN_')) $t.S.stdout; CheckTrue 'child env has PATH-ish vars' ($t.S.stdout -match '(?im)^(Path|SystemRoot)=')
$t = Run $Reader 'cmd /c echo hi'; Write-Host "info  reader (read-only grant) run -> isError=$($t.IsError) text=$($t.Text) exit=$($t.S.exit_code)"
$t = Run $Agent 'cmd /c echo hi' @{workspace='other'}; Check 'run in other ws denied' $t.IsError $true
$t = Tool $Agent 'run_with_secrets' @{command='cmd /c echo hi';workspace='nonexistent'}; Check 'run in nonexistent ws error' $t.IsError $true
$t = Tool $Agent 'run_with_secrets' @{command='cmd /c echo hi'}; Check 'run no workspace error' $t.IsError $true
$t = Run $Agent ''; Check 'empty command error' $t.IsError $true
$t = Run $Agent '   '; Check 'blank command error' $t.IsError $true
$t = Run $Agent 'nosuchbinary_xyz'; Check 'not found error' $t.IsError $true
$t = Run $Agent 'cmd /c echo hi' @{cwd='relative\dir'}; Check 'relative cwd rejected' $t.IsError $true
$t = Run $Agent 'cmd /c echo hi' @{cwd='C:\definitely\not\here'}; Check 'nonexistent cwd rejected' $t.IsError $true
$t = Run $Agent 'cmd /c echo hi' @{cwd="$QA\data\admin-token.txt"}; Check 'file as cwd rejected' $t.IsError $true
$t = Run $Agent 'cmd /c cd' @{cwd="$QA\work"}; Check 'cwd honoured' ($t.S.stdout.Trim()) "$QA\work"
foreach($bt in 0,601,-1,1.5,'5'){ $t = Tool $Agent 'run_with_secrets' @{command='cmd /c echo hi';workspace='default';timeout_s=$bt}; Write-Host "info  timeout_s=$bt -> isError=$($t.IsError) err=$($t.Err.code) $($t.Text)" }

Write-Host '--- cleanup check: server env var does not leak'
Write-Host "FAILS: $($script:Fails.Count) $($script:Fails -join '; ')"
$script:QAKeep = $QA
} finally { Stop-QA }

