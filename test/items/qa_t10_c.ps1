# QA T10 part C: notes add/edit with a fake editor (.cmd), temp-file hygiene.
param([Parameter(Mandatory)][string]$Exe, [int]$Port = 17762)
. "$PSScriptRoot\qa_t10_lib.ps1"
Start-QA $Exe $Port
try {
  $w = "$tmp\work"; $ttemp = "$tmp\clitemp"; New-Item -ItemType Directory -Force $w, $ttemp | Out-Null
  $off = @{ ENVPIN_SECURITY = "off" }
  # Fake editor: records what it saw, then replaces the file with %FAKE_BODY% (unless FAKE_FAIL / FAKE_NOOP)
  $ed = "$w\fake editor.cmd"   # path with a space on purpose
  @'
@echo off
echo %~1> "%FAKE_LOG%\path.txt"
type "%~1" > "%FAKE_LOG%\seen.txt"
icacls "%~1" > "%FAKE_LOG%\acl.txt"
if defined FAKE_HARDLINK ( if exist "%FAKE_LOG%\keep.txt" del "%FAKE_LOG%\keep.txt" )
if defined FAKE_HARDLINK mklink /H "%FAKE_LOG%\keep.txt" "%~1" > nul
if defined FAKE_FAIL exit /b 3
if defined FAKE_NOOP exit /b 0
if defined FAKE_EMPTY ( type nul > "%~1" & exit /b 0 )
copy /y "%FAKE_BODY%" "%~1" > nul
exit /b 0
'@ | Set-Content -Encoding ASCII $ed
  function Ed($args_, $body, [hashtable]$more = @{}) {
    $log = "$w\log"; Remove-Item $log -Recurse -Force -ea 0; New-Item -ItemType Directory $log | Out-Null
    if ($null -ne $body) { [IO.File]::WriteAllText("$w\body.txt", $body, (New-Object Text.UTF8Encoding($false))) }
    $e = @{ EDITOR = $ed; VISUAL = $null; FAKE_LOG = $log; FAKE_BODY = "$w\body.txt"; TEMP = $ttemp; TMP = $ttemp }
    foreach ($k in $more.Keys) { $e[$k] = $more[$k] }
    EnvCli $args_ $null $e
  }
  function Leftovers($needle) { @(Get-ChildItem $ttemp -Recurse -Force -File -ea 0 | ? { (Select-String -Path $_.FullName -Pattern $needle -SimpleMatch -Quiet) }) }

  $body1 = "# Runbook`nroot password: hunter2-is-here`nunicode: ü 日本語 😀`n`"quotes`" `$HOME ``tick`n"
  $r = Ed @("notes","add","Prod runbook","--tag","ops","--desc","the runbook") $body1
  Check "notes add code 0" ($r.Code -eq 0) "$($r.Out)$($r.Err)"; "  out: $($r.Out.Trim())"
  Check "notes add: editor saw empty file" ((Get-Item "$w\log\seen.txt").Length -le 4)
  $acl = Get-Content "$w\log\acl.txt" -Raw; "  ACL during edit: $($acl -replace '\s+',' ')"
  Check "temp file owner-only during edit (no Users/Everyone/Authenticated)" ($acl -notmatch 'BUILTIN\\Users|Everyone|Authenticated Users')
  $p = (Get-Content "$w\log\path.txt" -Raw).Trim(); "  temp path: $p"
  Check "temp file under %TEMP% and removed" ($p.StartsWith($ttemp) -and -not (Test-Path $p))
  Check "no leftover with note text" ((Leftovers "hunter2-is-here").Count -eq 0)
  Check "no leftover files at all" ((Get-ChildItem $ttemp -Force -File | Measure-Object).Count -eq 0)
  $j = (EnvCli @("secrets","get","Prod runbook","--json") $null $off).Out | ConvertFrom-Json
  Check "note stored exact body (LF)" ($j.value -ceq $body1) "got=[$($j.value)]"
  Check "note type/tags/desc" ($j.type -eq "note" -and ($j.tags -join ",") -eq "ops" -and $j.description -eq "the runbook")
  $r = EnvCli @("show"); "---- show ----"; $r.Out
  Check "show note row masked, type note" ($r.Out -match 'Prod runbook' -and $r.Out -match 'note' -and $r.Out -notmatch 'hunter2')
  $r = EnvCli @("show") $null $off; "---- show security off ----"; $r.Out
  Check "show security off: note row single line w/ ellipsis" (($r.Out -split "`n" | ? { $_ -match 'Prod runbook' }).Count -eq 1 -and $r.Out -notmatch 'hunter2')
  $r = EnvCli @("show","--type","note"); Check "show --type note" ($r.Out -match 'Prod runbook')
  $r = EnvCli @("show","--type","secret"); Check "show --type secret excludes note" ($r.Out -notmatch 'Prod runbook')
  $r = EnvCli @("show","--search","hunter2"); Check "search never matches note body" ($r.Out -match 'No items')
  $r = EnvCli @("show","--search","runbook"); Check "search matches note title/desc" ($r.Out -match 'Prod runbook')
  $r = EnvCli @("secrets","get","Prod runbook"); Check "get note masked" ($r.Out -notmatch 'hunter2' -and $r.Out -match '\*'); "  get note: $($r.Out.Trim())"
  $r = EnvCli @("secrets","get","Prod runbook") $null $off; Check "get note security off" ($r.Out -match 'hunter2-is-here')

  # --- add existing title
  $r = Ed @("notes","add","Prod runbook") "x`n"; Check "add existing -> error, editor not run" ($r.Code -ne 0 -and -not (Test-Path "$w\log\path.txt")) "$($r.Err)"; "  dup: $($r.Err.Trim())"
  # --- add where a secret has that key name
  $null = EnvCli @("secrets","set","A_SECRET","valuevaluevalue")
  $r = Ed @("notes","add","A_SECRET") "x`n"; Check "add over a secret -> error" ($r.Code -ne 0); "  add-over-secret: $($r.Err.Trim())"
  # --- editor failure
  $r = Ed @("notes","add","FailNote") "hunter2-fail`n" @{ FAKE_FAIL = "1" }
  Check "editor exit 3: error, not saved" ($r.Code -ne 0 -and (EnvCli @("secrets","get","FailNote")).Code -ne 0) "$($r.Out)$($r.Err)"; "  fail: $($r.Err.Trim())"
  Check "editor failure: temp gone" (-not (Test-Path (Get-Content "$w\log\path.txt" -Raw).Trim()) -and (Get-ChildItem $ttemp -Force -File | Measure-Object).Count -eq 0)
  # --- editor leaves empty / unchanged-empty
  $r = Ed @("notes","add","EmptyNote") $null @{ FAKE_EMPTY = "1" }; Check "empty content -> not saved" ($r.Code -ne 0 -and (EnvCli @("secrets","get","EmptyNote")).Code -ne 0) "$($r.Out)$($r.Err)"; "  empty: $($r.Err.Trim())"
  Check "empty: temp gone" ((Get-ChildItem $ttemp -Force -File | Measure-Object).Count -eq 0)
  $r = Ed @("notes","add","NoopNote") $null @{ FAKE_NOOP = "1" }; Check "editor no-op on add -> not saved" ($r.Code -ne 0 -and (EnvCli @("secrets","get","NoopNote")).Code -ne 0) "$($r.Out)$($r.Err)"
  $r = Ed @("notes","add","WsNote") "   `n`n  `t`n"; Check "whitespace-only -> not saved" ($r.Code -ne 0 -and (EnvCli @("secrets","get","WsNote")).Code -ne 0)
  # --- editor missing / bad
  $r = EnvCli @("notes","add","NoEditor") $null @{ EDITOR = "$w\does-not-exist.exe"; VISUAL = $null; TEMP = $ttemp; TMP = $ttemp }
  Check "missing editor friendly + temp gone" ($r.Code -ne 0 -and $r.Err -match 'editor' -and (Get-ChildItem $ttemp -Force -File | Measure-Object).Count -eq 0) "$($r.Err)"; "  noeditor: $($r.Err.Trim())"
  $r = EnvCli @("notes","add","BadQuote") $null @{ EDITOR = 'abc "unterminated'; VISUAL = $null; TEMP = $ttemp; TMP = $ttemp }
  Check "unterminated quote in EDITOR -> error" ($r.Code -ne 0 -and (Get-ChildItem $ttemp -Force -File | Measure-Object).Count -eq 0); "  badquote: $($r.Err.Trim())"
  # VISUAL takes precedence over EDITOR
  $r = Ed @("notes","add","VisNote") "visual body`n" @{ VISUAL = $ed; EDITOR = "$w\nonexistent.exe" }; Check "VISUAL wins over EDITOR" ($r.Code -eq 0) "$($r.Err)"
  # EDITOR with arguments (cmd /c ... )
  $r = Ed @("notes","add","ArgNote") "arg body`n" @{ EDITOR = "cmd /c `"`"$ed`"`"" }; "  EDITOR with args: code $($r.Code) $($r.Err.Trim())"
  # --- wiping: hardlink keeps the inode alive; after CLI exit its content must not be the note
  $r = Ed @("notes","add","WipeNote") "WIPE-ME-secret-text-1234567`n" @{ FAKE_HARDLINK = "1" }
  Check "wipe: note saved" ($r.Code -eq 0) "$($r.Err)"
  if (Test-Path "$w\log\keep.txt") {
    $kept = [IO.File]::ReadAllBytes("$w\log\keep.txt"); $txt = [Text.Encoding]::UTF8.GetString($kept)
    Check "wipe: surviving hardlink content zeroed (not note text)" ($txt -notmatch 'WIPE-ME' -and ($kept | ? { $_ -ne 0 }).Count -eq 0) "len=$($kept.Length) text=[$txt]"
  } else { Check "wipe: hardlink created (harness)" $false }
  # --- notes edit
  $r = Ed @("notes","edit","Prod runbook") "# Runbook v2`nupdated`n"
  Check "edit code 0 -> version 2" ($r.Code -eq 0 -and $r.Out -match 'version 2') "$($r.Out)$($r.Err)"; "  edit out: $($r.Out.Trim())"
  $seen = [IO.File]::ReadAllText("$w\log\seen.txt"); Check "edit: editor saw current body" ($seen -match 'hunter2-is-here' -and $seen -match 'ü') "seen=[$seen]"
  Check "edit: temp gone, no leftovers" ((Get-ChildItem $ttemp -Force -File | Measure-Object).Count -eq 0)
  $j = (EnvCli @("secrets","get","Prod runbook","--json") $null $off).Out | ConvertFrom-Json
  Check "edit kept tags/desc, new body" (($j.tags -join ",") -eq "ops" -and $j.description -eq "the runbook" -and $j.value -ceq "# Runbook v2`nupdated`n") ($j | ConvertTo-Json -Compress)
  $r = EnvCli @("secrets","history","Prod runbook") $null $off; "---- note history ----"; $r.Out
  $r = EnvCli @("secrets","rollback","Prod runbook","--version","1"); Check "note rollback" ($r.Code -eq 0)
  Check "note rolled back content" ((EnvCli @("secrets","get","Prod runbook") $null $off).Out -match 'hunter2-is-here')
  # no change
  $r = Ed @("notes","edit","Prod runbook") $null @{ FAKE_NOOP = "1" }; Check "edit no change -> not saved msg, exit 0" ($r.Code -eq 0 -and $r.Out -match 'No changes') "$($r.Out)$($r.Err)"
  $v = ((EnvCli @("secrets","history","Prod runbook","--json")).Out | ConvertFrom-Json).versions.Count
  Check "edit no change: no new version" ($v -eq 3) "versions=$v"
  # edit with tag
  $r = Ed @("notes","edit","Prod runbook","--tag","ops","--tag","docs") $null @{ FAKE_NOOP = "1" }; $j = (EnvCli @("secrets","get","Prod runbook","--json")).Out | ConvertFrom-Json
  Check "edit --tag replaces tags (metadata-only edit saved)" (($j.tags -join ",") -eq "ops,docs") ($j | ConvertTo-Json -Compress)
  # CRLF / BOM editor output (Notepad style)
  [IO.File]::WriteAllText("$w\body.txt", "line one`r`nline two`r`n", (New-Object Text.UTF8Encoding($true)))
  $r = Ed @("notes","edit","Prod runbook") $null; $j = (EnvCli @("secrets","get","Prod runbook","--json") $null $off).Out | ConvertFrom-Json
  Check "CRLF+BOM normalized on save" ($j.value -ceq "line one`nline two`n") ("[" + ($j.value -replace "`r","\r" -replace "`n","\n") + "]")
  # edit errors
  $r = Ed @("notes","edit","Nope note") "x`n"; Check "edit missing -> friendly" ($r.Code -ne 0 -and $r.Err -match 'not found'); "  edit missing: $($r.Err.Trim())"
  $r = Ed @("notes","edit","A_SECRET") "x`n"; Check "edit secret -> error" ($r.Code -ne 0); "  edit secret: $($r.Err.Trim())"
  $r = EnvCli @("notes","edit"); Check "edit no args -> error" ($r.Code -ne 0)
  $r = EnvCli @("notes","add"); Check "add no args -> error" ($r.Code -ne 0)
  # multi-word title without quotes
  $r = Ed @("notes","add","multi","word","title") "mw body`n"; "  multiword: code $($r.Code) $($r.Out.Trim()) $($r.Err.Trim())"
  # --json
  $r = Ed @("notes","add","JsonNote","--json") "jsonbody-xyz-123`n"; Check "notes add --json valid, no body" ($r.Code -eq 0 -and $r.Out -notmatch 'jsonbody-xyz' -and ($r.Out | ConvertFrom-Json).key -eq "JsonNote") "$($r.Out)$($r.Err)"
  $r = Ed @("notes","edit","JsonNote","--json") "jsonbody2-xyz-123`n"; Check "notes edit --json valid, no body" ($r.Code -eq 0 -and $r.Out -notmatch 'jsonbody2' -and ($r.Out | ConvertFrom-Json).key -eq "JsonNote") "$($r.Out)$($r.Err)"
  $r = Ed @("notes","edit","JsonNote","--json") $null @{ FAKE_NOOP = "1" }; Check "notes edit no change --json valid" (($r.Out | ConvertFrom-Json).changed -eq $false) $r.Out
  # --workspace
  $null = EnvCli @("workspace","new","dev")
  $r = Ed @("notes","add","DevNote","-w","dev") "dev body`n"; Check "notes add --workspace dev" ($r.Code -eq 0 -and (EnvCli @("secrets","get","DevNote","-w","dev")).Code -eq 0 -and (EnvCli @("secrets","get","DevNote")).Code -ne 0)
  $r = Ed @("notes","edit","DevNote","-w","dev") "dev body 2`n"; Check "notes edit --workspace dev" ($r.Code -eq 0)
  $r = Ed @("notes","add","X","-w","nosuch") "x`n"; Check "notes add nonexistent workspace" ($r.Code -ne 0 -and -not (Test-Path "$w\log\path.txt")) "$($r.Err)"; "  note nows: $($r.Err.Trim())"
  # 1MB+ note body
  $r = Ed @("notes","add","BigNote") ("n" * 1048577); Check "oversized note rejected cleanly, temp gone" ($r.Code -ne 0 -and $r.Err.Length -lt 500 -and (Get-ChildItem $ttemp -Force -File | Measure-Object).Count -eq 0) "$($r.Err)"; "  bignote: $($r.Err.Trim())"
  # read-only / run-only tokens on notes
  $ro = ((EnvCli @("token","create","--user","admin","--read-only","--json")).Out | ConvertFrom-Json).token
  $run = ((EnvCli @("token","create","--user","admin","--run-only","--json")).Out | ConvertFrom-Json).token
  $r = Ed @("notes","edit","Prod runbook") "ro attempt`n" @{ ENVPIN_TOKEN = $ro }; Check "read-only notes edit denied, temp gone" ($r.Code -ne 0 -and (Get-ChildItem $ttemp -Force -File | Measure-Object).Count -eq 0) "$($r.Out)$($r.Err)"; "  ro edit: $($r.Err.Trim())"
  $r = Ed @("notes","add","RoNote") "ro attempt`n" @{ ENVPIN_TOKEN = $ro }; Check "read-only notes add denied, nothing saved" ($r.Code -ne 0 -and (EnvCli @("secrets","get","RoNote")).Code -ne 0); "  ro add: $($r.Err.Trim())"
  $r = Ed @("notes","edit","Prod runbook") "run attempt`n" @{ ENVPIN_TOKEN = $run }; Check "run-only notes edit: no body to editor" ($r.Code -ne 0 -and -not (Test-Path "$w\log\seen.txt")) "$($r.Out)$($r.Err)"
  # server-side: note text not on disk in clear
  $dd = "$env:APPDATA\envpin"; $hits = Get-ChildItem $dd -Recurse -File | ? { (Select-String -Path $_.FullName -Pattern 'hunter2-is-here','jsonbody-xyz' -SimpleMatch -Quiet) }
  Check "no clear note text in server data" (-not $hits) ($hits.FullName -join ",")
} finally {
  Stop-QA
}
if ($script:fail) { "$($script:fail) check(s) failed"; exit 1 } else { "all passed" }
