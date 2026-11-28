$q = "$env:TEMP\qa26\livetls"; New-Item -ItemType Directory -Force "$q\a","$q\l","$q\data" | Out-Null
$new = "$env:TEMP\qa26\envpin-t26-new.exe"
$env:HOME=$q; $env:USERPROFILE=$q; $env:APPDATA="$q\a"; $env:LOCALAPPDATA="$q\l"; $env:ENVPIN_CONFIG="$q\server.yaml"
$port = Get-Random -Minimum 30000 -Maximum 39000
$p = Start-Process $new -ArgumentList @('server','--tls','--port',$port,'--data-dir',"$q\data",'--key-file',"$q\master.key") -PassThru -RedirectStandardOutput "$q\o" -RedirectStandardError "$q\e" -WindowStyle Hidden
try { Start-Sleep 5
$txt = Get-Content "$q\data\admin-token.txt" -Raw
$pw = [regex]::Match($txt,'(?im)web_password\s*=\s*(\S+)').Groups[1].Value
[IO.File]::WriteAllText("$q\login.json", ("{`"username`":`"admin`",`"password`":`"" + $pw + "`"}"))
curl.exe -sk -i -X POST "https://127.0.0.1:$port/api/v1/auth/login" -H "Content-Type: application/json" --data-binary "@$q\login.json" | Select-String '^HTTP|Set-Cookie' | ForEach-Object { $_.Line -replace '(envpin_session=)[^;]+','$1<redacted>' }
} finally { Stop-Process -Id $p.Id -Force; "stopped $($p.Id)" }
