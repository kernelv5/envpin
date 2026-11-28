# Restores a Linux-made backup (linux.etb/linux.token from qa_t16_linux.sh) onto a Windows server.
param([Parameter(Mandatory)][string]$Dir)
. "$PSScriptRoot\qa_t16_lib.ps1"
$B = Start-Srv 'FL' (Get-Random -Min 30001 -Max 40000)
try {
  $tok = (Get-Content "$Dir\linux.token" -Raw).Trim()
  $r = EC $B $B.Admin @('restore', "$Dir\linux.etb", '--yes') -Extra @{ ENVPIN_BACKUP_PASSPHRASE = 'correct horse battery' }
  Check 'Linux-made backup restores on Windows server' ($r.Code -eq 0) $r.Err
  $g = Json (Api $B GET /api/v1/workspaces/default/items/SEC_PLAIN $tok); Check 'SEC_PLAIN' ($g.value -eq 'zzLinuxSecret111' -and $g.description -eq 'descQAMARK') ($g | ConvertTo-Json -Compress)
  $g = Json (Api $B GET /api/v1/workspaces/default/items/SEC_HOSTILE $tok)
  $exp = 'he said "hi" & ''yo'' `tick` $HOME %PATH% ; rm -rf \ \n' + "`nline2secret`r`nline3 " + [char]0xFC + 'n' + [char]0xEF + '-' + [char]0xE7 + [char]::ConvertFromUtf32(0x1F600)
  Check 'SEC_HOSTILE byte-identical' ($g.value -ceq $exp) ($g.value)
  $g = Json (Api $B GET /api/v1/workspaces/default/items/MY_NOTE $tok); Check 'note' ($g.type -eq 'note' -and $g.value -match 'LNOTEBODY')
  $g = Json (Api $B GET /api/v1/workspaces/default/items/HIST/versions $tok); Check 'history 3' ($g.versions.Count -eq 3)
  Check 'old Windows admin token dead' ((Api $B GET /api/v1/ping $B.Admin).Status -eq 401)
} finally { Clean-Srvs }
"FAILS: $global:Fails"
