# QA T10 part A: secrets, masking, show, history/rollback, tokens, hostile values, generate.
# Usage: powershell -File test\items\qa_t10_a.ps1 -Exe <ep.exe> [-Port 17760]
param([Parameter(Mandatory)][string]$Exe, [int]$Port = 17760)
. "$PSScriptRoot\qa_t10_lib.ps1"
Start-QA $Exe $Port
try {
  $E = [char]27
  # ---- set / get basics
  $r = EnvCli @("secrets","set","DB_PASSWORD","s3cretpassword12","--tag","backend","--tag","postgres","--desc","Main DB")
  Check "set create code 0" ($r.Code -eq 0) $r.Err; "  out: $($r.Out.Trim())"
  Check "set does not echo value" (($r.Out + $r.Err) -notmatch 's3cretpassword12')
  $r = EnvCli @("secrets","get","DB_PASSWORD"); Check "get masked 15 chars" ($r.Out.Trim() -ceq "s3cr********") $r.Out
  # boundary: 11 chars fully masked, 12 chars shows 4
  $null = EnvCli @("secrets","set","K11","abcdefghijk"); $null = EnvCli @("secrets","set","K12","abcdefghijkl")
  $r11 = (EnvCli @("secrets","get","K11")).Out.Trim(); $r12 = (EnvCli @("secrets","get","K12")).Out.Trim()
  "  11 chars -> '$r11'   12 chars -> '$r12'"
  Check "11 chars fully masked (no prefix)" ($r11 -notmatch 'abcd' -and $r11 -match '\*') 
  Check "12 chars -> first4+********" ($r12 -ceq "abcd********")
  # unicode: 12 runes (multi-byte) -> first 4 runes ; 11 runes of multibyte (>=12 bytes) -> fully masked
  $null = EnvCli @("secrets","set","U12","ÄÖÜß日本語한국어аб"); $null = EnvCli @("secrets","set","U11","ÄÖÜß日本語한국어а")
  $u12 = (EnvCli @("secrets","get","U12")).Out.Trim(); $u11 = (EnvCli @("secrets","get","U11")).Out.Trim()
  "  unicode 12 runes -> '$u12'   11 runes -> '$u11'"
  Check "unicode 12 runes -> 4 runes + stars" ($u12 -ceq "ÄÖÜß********")
  Check "unicode 11 runes fully masked" ($u11 -notmatch 'Ä' -and $u11 -match '\*')
  # emoji (surrogate pairs): 12 runes
  $null = EnvCli @("secrets","set","EMO12","😀😀😀😀abcdefgh"); $em = (EnvCli @("secrets","get","EMO12")).Out.Trim()
  "  emoji 12 runes -> '$em'"; Check "emoji prefix is 4 whole runes (no broken surrogate)" ($em -ceq "😀😀😀😀********")
  # non-sensitive
  $r = EnvCli @("secrets","set","LOG_LEVEL","debug","--plain","--tag","backend"); Check "set --plain" ($r.Code -eq 0) $r.Err
  Check "get plain in clear" ((EnvCli @("secrets","get","LOG_LEVEL")).Out.Trim() -ceq "debug")
  # security off
  $off = @{ ENVPIN_SECURITY = "off" }
  $r = EnvCli @("secrets","get","DB_PASSWORD") $null $off; Check "security off get clear" ($r.Out.Trim() -ceq "s3cretpassword12") $r.Out
  $r = EnvCli @("show") $null $off; Check "security off show clear" ($r.Out -match 's3cretpassword12') 
  $r = EnvCli @("secrets","get","DB_PASSWORD","--json") $null $off; "  json off: $($r.Out.Trim())"
  Check "security off json clear" ($r.Out -match 's3cretpassword12')
  $r = EnvCli @("secrets","get","DB_PASSWORD") $null @{ ENVPIN_SECURITY = "OFF" }; "  SECURITY=OFF(upper) -> $($r.Out.Trim())"
  $r = EnvCli @("secrets","get","DB_PASSWORD") $null @{ ENVPIN_SECURITY = "on" }; Check "security on masked" ($r.Out.Trim() -ceq "s3cr********")
  $r = EnvCli @("secrets","get","DB_PASSWORD") $null @{ ENVPIN_SECURITY = "0" }; Check "security=0 stays masked" ($r.Out.Trim() -ceq "s3cr********")
  # json masked
  $r = EnvCli @("secrets","get","DB_PASSWORD","--json"); $j = $r.Out | ConvertFrom-Json
  Check "get --json masked value" ($j.value -ceq "s3cr********" -and $r.Out -notmatch 's3cretpassword12') $r.Out
  "  json: $($r.Out.Trim())"
  # show table
  $r = EnvCli @("show"); "---- show ----"; $r.Out
  Check "show header" ($r.Out -match 'KEY\s+VALUE\s+TYPE\s+TAGS')
  Check "show no clear value" ($r.Out -notmatch 's3cretpassword12' -and $r.Out -notmatch 'abcdefghijkl')
  Check "show plain in clear" ($r.Out -match 'LOG_LEVEL\s+debug\s+secret\s+backend')
  $r = EnvCli @("show","--json"); Check "show --json no clear" ($r.Out -notmatch 's3cretpassword12' -and $r.Code -eq 0) ; $null = $r.Out | ConvertFrom-Json
  # filters
  $r = EnvCli @("show","--tag","backend","--tag","postgres"); Check "tags AND" ($r.Out -match 'DB_PASSWORD' -and $r.Out -notmatch 'LOG_LEVEL')
  $r = EnvCli @("show","--tag","backend"); Check "single tag" ($r.Out -match 'DB_PASSWORD' -and $r.Out -match 'LOG_LEVEL')
  $r = EnvCli @("show","--type","note"); "  type note: $($r.Out.Trim())"; Check "type note none" ($r.Out -match 'No items')
  $r = EnvCli @("show","--type","secret","--tag","backend"); Check "type secret + tag" ($r.Out -match 'DB_PASSWORD')
  $r = EnvCli @("show","--type","bogus"); Check "bad --type -> error" ($r.Code -ne 0) "$($r.Out)$($r.Err)"; "  bogus type: $($r.Err.Trim())"
  $r = EnvCli @("show","--search","main db"); Check "search matches description (case-insens)" ($r.Out -match 'DB_PASSWORD') $r.Out
  $r = EnvCli @("show","--search","s3cretpassword12"); Check "search never matches values" ($r.Out -notmatch 'DB_PASSWORD' -and $r.Out -match 'No items') $r.Out
  $r = EnvCli @("show","--search","debug"); Check "search never matches plain values" ($r.Out -match 'No items') $r.Out
  $r = EnvCli @("show","--search","postgres"); Check "search matches tags" ($r.Out -match 'DB_PASSWORD')
  $r = EnvCli @("show","--search","LOG_"); Check "search matches key" ($r.Out -match 'LOG_LEVEL')
  # expiry
  $r = EnvCli @("secrets","set","EXP_FUTURE","expirefuture123","--expires","2099-12-31"); Check "set --expires future" ($r.Code -eq 0) $r.Err
  $r = EnvCli @("secrets","set","EXP_PAST","expirepast12345","--expires","2020-01-01"); Check "set --expires past warns" ($r.Code -eq 0 -and $r.Err -match 'past') "$($r.Err)"
  $today = (Get-Date).ToUniversalTime().ToString("yyyy-MM-dd")
  $r = EnvCli @("secrets","set","EXP_TODAY","expiretoday1234","--expires",$today); Check "set --expires today (valid through)" ($r.Code -eq 0 -and $r.Err -notmatch 'past') "$($r.Err)"
  $r = EnvCli @("secrets","set","EXP_BAD","expirebad123456","--expires","31/12/2027"); Check "bad --expires rejected" ($r.Code -ne 0); "  bad expires: $($r.Err.Trim())"
  $r = EnvCli @("secrets","set","EXP_RFC","expirerfc123456","--expires","2099-01-31T18:00:00Z"); Check "set --expires RFC3339" ($r.Code -eq 0) $r.Err
  $r = EnvCli @("show"); "---- show (expiry) ----"; $r.Out
  Check "future expiry shown" ($r.Out -match 'EXP_FUTURE.*2099-12-31' -and $r.Out -notmatch 'EXP_FUTURE.*expired')
  Check "past expiry flagged" ($r.Out -match 'EXP_PAST.*2020-01-01 \(expired\)')
  Check "today not flagged expired" ($r.Out -notmatch "EXP_TODAY.*expired")
  Check "rfc expiry shown" ($r.Out -match 'EXP_RFC.*2099-01-31 18:00Z')
  $r = EnvCli @("secrets","get","EXP_PAST"); Check "get expired warns on stderr" ($r.Err -match 'expired' -and $r.Code -eq 0) "$($r.Err)"
  $r = EnvCli @("secrets","get","EXP_FUTURE","--json"); $j = $r.Out | ConvertFrom-Json; "  json expires_at: $($j.expires_at)"
  # value-only update keeps metadata
  $r = EnvCli @("secrets","set","DB_PASSWORD","newerpassword123"); Check "update value code" ($r.Code -eq 0 -and $r.Out -match 'Updated.*version 2') "$($r.Out)$($r.Err)"
  $j = (EnvCli @("secrets","get","DB_PASSWORD","--json")).Out | ConvertFrom-Json
  Check "value-only update keeps tags/desc" (($j.tags -join ",") -eq "backend,postgres" -and $j.description -eq "Main DB") ($j | ConvertTo-Json -Compress)
  $null = EnvCli @("secrets","set","EXP_FUTURE","expirefuture456"); $j = (EnvCli @("secrets","get","EXP_FUTURE","--json")).Out | ConvertFrom-Json
  Check "value-only update keeps expiry" ($j.expires_at -match '2100-01-01|2099-12-31') "$($j.expires_at)"
  $null = EnvCli @("secrets","set","LOG_LEVEL","info"); Check "value-only update keeps plain" ((EnvCli @("secrets","get","LOG_LEVEL")).Out.Trim() -ceq "info")
  $null = EnvCli @("secrets","set","DB_PASSWORD","thirdpassword123","--desc","") ; $j = (EnvCli @("secrets","get","DB_PASSWORD","--json")).Out | ConvertFrom-Json
  Check "--desc '' clears desc, keeps tags" (-not $j.description -and ($j.tags -join ",") -eq "backend,postgres")
  $null = EnvCli @("secrets","set","EXP_FUTURE","expirefuture789","--expires",""); $j = (EnvCli @("secrets","get","EXP_FUTURE","--json")).Out | ConvertFrom-Json
  Check "--expires '' clears expiry" ($null -eq $j.expires_at) "$($j.expires_at)"
  $null = EnvCli @("secrets","set","LOG_LEVEL","info2","--plain=false"); Check "--plain=false -> sensitive again" ((EnvCli @("secrets","get","LOG_LEVEL")).Out.Trim() -match '\*')
  # history / rollback
  $r = EnvCli @("secrets","history","DB_PASSWORD"); "---- history ----"; $r.Out
  Check "history masked" ($r.Out -notmatch 'newerpassword|thirdpassword|s3cretpassword') 
  Check "history 3 versions" (([regex]::Matches($r.Out, '(?m)^\d+\s').Count) -eq 3)
  $r = EnvCli @("secrets","history","DB_PASSWORD","--json"); Check "history json no clear" ($r.Out -notmatch 'newerpassword|thirdpassword|s3cretpassword') ; $r.Out
  $r = EnvCli @("secrets","history","DB_PASSWORD") $null $off; Check "history security off shows clear" ($r.Out -match 's3cretpassword12' -and $r.Out -match 'thirdpassword123') $r.Out
  $r = EnvCli @("secrets","rollback","DB_PASSWORD","--version","1"); Check "rollback v1 -> new version 4" ($r.Code -eq 0 -and $r.Out -match 'now version 4') "$($r.Out)$($r.Err)"
  Check "rollback no value echo" ($r.Out -notmatch 's3cretpassword')
  Check "rollback restored value" ((EnvCli @("secrets","get","DB_PASSWORD") $null $off).Out.Trim() -ceq "s3cretpassword12")
  $r = EnvCli @("secrets","history","DB_PASSWORD"); Check "history has 4 versions after rollback" (([regex]::Matches($r.Out, '(?m)^\d+\s').Count) -eq 4)
  $r = EnvCli @("secrets","rollback","DB_PASSWORD","--version","99"); Check "rollback missing version friendly error" ($r.Code -ne 0 -and $r.Err.Length -gt 0); "  rb99: $($r.Err.Trim())"
  $r = EnvCli @("secrets","rollback","DB_PASSWORD"); Check "rollback without --version errors" ($r.Code -ne 0); "  nov: $($r.Err.Trim())"
  $r = EnvCli @("secrets","rollback","DB_PASSWORD","--version","0"); Check "rollback --version 0 errors" ($r.Code -ne 0); "  v0: $($r.Err.Trim())"
  $r = EnvCli @("secrets","rollback","DB_PASSWORD","--version","-1"); Check "rollback --version -1 errors" ($r.Code -ne 0)
  $r = EnvCli @("secrets","rollback","NOPE_KEY","--version","1"); Check "rollback missing key friendly" ($r.Code -ne 0); "  rbnokey: $($r.Err.Trim())"
  $r = EnvCli @("secrets","history","NOPE_KEY"); Check "history missing key friendly" ($r.Code -ne 0); "  histnokey: $($r.Err.Trim())"
  # delete
  $r = EnvCli @("secrets","delete","K11") "n`n"; Check "delete 'n' aborts, still there" ($r.Code -ne 0 -and (EnvCli @("secrets","get","K11")).Code -eq 0) "$($r.Out)$($r.Err)"; "  del n: out=$($r.Out.Trim()) err=$($r.Err.Trim())"
  $r = EnvCli @("secrets","delete","K11") "y`n"; Check "delete 'y' deletes" ($r.Code -eq 0 -and (EnvCli @("secrets","get","K11")).Code -ne 0) "$($r.Out)$($r.Err)"
  $r = EnvCli @("secrets","delete","K12","--yes"); Check "delete --yes" ($r.Code -eq 0)
  $r = EnvCli @("secrets","delete","K12","--yes"); Check "delete missing -> error" ($r.Code -ne 0); "  del missing: $($r.Err.Trim())"
  $r = EnvCli @("secrets","delete","U11") $null; Check "delete with closed stdin does not delete" ($r.Code -ne 0 -and (EnvCli @("secrets","get","U11")).Code -eq 0) "$($r.Out)$($r.Err)"
  $r = EnvCli @("secrets","delete","U11","--json","--yes"); Check "delete --json" ($r.Out -match '"deleted"')
  # hidden prompt via piped stdin
  $r = EnvCli @("secrets","set","PIPED_KEY") "pipedvalue123456`n"; Check "set no value reads stdin" ($r.Code -eq 0) "$($r.Out)$($r.Err)"; "  prompt out: [$($r.Out.Trim())] err: [$($r.Err.Trim())]"
  Check "piped value stored" ((EnvCli @("secrets","get","PIPED_KEY") $null $off).Out.Trim() -ceq "pipedvalue123456")
  Check "prompt text did not echo value" (($r.Out + $r.Err) -notmatch 'pipedvalue123456')
  $r = EnvCli @("secrets","set","PIPED_EMPTY") ""; Check "empty stdin -> nothing saved" ($r.Code -ne 0 -and (EnvCli @("secrets","get","PIPED_EMPTY")).Code -ne 0) "$($r.Out)$($r.Err)"; "  empty: $($r.Err.Trim())"
  $r = EnvCli @("secrets","set","PIPED_EMPTY2","") ; Check "empty arg value -> nothing saved" ($r.Code -ne 0) "$($r.Out)$($r.Err)"
  # invalid keys
  foreach ($k in @("1ABC","A-B","A B","", "A.B", ("K" * 257))) { $r = EnvCli @("secrets","set",$k,"valuevaluevalue"); Check "invalid key '$($k.Substring(0,[Math]::Min(8,$k.Length)))' rejected" ($r.Code -ne 0) "$($r.Out)$($r.Err)" }
  $r = EnvCli @("secrets","set"); Check "set missing args -> error" ($r.Code -ne 0)
  $r = EnvCli @("secrets","get"); Check "get missing args -> error" ($r.Code -ne 0)
  $r = EnvCli @("secrets","get","NOPE_KEY"); Check "get missing key friendly" ($r.Code -ne 0 -and $r.Err -match 'not found'); "  get missing: $($r.Err.Trim())"
  # oversize
  $big = "x" * 70000; $r = EnvCli @("secrets","set","BIG_KEY","-") $big; "  big via arg: code $($r.Code)"
  $r = EnvCli @("secrets","set","BIG2") $big; Check "oversized stdin value: clean outcome" ($r.Code -eq 0 -or $r.Err.Length -gt 0); "  big stdin: code $($r.Code) $($r.Err.Trim())"
  $r = EnvCli @("secrets","set","LONGDESC","valuevaluevalue","--desc",("d"*501)); Check "desc >500 rejected" ($r.Code -ne 0); "  longdesc: $($r.Err.Trim())"
  # --workspace
  $null = EnvCli @("workspace","new","dev")
  $r = EnvCli @("secrets","set","DEV_KEY","devvaluedevvalue","-w","dev"); Check "set --workspace dev" ($r.Code -eq 0 -and $r.Out -match '"dev"') "$($r.Out)$($r.Err)"
  Check "get in default doesn't see dev key" ((EnvCli @("secrets","get","DEV_KEY")).Code -ne 0)
  Check "get --workspace dev" ((EnvCli @("secrets","get","DEV_KEY","--workspace","dev")).Out.Trim() -ceq "devv********")
  Check "show --workspace dev" ((EnvCli @("show","-w","dev")).Out -match 'DEV_KEY')
  $r = EnvCli @("secrets","get","DEV_KEY","-w","nosuchws"); Check "nonexistent workspace friendly" ($r.Code -ne 0); "  nows: $($r.Err.Trim())"
  $r = EnvCli @("secrets","set","X_KEY","valuevaluevalue","-w","nosuchws"); Check "set nonexistent workspace friendly" ($r.Code -ne 0); "  nows set: $($r.Err.Trim())"
  # --json on write commands
  foreach ($c in @(@("secrets","set","J_KEY","jsonvaluejsonvalue","--json"),@("secrets","history","J_KEY","--json"),@("secrets","rollback","J_KEY","--version","1","--json"),@("show","--json"),@("generate","--json"))) {
    $r = EnvCli $c; $ok = $true; try { $null = $r.Out | ConvertFrom-Json } catch { $ok = $false }
    Check ("json valid: " + ($c -join ' ')) ($ok -and $r.Code -eq 0) "$($r.Out)$($r.Err)"
    if ($c[0] -ne "generate") { Check ("json no clear value: " + ($c -join ' ')) ($r.Out -notmatch 'jsonvaluejsonvalue') }
  }
  # server-side: DB file has no cleartext?
  $dd = "$env:APPDATA\envpin"; $hits = Get-ChildItem $dd -Recurse -File | ? { (Select-String -Path $_.FullName -Pattern 's3cretpassword12','pipedvalue123456' -SimpleMatch -Quiet) }
  Check "no clear values on disk (server data)" (-not $hits) ($hits.FullName -join ",")
  $hits = Get-ChildItem $tmp -File -ea 0 | ? { (Select-String -Path $_.FullName -Pattern 's3cretpassword12','pipedvalue123456' -SimpleMatch -Quiet) }
  Check "no clear values in server stdout/stderr/client cfg" (-not $hits) ($hits.FullName -join ",")
} finally {
  Stop-QA
}
if ($script:fail) { "$($script:fail) check(s) failed"; exit 1 } else { "all passed" }
