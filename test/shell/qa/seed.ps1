# QA helper (T11): seed a running ep server with hostile test items over REST.
# Usage: powershell -File seed.ps1 -Port 7791 -Token <admin token> [-Extra]
param([int]$Port, [string]$Token, [string]$Out)
$ErrorActionPreference = 'Stop'
$base = "http://127.0.0.1:$Port/api/v1"
$h = @{ Authorization = "Bearer $Token" }
function Call($method, $path, $obj) {
    $json = $obj | ConvertTo-Json -Depth 5 -Compress
    $bytes = [Text.Encoding]::UTF8.GetBytes($json)
    Invoke-RestMethod -Method $method -Uri "$base$path" -Headers $h -Body $bytes -ContentType 'application/json; charset=utf-8'
}
try { $null = Call POST '/workspaces' @{ name = 'dev' } } catch {}
try { $null = Call POST '/workspaces' @{ name = 'prod' } } catch {}
$sq = [char]0x2019; $sq2 = [char]0x2018; $dq = [char]0x201C; $dq2 = [char]0x201D; $low = [char]0x201E; $sa = [char]0x201A; $sb = [char]0x201B; $u1 = [char]0x00FC; $u2 = [char]0x00EF
$items = @(
  @('dev','A_ONLY','plain-a',@('a'),$null),
  @('dev','B_ONLY','plain-b',@('b'),$null),
  @('dev','AB_HOSTILE', "it's a `"test`" `$HOME `$(echo pwned) ``id`` \n \\ ; | & * ? ! # ~ {a,b} <x> %PATH% `$env:PATH `$(touch /tmp/qa_pwn)",@('a','b'),$null),
  @('dev','AB_LINES', "line1`nline2`r`nline3`ttab`n",@('a','b','extra'),$null),
  @('dev','AB_UNI', ("  " + $u1 + "n" + $u2 + " " + [char]0x2713 + " " + [char]0x65E5 + [char]0x672C + [char]0x8A9E + " " + [char]::ConvertFromUtf32(0x1F600) + " ${sq}smart${sq} ${dq}quotes${dq2} ${sq2}x${sq2} ${low}low${dq} ${sa}a${sb}  "),@('b','a'),$null),
  @('dev','AB_HEREDOC', "'@`n`"@`n@'`n@`"`n'; Remove-Item x; '",@('a','b'),$null),
  @('dev','AB_CRLF', "a`r`nb`r`n`r`n",@('a','b'),$null),
  @('dev','AB_DASHES', "-rf --force -n",@('a','b'),$null),
  @('dev','AB_PCT', '100% $ $1 $@ !! %~dp0 ^ & | < >',@('a','b'),$null),
  @('dev','EXPIRED_AB', "expired-value-zzz",@('a','b'),'2000-01-01T00:00:00Z'),
  @('dev','NOTE_AB', "a note body",@('a','b'),'NOTE'),
  @('dev','LOG_LEVEL', "debug",@('a'),'PLAIN'),
  @('prod','PROD_KEY','prod-value-9',@('p'),$null)
)
foreach ($i in $items) {
    $body = @{ value = $i[2]; tags = $i[3] }
    if ($i[4] -eq 'NOTE') { $body.type = 'note' }
    elseif ($i[4] -eq 'PLAIN') { $body.sensitive = $false }
    elseif ($i[4]) { $body.expires_at = $i[4] }
    $path = "/workspaces/$($i[0])/items/$($i[1])"
    try { $null = Call PUT $path $body } catch { Write-Output "PUT $path failed: $($_.Exception.Message) $($_.ErrorDetails.Message)" }
}
if ($Out) {
  $sha = [Security.Cryptography.SHA256]::Create()
  $lines = foreach ($i in $items) { if ($i[0] -eq 'dev') { $i[1] + ' ' + (($sha.ComputeHash([Text.Encoding]::UTF8.GetBytes($i[2])) | % { $_.ToString('x2') }) -join '') } }
  [IO.File]::WriteAllText($Out, (($lines -join "`n") + "`n"), (New-Object Text.UTF8Encoding $false))
}
Write-Output "seeded"
