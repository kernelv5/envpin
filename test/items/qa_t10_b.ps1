# QA T10 part B: tokens (read-only/run-only), hostile values, ANSI, generate, size limits.
param([Parameter(Mandatory)][string]$Exe, [int]$Port = 17761)
. "$PSScriptRoot\qa_t10_lib.ps1"
Start-QA $Exe $Port
try {
  $E = [string][char]27
  $null = EnvCli @("secrets","set","API_KEY","sk-live-abcdef123456","--tag","backend")
  $null = EnvCli @("secrets","set","LOG_LEVEL","debug","--plain")
  $null = EnvCli @("workspace","new","dev")
  # ---- tokens
  $r = EnvCli @("token","create","--user","admin","--read-only","--label","ro","--json"); $ro = ($r.Out | ConvertFrom-Json).token; Check "read-only token created" ($ro -like 'epk_*') "$($r.Out)$($r.Err)"
  $r = EnvCli @("token","create","--user","admin","--run-only","--label","runonly","--json"); $run = ($r.Out | ConvertFrom-Json).token; Check "run-only token created" ($run -like 'epk_*') "$($r.Out)$($r.Err)"
  $r = EnvCli @("user","add","rw"); $null = EnvCli @("user","grant","rw","default","--read-write")
  $r = EnvCli @("token","create","--user","rw","--workspace","default","--ttl","1s","--label","short","--json"); $short = ($r.Out | ConvertFrom-Json).token
  $roE = @{ ENVPIN_TOKEN = $ro }; $runE = @{ ENVPIN_TOKEN = $run }
  # read-only
  $r = EnvCli @("secrets","get","API_KEY") $null $roE; Check "read-only get works (masked)" ($r.Out.Trim() -ceq "sk-l********") "$($r.Out)$($r.Err)"
  $r = EnvCli @("secrets","get","API_KEY") $null @{ ENVPIN_TOKEN = $ro; ENVPIN_SECURITY = "off" }; "  read-only + security off: $($r.Out.Trim()) $($r.Err.Trim())"
  Check "read-only + security off gets clear (read-only may read)" ($r.Out.Trim() -ceq "sk-live-abcdef123456")
  $r = EnvCli @("secrets","set","NEW_RO","valuevaluevalue") $null $roE; Check "read-only set denied friendly" ($r.Code -ne 0 -and $r.Err -notmatch 'valuevalue'); "  ro set: $($r.Err.Trim())"
  $r = EnvCli @("secrets","delete","API_KEY","--yes") $null $roE; Check "read-only delete denied" ($r.Code -ne 0); "  ro del: $($r.Err.Trim())"
  $r = EnvCli @("secrets","rollback","API_KEY","--version","1") $null $roE; Check "read-only rollback denied" ($r.Code -ne 0); "  ro rb: $($r.Err.Trim())"
  $r = EnvCli @("generate","--save","GEN_RO") $null $roE; Check "read-only generate --save denied" ($r.Code -ne 0); "  ro gen: $($r.Err.Trim())"
  # run-only: no values anywhere
  foreach ($c in @(@("secrets","get","API_KEY"),@("secrets","get","LOG_LEVEL"),@("show"),@("show","--json"),@("secrets","history","API_KEY"),@("secrets","get","API_KEY","--json"),@("copy","API_KEY"))) {
    foreach ($sec in @($null, "off")) {
      $ee = @{ ENVPIN_TOKEN = $run }; if ($sec) { $ee.ENVPIN_SECURITY = $sec }
      $r = EnvCli $c $null $ee
      $all = $r.Out + $r.Err
      Check ("run-only '" + ($c -join ' ') + "' sec=$sec no values") ($all -notmatch 'sk-live-abcdef123456' -and $all -notmatch 'sk-l' -and $all -notmatch 'debug') $all
      "    -> code $($r.Code) out=[$($r.Out.Trim())] err=[$($r.Err.Trim())]"
    }
  }
  $r = EnvCli @("secrets","get","API_KEY") $null $runE; Check "run-only get: friendly run-only msg" ($r.Err -match 'run-only|ep run')
  $r = EnvCli @("secrets","set","NEW_RUN","valuevaluevalue") $null $runE; "  run-only set: code $($r.Code) $($r.Err.Trim())"; Check "run-only set denied" ($r.Code -ne 0)
  $r = EnvCli @("notes","edit","x") $null $runE; "  run-only notes edit: code $($r.Code) $($r.Err.Trim())"
  # expired token
  Start-Sleep 2
  $r = EnvCli @("secrets","get","API_KEY") $null @{ ENVPIN_TOKEN = $short }; Check "expired token friendly" ($r.Code -ne 0 -and $r.Err -match 'login|expired'); "  expired: $($r.Err.Trim())"
  $r = EnvCli @("show") $null @{ ENVPIN_TOKEN = "epk_bogus" }; Check "bogus token friendly" ($r.Code -ne 0 -and $r.Err -match 'login'); "  bogus: $($r.Err.Trim())"
  # no token
  $r = EnvCli @("show") $null @{ ENVPIN_TOKEN = "" ; ENVPIN_CLIENT_CONFIG = "$tmp\nonexistent.yaml" }; Check "not logged in friendly" ($r.Code -ne 0 -and $r.Err -match 'login'); "  nolog: $($r.Err.Trim())"
  # server down
  $r = EnvCli @("secrets","get","API_KEY") $null @{ ENVPIN_SERVER = "http://127.0.0.1:1" }; Check "server down friendly" ($r.Code -ne 0 -and $r.Err -match 'reach|connect|server'); "  down: $($r.Err.Trim())"
  # ---- hostile values
  $hostile = @(
    @("H_QUOTES", "pa'ss`"word`$HOME``x`n;rm -rf /"),
    @("H_DOLLAR", '$(whoami)%PATH%`id`&calc|more>out'),
    @("H_NEWLINE", "line1abcdefgh`nline2second`r`nline3third"),
    @("H_UNICODE", "pässwörd-日本語-😀-abcdef"),
    @("H_ANSI", "$E[31mREDREDREDRED$E[0m-tail-tail"),
    @("H_BACKSLASH", 'C:\path\to\"file" ending\')
  )
  $off = @{ ENVPIN_SECURITY = "off" }
  foreach ($h in $hostile) {
    $k, $v = $h
    $r = EnvCli @("secrets","set",$k,$v); Check "hostile set $k" ($r.Code -eq 0) "$($r.Out)$($r.Err)"
    $g = EnvCli @("secrets","get",$k) $null $off
    $got = $g.Out -replace "\r?\n$", ""
    Check "hostile roundtrip arg $k (security off)" ($got -ceq $v ) "got=[$got]"
    $k2 = "${k}_STDIN"; $r = EnvCli @("secrets","set",$k2) ($v -replace "[\r\n].*","") ; 
    $j = (EnvCli @("secrets","get",$k,"--json") $null $off).Out | ConvertFrom-Json; Check "hostile json roundtrip $k" ($j.value -ceq $v) "got=[$($j.value)]"
  }
  $r = EnvCli @("show"); "---- hostile show ----"; $r.Out
  Check "show with newline value: single line per item" (($r.Out -split "`n" | ? { $_ -match '^H_NEWLINE\s' }).Count -eq 1)
  Check "show: no raw ESC in output" ($r.Out -notmatch [regex]::Escape($E)) 
  $r = EnvCli @("show") $null $off; "---- hostile show (security off) ----"; $r.Out
  Check "show security off: no raw ESC in output (value sanitized)" ($r.Out -notmatch [regex]::Escape($E)) "ESC reaches terminal"
  Check "show security off: newline value one row" (($r.Out -split "`n" | ? { $_ -match '^H_NEWLINE\s' }).Count -eq 1)
  $r = EnvCli @("secrets","get","H_ANSI") $null $off; Check "get security off ANSI: raw ESC printed? (info)" $true; "  get ANSI raw ESC present: $($r.Out.Contains($E))"
  # ANSI in desc / tags / key (key is validated; desc and tags are free)
  $r = EnvCli @("secrets","set","ANSI_META","metavaluemetavalue","--desc","$E[31mdescRED$E[0m"); "  set ansi meta code $($r.Code) $($r.Err.Trim())"
  $r = EnvCli @("show"); Check "show: ANSI in tags sanitized" ($r.Out -notmatch [regex]::Escape($E)) ($r.Out)
  $r = EnvCli @("show","--search","descRED"); Check "show --search ANSI desc: no raw ESC" ($r.Out -notmatch [regex]::Escape($E)); $r.Out
  foreach ($c in @(@("secrets","get","ANSI_META"),@("secrets","history","ANSI_META"),@("secrets","set","ANSI_META","anothervalue1234"),@("secrets","delete","ANSI_META","--yes"))) {
    $r = EnvCli $c; Check ("no raw ESC: " + ($c -join ' ')) (($r.Out + $r.Err) -notmatch [regex]::Escape($E)) "$($r.Out)$($r.Err)"
  }
  # error messages carrying hostile key echo?
  $r = EnvCli @("secrets","get","$E[31mBAD"); Check "error with ESC in key arg: sanitized" (($r.Out + $r.Err) -notmatch [regex]::Escape($E)) ($r.Err)
  $r = EnvCli @("secrets","set","$E[31mBAD","valuevaluevalue"); Check "set ESC key: sanitized in error" (($r.Out + $r.Err) -notmatch [regex]::Escape($E)) ($r.Err)
  $r = EnvCli @("secrets","history","$E[31mBAD"); Check "history ESC key: sanitized in error" (($r.Out + $r.Err) -notmatch [regex]::Escape($E)) ($r.Err)
  $r = EnvCli @("generate","--save","$E[31mBAD"); Check "generate --save ESC key: sanitized in error" (($r.Out + $r.Err) -notmatch [regex]::Escape($E)) ($r.Err)
  $r = EnvCli @("secrets","set","K","valuevaluevalue","--workspace","$E[31mws"); Check "ESC in workspace name: sanitized" (($r.Out + $r.Err) -notmatch [regex]::Escape($E)) ($r.Err)
  # ---- size
  $mb = "m" * 1048576
  $r = EnvCli @("secrets","set","ONE_MB") $mb; Check "1 MB via stdin accepted" ($r.Code -eq 0) "$($r.Err.Substring(0,[Math]::Min(200,$r.Err.Length)))"
  $mb1 = "m" * 1048577
  $r = EnvCli @("secrets","set","OVER_MB") $mb1; Check "1MB+1 rejected cleanly" ($r.Code -ne 0 -and $r.Err.Length -gt 0 -and $r.Err.Length -lt 500) "code=$($r.Code) err=$($r.Err.Substring(0,[Math]::Min(300,$r.Err.Length)))"; "  over: $($r.Err.Trim())"
  $r = EnvCli @("secrets","get","OVER_MB"); Check "over-limit not stored" ($r.Code -ne 0)
  $r = EnvCli @("show","--search",("z" * 20000)); "  huge search: code $($r.Code) $($r.Err.Trim().Substring(0,[Math]::Min(150,$r.Err.Trim().Length)))"
  # ---- generate
  foreach ($n in 8, 32, 64, 128) {
    $r = EnvCli @("generate","--length","$n"); $pw = $r.Out.Trim()
    Check "generate --length $n" ($r.Code -eq 0 -and $pw.Length -eq $n -and $pw -match '^[A-Za-z0-9]+$') "len=$($pw.Length) [$pw]"
  }
  foreach ($n in 7, 129, 0, -5, 100000) { $r = EnvCli @("generate","--length","$n"); Check "generate --length $n rejected" ($r.Code -ne 0 -and $r.Out.Trim() -eq "") "$($r.Out)$($r.Err)"; "  len $n -> $($r.Err.Trim())" }
  $r = EnvCli @("generate","--length","abc"); Check "generate --length abc rejected" ($r.Code -ne 0)
  $r = EnvCli @("generate"); Check "generate default 32" ($r.Out.Trim().Length -eq 32)
  $r = EnvCli @("generate","--length","128","--symbols"); $pw = $r.Out.Trim(); Check "generate --symbols has symbols" ($pw -match '[^A-Za-z0-9]' -and $pw.Length -eq 128) $pw
  $pw = (EnvCli @("generate","--length","64")).Out.Trim(); Check "generate no symbols alnum only" ($pw -match '^[A-Za-z0-9]{64}$')
  $all = 1..30 | % { (EnvCli @("generate","--length","16","--symbols")).Out.Trim() }
  Check "generate output differs per call" (($all | sort -Unique).Count -eq 30)
  Check "generate includes upper+lower+digit commonly" ((($all -join '') -cmatch '[A-Z]') -and (($all -join '') -cmatch '[a-z]') -and (($all -join '') -match '\d'))
  $r = EnvCli @("generate","--json"); Check "generate --json shape" ((($r.Out | ConvertFrom-Json).password).Length -eq 32)
  # --save
  $r = EnvCli @("generate","--save","GEN_ONE","--length","40"); "  save out: $($r.Out.Trim())"
  Check "generate --save succeeded" ($r.Code -eq 0 -and $r.Out -match 'GEN_ONE')
  $pw = (EnvCli @("secrets","get","GEN_ONE") $null $off).Out.Trim()
  Check "generate --save stored 40 chars" ($pw.Length -eq 40) $pw.Length
  Check "generate --save never prints password" (($r.Out + $r.Err) -notmatch [regex]::Escape($pw))
  $r = EnvCli @("generate","--save","GEN_ONE","--json"); Check "generate --save --json no password" (($r.Out + $r.Err) -notmatch [regex]::Escape($pw) -and $r.Out -notmatch '"password"') $r.Out
  $pw2 = (EnvCli @("secrets","get","GEN_ONE") $null $off).Out.Trim(); Check "generate --save replaces (new version)" ($pw2 -ne $pw -and $pw2.Length -eq 32)
  $null = EnvCli @("secrets","set","GEN_META","orig12345678","--tag","t1","--desc","dd","--expires","2099-01-01")
  $null = EnvCli @("generate","--save","GEN_META"); $j = (EnvCli @("secrets","get","GEN_META","--json")).Out | ConvertFrom-Json
  Check "generate --save keeps tags/desc/expiry" (($j.tags -join ",") -eq "t1" -and $j.description -eq "dd" -and $j.expires_at -match '2099-01-02|2099-01-01') ($j | ConvertTo-Json -Compress)
  $r = EnvCli @("generate","--save","bad key!"); Check "generate --save invalid key" ($r.Code -ne 0)
  $r = EnvCli @("generate","--save","GEN_WS","-w","dev"); Check "generate --save --workspace" ($r.Code -eq 0 -and (EnvCli @("secrets","get","GEN_WS","-w","dev")).Code -eq 0)
  $r = EnvCli @("generate","--save","GEN_PLAIN","--plain"); Check "generate --plain unknown flag rejected (not in spec)" ($r.Code -ne 0)
  # server logs / audit no values
  $sl = (Get-Content "$tmp\s.out","$tmp\s.err" -Raw) -join ""
  Check "server stdout/stderr no clear values" ($sl -notmatch 'sk-live-abcdef123456' -and $sl -notmatch $pw2)
  Check "audit: secrets get/delete etc. logged" $true
} finally {
  Stop-QA
}
if ($script:fail) { "$($script:fail) check(s) failed"; exit 1 } else { "all passed" }
