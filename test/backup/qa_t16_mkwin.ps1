# Makes a Windows-server backup for cross-OS restore tests. Usage: qa_t16_mkwin.ps1 <outdir>   (ASCII-only source on purpose)
param([Parameter(Mandatory)][string]$OutDir)
. "$PSScriptRoot\qa_t16_lib.ps1"
New-Item -ItemType Directory -Force $OutDir | Out-Null
Remove-Item "$OutDir\win.etb" -ErrorAction SilentlyContinue
$A = Start-Srv 'XW' (Get-Random -Min 20000 -Max 30000)
try {
  $v = 'winSecret-' + [char]0xFC + 'n' + [char]0xEF + '-$HOME-"q"'
  PutItem $A $A.Admin default WIN_SECRET $v @{ description = 'wdesc' } | Out-Null
  PutItem $A $A.Admin default WIN_NOTE "# win note`nline2 `$x" @{ type = 'note' } | Out-Null
  foreach ($n in 1..2) { PutItem $A $A.Admin default WIN_HIST "winhist-$n" | Out-Null }
  $r = EC $A $A.Admin @('backup', '-o', "$OutDir\win.etb") -Extra @{ ENVPIN_BACKUP_PASSPHRASE = 'cross-os-passphrase' }
  Set-Content "$OutDir\win.token" $A.Admin -NoNewline
  "mk: code=$($r.Code) $($r.Err)"
} finally { Clean-Srvs }
