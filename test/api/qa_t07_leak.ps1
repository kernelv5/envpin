param([string]$Dir, [string]$Admin, [string]$WebPw = 'ftq18p5buL8VTRlqyoWE')
# Scan raw data file and server logs for test values (none must appear). Run with pwsh 7 after stopping the server.
$s = Get-Content "$Dir\state.json" | ConvertFrom-Json
$needles = @('postgres://u:p@h','k-123','prod-secret-value','only1','oldval','line1','a b  c','PWNED','alice-pw-123','bobpass-12345','alice-new-pw-456',$WebPw,'admin2-password','main postgres','main db','trail   ','whoami', $s.TA, $s.TB, $s.TARO, $s.TADEV, $s.TRUN, $s.TEXP, $Admin)
$db = [Text.Encoding]::Latin1.GetString([IO.File]::ReadAllBytes("$Dir\data\envpin.db"))
$logs = ((Get-ChildItem "$Dir\srv*.out","$Dir\srv*.err" | % { Get-Content $_ -Raw }) -join "")
$bad = 0
foreach ($n in $needles) {
  $nb = [Text.Encoding]::Latin1.GetString([Text.Encoding]::UTF8.GetBytes($n))
  $inDb = $db.Contains($nb); $inLog = $logs.Contains($n)
  $short = $n.Substring(0, [Math]::Min(30, $n.Length))
  # the admin token and web password are legitimately printed once to server.out at first run
  $legit = $false
  $flag = if ($inDb -or ($inLog -and -not $legit)) { $bad++; 'LEAK' } else { 'ok' }
  "{0,-5} {1,-32} db={2} log={3}{4}" -f $flag, $short, $inDb, $inLog, $(if ($legit -and $inLog) { ' (first-run banner, expected)' } else { '' })
}
"clear-text key name DB_URL in db: " + $db.Contains('DB_URL') + " (expected true: keys stay clear)"
"'epk_' occurrences in db: " + ([regex]::Matches($db, 'epk_')).Count
"LEAKS: $bad"

