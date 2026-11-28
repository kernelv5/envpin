param([string]$Root)
. "$PSScriptRoot\win-env.ps1" -Root $Root
$h=@{Authorization="Bearer $AdminTok"}
function Put($k,$v){ $b=@{value=$v;type='secret';sensitive=$true;tags=@('lim2')}|ConvertTo-Json -Compress
  Invoke-RestMethod -Method Put -Headers $h -ContentType 'application/json; charset=utf-8' -Body ([Text.Encoding]::UTF8.GetBytes($b)) "$S/api/v1/workspaces/default/items/$k" | Out-Null }
# entry KEY=value: 'K1' + '=' + value; limit 32766 => value 32763 ok, 32764 skipped
Put 'K1' ('a'*32763); Put 'K2' ('b'*32764)
Invoke-Expression (& ep shell init powershell | Out-String)
ep load --tag lim2 --verbose
foreach($k in 'K1','K2'){ $v=[Environment]::GetEnvironmentVariable($k); "{0}: {1}" -f $k, $(if($v){"set len=$($v.Length)"}else{'NOT SET'}) }
# PS 5.1 can hold len 32766 value? (doc rationale) skip
