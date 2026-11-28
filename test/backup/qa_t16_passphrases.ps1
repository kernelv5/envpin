# QA T16: exotic passphrases must round trip backup -> restore (header transport).
. "$PSScriptRoot\qa_t16_lib.ps1"
$A = Start-Srv 'PA' (Get-Random -Min 20000 -Max 30000)
$WORK = Join-Path $env:TEMP ('qa16_pp_' + [guid]::NewGuid().ToString('N').Substring(0, 6)); New-Item -ItemType Directory $WORK | Out-Null
try {
  PutItem $A $A.Admin default K1 'v1' | Out-Null
  $cases = [ordered]@{
    unicode = ('p' + [char]0xE4 + 'ss' + [char]0xF6 + 'rd-' + [char]::ConvertFromUtf32(0x65E5) + [char]::ConvertFromUtf32(0x672C) + '-' + [char]::ConvertFromUtf32(0x1F510))
    quotes = 'pa"ss''wo`rd$HOME;&|<>%1'
    inner_spaces = 'a b  c   d e f'
    len_200 = ('x' * 200)
    len_5000 = ('y' * 5000)
    len_70000 = ('z' * 70000)
    len_2000000 = ('w' * 2000000)
    eight_chars = '12345678'
    colon_comma = 'a,b;c:d=e'
    backslash_newline_literal = 'back\slash\n-literal'
  }
  foreach ($k in $cases.Keys) {
    $p = $cases[$k]; $f = "$WORK\$k.etb"
    $b = Api $A POST /api/v1/backup $A.Admin @{ passphrase = $p }
    if ($b.Status -ne 200) { "INFO $k : backup refused $($b.Status) $($b.Text.Substring(0,[Math]::Min(120,$b.Text.Length)))"; continue }
    [IO.File]::WriteAllBytes($f, $b.Bytes)
    $r = Api $A POST /api/v1/restore $A.Admin $b.Bytes @{ 'X-Backup-Passphrase' = $p }
    Check "API roundtrip passphrase '$k' (len $($p.Length))" ($r.Status -eq 204) "$($r.Status) $($r.Text.Substring(0,[Math]::Min(200,$r.Text.Length)))"
    if ($p.Length -lt 3000) {
      $r = EC $A $A.Admin @('restore', $f, '--yes') -Extra @{ ENVPIN_BACKUP_PASSPHRASE = $p }
      Check "CLI restore passphrase '$k'" ($r.Code -eq 0) $r.Err
      $r = EC $A $A.Admin @('backup', '-o', "$WORK\$k.cli.etb") -Extra @{ ENVPIN_BACKUP_PASSPHRASE = $p }
      Check "CLI backup passphrase '$k'" ($r.Code -eq 0) $r.Err
    }
  }
  # CLI with very long passphrase via env
  $p = 'z' * 70000
  $r = EC $A $A.Admin @('backup', '-o', "$WORK\long.cli.etb") -Extra @{ ENVPIN_BACKUP_PASSPHRASE = $p }; "INFO CLI backup len70000: code=$($r.Code) $($r.Err.Substring(0,[Math]::Min(150,$r.Err.Length)))"
  if ($r.Code -eq 0) { $r = EC $A $A.Admin @('restore', "$WORK\long.cli.etb", '--yes') -Extra @{ ENVPIN_BACKUP_PASSPHRASE = $p }; Check 'CLI roundtrip len70000' ($r.Code -eq 0) $r.Err.Substring(0,[Math]::Min(200,$r.Err.Length)) }
  Check 'server alive' ((Api $A GET /api/v1/ping $A.Admin).Status -eq 200)
} finally { Clean-Srvs; Remove-Item -Recurse -Force $WORK -ErrorAction SilentlyContinue }
"FAILS: $global:Fails"
