# T24 QA round 1c: load entry-size boundary on Windows (UTF-16 units, 32,766), key length, run in pwsh7 and PS5.1
# usage: <pwsh|powershell> -NoProfile -File win-r1c-load.ps1 -Root <tempdir> [-Seed]
param([string]$Root,[switch]$Seed)
. "$PSScriptRoot\win-env.ps1" -Root $Root
"PS " + $PSVersionTable.PSVersion
ep configure --host 127.0.0.1 --port $Port --yes | Out-Null
$env:ENVPIN_TOKEN=$AdminTok
$h=@{Authorization="Bearer $AdminTok"}
function Put($k,$v,$tag){ $b=@{value=$v;type='secret';sensitive=$true;tags=@($tag)}|ConvertTo-Json -Compress
  try { Invoke-RestMethod -Method Put -Headers $h -ContentType 'application/json; charset=utf-8' -Body ([Text.Encoding]::UTF8.GetBytes($b)) "$S/api/v1/workspaces/default/items/$k" | Out-Null; 'put-ok' } catch { 'put-FAIL ' + $_.Exception.Message } }
$emoji = [char]::ConvertFromUtf32(0x1F600)
if ($Seed) {
  # entry = name + '=' + value, limit 32766 UTF-16 units
  Put 'KA' ('a'*32763) 'ln'            # 2+1+32763 = 32766  -> loads
  Put 'KB' ('b'*32764) 'ln'            # 32767 -> skipped
  Put 'KC' (('a'*32761)+$emoji) 'ln'   # 2+1+32761+2 = 32766 -> loads (non-BMP counts 2 units)
  Put 'KD' (('a'*32762)+$emoji) 'ln'   # 32767 -> skipped
  Put 'KE' ($emoji*16381) 'ln'         # 2+1+32762 = 32765 -> loads
  Put 'KF' ($emoji*16382) 'ln'         # 32767 -> skipped
  $long = 'L'*100
  Put $long ('v'*(32766-101)) 'ln'     # 100+1+32665 = 32766 -> loads
  Put ($long+'X') ('v'*(32766-101)) 'ln'   # 101+1+32665=32767 -> skipped
  Put 'KMULTI' 'abc' 'ln'
  return
}
Invoke-Expression (& ep shell init powershell | Out-String)
ep load --tag ln --verbose
foreach($k in 'KA','KB','KC','KD','KE','KF',('L'*100),(('L'*100)+'X')){ $v=[Environment]::GetEnvironmentVariable($k); "{0}: {1}" -f $(if($k.Length -gt 6){"L*$($k.Length)"}else{$k}), $(if($v){"SET len=$($v.Length)"}else{'NOT SET'}) }
ep unload
