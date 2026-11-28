# QA T16 round 2: passphrase cap (1024 chars) and 413 message mapping.
. "$PSScriptRoot\qa_t16_lib.ps1"
$A = Start-Srv 'PC' (Get-Random -Min 20000 -Max 30000)
$WORK = Join-Path $env:TEMP ('qa16_pc_' + [guid]::NewGuid().ToString('N').Substring(0, 6)); New-Item -ItemType Directory $WORK | Out-Null
try {
  PutItem $A $A.Admin default K1 'v1' | Out-Null
  foreach ($n in 1023, 1024) {
    $p = 'q' * $n; $b = Api $A POST /api/v1/backup $A.Admin @{ passphrase = $p }
    Check "API backup passphrase len $n accepted" ($b.Status -eq 200) "$($b.Status) $($b.Text)"
    $r = Api $A POST /api/v1/restore $A.Admin $b.Bytes @{ 'X-Backup-Passphrase' = $p }; Check "API restore passphrase len $n" ($r.Status -eq 204) "$($r.Status) $($r.Text)"
    $r = EC $A $A.Admin @('backup', '-o', "$WORK\c$n.etb") -Extra @{ ENVPIN_BACKUP_PASSPHRASE = $p }; Check "CLI backup len $n" ($r.Code -eq 0) $r.Err
    $r = EC $A $A.Admin @('restore', "$WORK\c$n.etb", '--yes') -Extra @{ ENVPIN_BACKUP_PASSPHRASE = $p }; Check "CLI restore len $n" ($r.Code -eq 0) $r.Err
  }
  foreach ($n in 1025, 5000, 60000) {
    $r = Api $A POST /api/v1/backup $A.Admin @{ passphrase = ('q' * $n) }
    Check "API backup passphrase len $n -> 400" ($r.Status -eq 400 -and $r.Text -match '1024') "$($r.Status) $($r.Text)"
    $r = EC $A $A.Admin @('backup', '-o', "$WORK\bad$n.etb") -Extra @{ ENVPIN_BACKUP_PASSPHRASE = ('q' * $n) }
    Check "CLI backup len $n refused before sending, clear message" ($r.Code -ne 0 -and $r.Err -match '1024' -and $r.Err -notmatch '64 MiB' -and -not (Test-Path "$WORK\bad$n.etb")) $r.Err
  }
  # multi-byte: 1024 characters but > 1024 bytes
  $p = [string]::new([char]0x00FC, 1024) ; $r = EC $A $A.Admin @('backup', '-o', "$WORK\mb.etb") -Extra @{ ENVPIN_BACKUP_PASSPHRASE = $p }; "INFO 1024 x u-umlaut passphrase: code=$($r.Code) $($r.Err)"
  if ($r.Code -eq 0) { $r = EC $A $A.Admin @('restore', "$WORK\mb.etb", '--yes') -Extra @{ ENVPIN_BACKUP_PASSPHRASE = $p }; Check 'multibyte 1024-char roundtrip' ($r.Code -eq 0) $r.Err }
  # >64KiB JSON body -> 413
  $r = Api $A POST /api/v1/backup $A.Admin ('{"passphrase":"' + ('q' * 70000) + '"}'); Check 'API backup >64KiB body -> 413' ($r.Status -eq 413) "$($r.Status) $($r.Text)"
  "413 message (API): $($r.Text.Trim())"
  # restore with >64MiB body: 413 (+ CLI message mentions 64 MiB for restore only)
  $big = New-Object byte[] (65MB)
  $r = Api $A POST /api/v1/restore $A.Admin $big @{ 'X-Backup-Passphrase' = 'abcdefgh1234' }; Check 'API restore >64MiB -> 413' ($r.Status -eq 413) "$($r.Status)"
  [IO.File]::WriteAllBytes("$WORK\huge.etb", $big)
  $r = EC $A $A.Admin @('restore', "$WORK\huge.etb", '--yes') -Extra @{ ENVPIN_BACKUP_PASSPHRASE = 'abcdefgh1234' }; Check 'CLI restore huge file -> 64 MiB message' ($r.Code -ne 0 -and $r.Err -match '64 MiB') $r.Err
  # restore with stale-length passphrase header: 1025+ char header still handled (no crash)
  $r = Api $A POST /api/v1/restore $A.Admin ([byte[]](1..100)) @{ 'X-Backup-Passphrase' = ('q' * 5000) }; "INFO restore with 5000-char header: $($r.Status) $($r.Text.Trim())"
  Check 'server alive' ((Api $A GET /api/v1/ping $A.Admin).Status -eq 200)
} finally { Clean-Srvs; Remove-Item -Recurse -Force $WORK -ErrorAction SilentlyContinue }
"FAILS: $global:Fails"
