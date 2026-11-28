param([string]$Root,[string]$Root3)
. "$PSScriptRoot\win-env.ps1" -Root $Root
$st3 = Get-Content "$Root3\state.json" | ConvertFrom-Json
Rn 'configure piped (new cert, prompt unanswered)' { "127.0.0.1`n$Port`n" | ep configure }
Rn 'configure --yes pins' { ep configure --host 127.0.0.1 --port $Port --yes }
Rn 'config has fingerprint' { Select-String -Path "$Root\home\.envpin\config.yaml" -Pattern 'tls_fingerprint' | % { $_.Line.Substring(0,40) } }
Rn 'login+ping over TLS' { $env:ENVPIN_TOKEN=$AdminTok; ep login; Remove-Item Env:ENVPIN_TOKEN; ep ping }
Rn 'configure --yes to OTHER server cert (must refuse)' { ep configure --host 127.0.0.1 --port $($st3.port) --yes }
Rn 'configure piped to other cert (must refuse)' { "127.0.0.1`n$($st3.port)`n" | ep configure }
Rn 'ping still pinned to first' { ep ping }
Rn 'cookie flags / HSTS over https' {
  curl.exe -sk -D - -o NUL -X POST -H "Content-Type: application/json" -d "{`"username`":`"x`",`"password`":`"y`"}" "https://127.0.0.1:$Port/api/v1/auth/login" | Select-String -Pattern 'HTTP|Strict|Set-Cookie' }
$st2 = $st
$web = $WebPw
Set-Content "$Root\login.json" "{`"username`":`"admin`",`"password`":`"$web`"}" -NoNewline
Rn 'Set-Cookie on good login over https' { curl.exe -sk -D - -o NUL -X POST -H "Content-Type: application/json" --data-binary "@$Root\login.json" "https://127.0.0.1:$Port/api/v1/auth/login" | Select-String -Pattern 'Set-Cookie|Strict' | % { ($_.Line -replace '=[^;]{10,};','=<v>;') } }
Rn 'XFF does not change rate-limit identity' { 1..12 | % { curl.exe -sk -o NUL -w "%{http_code} " -H "X-Forwarded-For: 10.0.0.$_" -H "Authorization: Bearer epk_bad$_" "https://127.0.0.1:$Port/api/v1/workspaces" } }
