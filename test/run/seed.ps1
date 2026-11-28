# seeds secrets + tokens; requires setup.ps1 sourced
$adm = (Get-Content "$QA\data\admin-token.txt" | Select-String 'epk_\S+').Matches[0].Value
$base = $env:ENVPIN_SERVER
function Api($m,$p,$body,$tok=$adm){
  [byte[]]$b = $null; if($body){ $b = [Text.Encoding]::UTF8.GetBytes(($body|ConvertTo-Json -Depth 5 -Compress)) }
  Invoke-RestMethod -Method $m -Uri "$base$p" -Headers @{Authorization="Bearer $tok"} -ContentType 'application/json; charset=utf-8' -Body $b
}
function Put($k,$v,$tags,$extra=@{}){ $o=@{value=$v;tags=@($tags)}+$extra; Api PUT "/api/v1/workspaces/default/items/$k" $o | Out-Null }
$global:Vals = [ordered]@{
 SEC_A   = @{v='alphaSecretValue111'; tags=@('a')}
 SEC_B   = @{v='bravoSecretValue222'; tags=@('b')}
 SEC_AB  = @{v='abSecretValue333'; tags=@('a','b')}
 SEC_NONE= @{v='untaggedSecretValue444'; tags=@()}
 SEC_QUOTE = @{v='he said "hi" & ''yo'' `tick` $HOME %PATH% ; rm -rf'; tags=@('a')}
 SEC_NL  = @{v="line1secret`nline2secret`r`nline3secret"; tags=@('a')}
 SEC_UNI = @{v="p$([char]0xE4)ssw$([char]0xF6)rd-$([char]0x65E5)$([char]0x672C)-$([char]0xD83D)$([char]0xDD11)"; tags=@('a')}
 SEC_SHORT = @{v='abc'; tags=@('a')}
}
foreach($k in $Vals.Keys){ Put $k $Vals[$k].v $Vals[$k].tags }
$big = ('Q'+ (-join (1..1023|%{ 'x7K9mP2' })) ) # ~7KB
$global:Big1MB = -join ((1..16384) | % { 'Z9' + [string]::new([char[]](65..122 | Get-Random -Count 60)) + '!' })
$global:Big1MB = $Big1MB.Substring(0, [Math]::Min(1048576,$Big1MB.Length))
Put 'SEC_BIG' $Big1MB @('big')
Put 'CFG_PLAIN' 'plainConfigValue555' @('a') @{sensitive=$false}
Put 'SEC_EXPIRED' 'expiredSecretValue666' @('a') @{expires_at=(Get-Date).ToUniversalTime().AddDays(-1).ToString('o')}
Put 'PATH_TOKEN_LIKE' 'x' @('zz')
$tk = Api POST '/api/v1/tokens' @{run_only=$true; label='qa-run'}
$global:RunTok = $tk.token
$tk2 = Api POST '/api/v1/tokens' @{read_only=$true; label='qa-ro'}
$global:RoTok = $tk2.token
$global:Adm=$adm
"run-only token created: $($RunTok.Substring(0,8))...  big len=$($Big1MB.Length)"
(Api GET '/api/v1/workspaces/default/items?mask=true').items | select key,sensitive,expired,@{n='tags';e={$_.tags -join ','}} | ft | Out-String

