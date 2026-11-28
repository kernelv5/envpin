$ErrorActionPreference='Continue'
$q = "$env:TEMP\qa26\live"; New-Item -ItemType Directory -Force $q | Out-Null
$new = "$env:TEMP\qa26\envpin-t26-new.exe"; $head = "$env:TEMP\qa26\envpin-t26-head.exe"
$env:HOME=$q; $env:USERPROFILE=$q; $env:APPDATA="$q\a"; $env:LOCALAPPDATA="$q\l"
New-Item -ItemType Directory -Force "$q\a","$q\l","$q\data" | Out-Null
$env:ENVPIN_CLIENT_CONFIG="$q\client.yaml"; $env:ENVPIN_CONFIG="$q\server.yaml"
$port = Get-Random -Minimum 20000 -Maximum 29000
if ($port -eq 7700) { $port = 20001 }
$p = Start-Process $new -ArgumentList @('server','--port',$port,'--data-dir',"$q\data",'--key-file',"$q\master.key") -PassThru -RedirectStandardOutput "$q\srv.out" -RedirectStandardError "$q\srv.err" -WindowStyle Hidden
"server pid $($p.Id) port $port"
try {
Start-Sleep 4
(Get-Content "$q\srv.err" -ErrorAction SilentlyContinue | Select-Object -Last 5)
"--- admin-token.txt shape (values redacted)"
(Get-Content "$q\data\admin-token.txt") -replace '(?<=[:=]\s?)\S+','<redacted>'
$txt = Get-Content "$q\data\admin-token.txt" -Raw
$tok = [regex]::Match($txt,'epk_\S+').Value; if(-not $tok){ $tok=[regex]::Match($txt,'(?i)token\S*\s*[:=]\s*(\S+)').Groups[1].Value }
$pw = [regex]::Match($txt,'(?im)password\S*\s*[:=]\s*(\S+)').Groups[1].Value
"token len $($tok.Length), pw len $($pw.Length)"
"--- second server on same data dir (bbolt lock)"
foreach ($b in @($head,$new)) {
  $p2 = Start-Process $b -ArgumentList @('server','--port',($port+1),'--data-dir',"$q\data",'--key-file',"$q\master.key") -PassThru -Wait -RedirectStandardOutput "$q\s2.out" -RedirectStandardError "$q\s2.err" -WindowStyle Hidden
  "$(Split-Path $b -Leaf): exit=$($p2.ExitCode) stderr=" + ((Get-Content "$q\s2.err" -Raw) -replace '\s+',' ') + " stdout=" + ((Get-Content "$q\s2.out" -Raw) -replace '\s+',' ')
}
"--- web login over plain HTTP loopback"
[IO.File]::WriteAllText("$qogin.json", ("{`"username`":`"admin`",`"password`":`"" + $pw + "`"}")); $login = curl.exe -s -i -X POST "http://127.0.0.1:$port/api/v1/auth/login" -H "Content-Type: application/json" --data-binary "@$qogin.json"
($login | Select-String -Pattern '^HTTP|Set-Cookie' | ForEach-Object { $_.Line -replace '(envpin_session=)[^;]+','$1<redacted>' })
"--- CLI examples"
$env:ENVPIN_TOKEN=$tok
& $new configure --host 127.0.0.1 --port $port --scheme http --yes; "configure exit=$LASTEXITCODE"
& $new login; "login exit=$LASTEXITCODE"
& $new ping; "ping exit=$LASTEXITCODE"
& $new status; "status exit=$LASTEXITCODE"
& $new status --json | Out-String | ForEach-Object { $_.Length }; "status --json exit=$LASTEXITCODE"
& $new secrets set --help | Select-String 'Usage|set <'
foreach ($k in 'OLD_KEY','DB_PASSWORD') { $env:ENVPIN_TOKEN=$tok; & $new secrets set $k "v1-$k" 2>&1 | Select-Object -First 2 }
& $new secrets set DB_PASSWORD v2 2>&1 | Select-Object -First 2
& $new secrets set DB_PASSWORD v3 2>&1 | Select-Object -First 2
"--- history"; & $new secrets history DB_PASSWORD; "exit=$LASTEXITCODE"
"--- rollback"; & $new secrets rollback DB_PASSWORD --version 2; "exit=$LASTEXITCODE"
"--- delete OLD_KEY --yes"; & $new secrets delete OLD_KEY --yes; "exit=$LASTEXITCODE"
"--- delete w/o --yes, no tty"; "" | & $new secrets delete DB_PASSWORD; "exit=$LASTEXITCODE"
Remove-Item Env:ENVPIN_TOKEN; "--- logout"; & $new logout; "exit=$LASTEXITCODE"; & $new ping; "ping after logout exit=$LASTEXITCODE"
} finally { Stop-Process -Id $p.Id -Force -ErrorAction SilentlyContinue; "stopped $($p.Id)" }
