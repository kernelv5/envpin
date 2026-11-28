# QA T16: large store backup/restore timing + size limits + concurrency. Two Windows servers.
. "$PSScriptRoot\qa_t16_lib.ps1"
$PASS = 'large store passphrase'
$A = Start-Srv 'LA' (Get-Random -Min 20000 -Max 30000)
$B = Start-Srv 'LB' (Get-Random -Min 30001 -Max 40000)
$WORK = Join-Path $env:TEMP ('qa16_large_' + [guid]::NewGuid().ToString('N').Substring(0, 6)); New-Item -ItemType Directory $WORK | Out-Null
try {
  $sw = [Diagnostics.Stopwatch]::StartNew()
  $rnd = New-Object Random 7
  $para = ((1..400) | % { 'lorem ipsum dolor sit amet ' }) -join ''
  1..2000 | % {
    $i = $_
    if ($i % 20 -eq 0) { $r = PutItem $A $A.Admin default "NOTE_$i" ("# note $i NOTEBODY`n" + $para * 2) @{ type = 'note' } }
    else { $r = PutItem $A $A.Admin default "KEY_$i" ("value-$i-" + [guid]::NewGuid().ToString('N')) @{ description = "d$i" } }
    if ($r.Status -notin 200, 201) { "put $i failed $($r.Status) $($r.Text)" }
  }
  "populate 2000 items: $([int]$sw.Elapsed.TotalSeconds)s"
  $f = "$WORK\big.etb"
  $sw.Restart(); $r = EC $A $A.Admin @('backup', '-o', $f) -Extra @{ ENVPIN_BACKUP_PASSPHRASE = $PASS }; $tb = $sw.Elapsed.TotalSeconds
  Check "backup 2000 items ok ($([math]::Round($tb,1))s, $((Get-Item $f).Length) bytes)" ($r.Code -eq 0 -and $tb -lt 30) ($r.Err)
  $sw.Restart(); $r = EC $B $B.Admin @('restore', $f, '--yes') -Extra @{ ENVPIN_BACKUP_PASSPHRASE = $PASS }; $tr = $sw.Elapsed.TotalSeconds
  Check "restore 2000 items ok ($([math]::Round($tr,1))s)" ($r.Code -eq 0 -and $tr -lt 60) ($r.Err)
  $l = Json (Api $B GET /api/v1/workspaces/default/items $A.Admin)
  Check 'B has 2000 items' ($l.count -eq 2000) $l.count
  $a1 = Json (Api $A GET /api/v1/workspaces/default/items/KEY_1337 $A.Admin); $b1 = Json (Api $B GET /api/v1/workspaces/default/items/KEY_1337 $A.Admin)
  Check 'spot check KEY_1337' ($a1.value -ceq $b1.value -and $b1.description -eq 'd1337')
  $a1 = Json (Api $A GET /api/v1/workspaces/default/items/NOTE_1000 $A.Admin); $b1 = Json (Api $B GET /api/v1/workspaces/default/items/NOTE_1000 $A.Admin)
  Check 'spot check NOTE_1000' ($a1.value -ceq $b1.value -and $b1.value.Length -gt 20000)
  # all values identical
  $la = Json (Api $A GET /api/v1/workspaces/default/items $A.Admin); $bad = 0
  $mapB = @{}; foreach ($x in $l.items) { $mapB[$x.key] = $x.value }
  foreach ($x in $la.items) { if ($mapB[$x.key] -cne $x.value) { $bad++ } }
  Check 'all 2000 values identical on B' ($bad -eq 0) "$bad differ"

  # oversized restore body (> 64 MiB) -> 413, nothing changes
  $big = New-Object byte[] (65 * 1MB); [Array]::Copy([IO.File]::ReadAllBytes($f), $big, 100)
  $r = Api $B POST /api/v1/restore $A.Admin $big @{ 'X-Backup-Passphrase' = $PASS }
  Check 'restore body >64MiB rejected (413/400)' ($r.Status -in 413, 400) "$($r.Status) $($r.Text)"
  Check 'B still has 2000 items after oversize' ((Json (Api $B GET /api/v1/workspaces/default/items $A.Admin)).count -eq 2000)
  # CLI refuses big file before upload
  [IO.File]::WriteAllBytes("$WORK\huge.etb", $big)
  $r = EC $B $A.Admin @('restore', "$WORK\huge.etb", '--yes') -Extra @{ ENVPIN_BACKUP_PASSPHRASE = $PASS }
  Check 'cli restore >64MiB file -> clear error' ($r.Code -ne 0 -and $r.Err -match '64 MiB|larger') $r.Err
  Remove-Item "$WORK\huge.etb"
  # backup file larger than 64MiB cannot be restored: put 70 MB of incompressible data? (values capped?) check value limit
  $rv = Api $A PUT /api/v1/workspaces/default/items/HUGE $A.Admin @{ value = ('x' * (5 * 1MB)) }; "5MiB value put: $($rv.Status) $($rv.Text.Substring(0,[Math]::Min(150,$rv.Text.Length)))"

  # concurrency: hammer writes on B while restoring A's backup into B
  $job = Start-Job -ScriptBlock { param($url, $tok) 1..300 | % { try { Invoke-WebRequest -UseBasicParsing -Method PUT -Uri "$url/api/v1/workspaces/default/items/CONC_$_" -Headers @{ Authorization = "Bearer $tok" } -ContentType 'application/json' -Body '{"value":"c"}' | Out-Null } catch {} } } -ArgumentList $B.Url, $A.Admin
  Start-Sleep -Milliseconds 300
  $r = EC $B $A.Admin @('restore', $f, '--yes') -Extra @{ ENVPIN_BACKUP_PASSPHRASE = $PASS }
  Check 'restore during concurrent writes ok' ($r.Code -eq 0) $r.Err
  Wait-Job $job -Timeout 120 | Out-Null; Remove-Job $job -Force
  $l = Json (Api $B GET /api/v1/workspaces/default/items $A.Admin)
  Check 'B consistent after concurrent restore (>=2000 items, server alive)' ($l.count -ge 2000) $l.count
  $g = Json (Api $B GET /api/v1/workspaces/default/items/KEY_5 $A.Admin); Check 'B reads fine after concurrency' ($g.description -eq 'd5')

  # backup while writes happen on A (consistency: restorable)
  $job = Start-Job -ScriptBlock { param($url, $tok) 1..300 | % { try { Invoke-WebRequest -UseBasicParsing -Method PUT -Uri "$url/api/v1/workspaces/default/items/CONC_$_" -Headers @{ Authorization = "Bearer $tok" } -ContentType 'application/json' -Body '{"value":"c"}' | Out-Null } catch {} } } -ArgumentList $A.Url, $A.Admin
  $r = EC $A $A.Admin @('backup', '-o', "$WORK\conc.etb") -Extra @{ ENVPIN_BACKUP_PASSPHRASE = $PASS }
  Wait-Job $job -Timeout 120 | Out-Null; Remove-Job $job -Force
  $r2 = EC $B $A.Admin @('restore', "$WORK\conc.etb", '--yes') -Extra @{ ENVPIN_BACKUP_PASSPHRASE = $PASS }
  Check 'backup taken during writes restores cleanly' ($r.Code -eq 0 -and $r2.Code -eq 0) ($r.Err + $r2.Err)

  # Argon2id cost: a wrong-passphrase attempt takes noticeable time (KDF is not trivially cheap)
  $sw.Restart(); $null = Api $B POST /api/v1/restore $A.Admin ([IO.File]::ReadAllBytes($f)) @{ 'X-Backup-Passphrase' = 'wrong-wrong-wrong' }; "wrong-passphrase attempt took $([int]$sw.ElapsedMilliseconds) ms"

  # restore twice with same file (idempotent)
  $r = EC $B $A.Admin @('restore', $f, '--yes') -Extra @{ ENVPIN_BACKUP_PASSPHRASE = $PASS }; Check 'restore idempotent' ($r.Code -eq 0)
  # server logs
  foreach ($s in @($A, $B)) { $log = (Get-Content "$($s.Dir)\server.out", "$($s.Dir)\server.err" -Raw) -join "`n"; Check "server $($s.Name) log no passphrase/values" ($log -notmatch [regex]::Escape($PASS) -and $log -notmatch 'NOTEBODY' -and $log -notmatch 'value-1-') }
} finally { Clean-Srvs; Remove-Item -Recurse -Force $WORK -ErrorAction SilentlyContinue }
"FAILS: $global:Fails"
