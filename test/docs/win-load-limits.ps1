# T24 r1b: load limits on Windows (pwsh 7). usage: pwsh -File win-load-limits.ps1 -Root <tempdir>
param([string]$Root)
. "$PSScriptRoot\win-env.ps1" -Root $Root
Rn 'configure' { "127.0.0.1`n$Port`n" | ep configure }
Rn 'login' { $env:ENVPIN_TOKEN=$AdminTok; ep login; Remove-Item Env:ENVPIN_TOKEN }
$h=@{Authorization="Bearer $AdminTok"}
function Put($k,$v){ $b=@{value=$v;type='secret';sensitive=$true;tags=@('lim')}|ConvertTo-Json -Compress
  try { Invoke-RestMethod -Method Put -Headers $h -ContentType 'application/json; charset=utf-8' -Body ([Text.Encoding]::UTF8.GetBytes($b)) "$S/api/v1/workspaces/default/items/$k" | Out-Null; "put $k ok" } catch { "put $k FAILED $($_.Exception.Message)" } }
Put 'V_32765' ('a'*32765)
Put 'V_32766' ('b'*32766)
Put 'V_32767' ('c'*32767)
Put 'V_EMOJI_OK' ('😀'*16383)       # 32766 UTF-16 units
Put 'V_EMOJI_OVER' (('😀'*16383)+'x')  # 32767 units
Put 'V_SMALL' 'smallvalue123'
Invoke-Expression (& ep shell init powershell | Out-String)
Rn 'load' { ep load --tag lim --verbose }
foreach($k in 'V_32765','V_32766','V_32767','V_EMOJI_OK','V_EMOJI_OVER','V_SMALL'){ $v=[Environment]::GetEnvironmentVariable($k); "{0}: {1}" -f $k, $(if($v){"set len=$($v.Length)"}else{'NOT SET'}) }
# L5: $? vs $LASTEXITCODE after failed hooked load
Rn 'failed load (no such workspace)' { ep -w nosuchws load }
ep -w nosuchws load 2>$null; "pwsh7: `$?=$? LASTEXITCODE=$LASTEXITCODE"
ep unload 2>$null
