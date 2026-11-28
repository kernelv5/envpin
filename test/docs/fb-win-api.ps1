# fb: docs/api.md "Windows and PowerShell" fence on Windows (curl.exe, JSON from a file) + Invoke-RestMethod + a few curl.exe examples.
# usage: pwsh -NoProfile -File fb-win-api.ps1 -Exe <ep.exe> -Root <temp root under $env:TEMP\fb-*>
param([Parameter(Mandatory)][string]$Exe, [Parameter(Mandatory)][string]$Root)
$Root = [IO.Path]::GetFullPath($Root)
if (-not $Root.StartsWith([IO.Path]::GetFullPath($env:TEMP) + '\fb-')) { throw "bad root" }
Get-ChildItem Env: | Where-Object Name -like 'ENVPIN_*' | ForEach-Object { Remove-Item "Env:$($_.Name)" }
$H = Join-Path $Root 'home-wapi'; $W = Join-Path $Root 'work-wapi'; New-Item -ItemType Directory -Force $H, $W, (Join-Path $H 'AppData') | Out-Null
$env:HOME = $H; $env:USERPROFILE = $H; $env:APPDATA = Join-Path $H 'AppData'
Set-Location $W
$port = Get-Random -Minimum 20000 -Maximum 34000
$srv = Start-Process $Exe -ArgumentList @('server', '--port', $port) -PassThru -WindowStyle Hidden -RedirectStandardOutput (Join-Path $Root 'wapi.out') -RedirectStandardError (Join-Path $Root 'wapi.err')
try {
    $tf = Join-Path $env:APPDATA 'envpin\data\admin-token.txt'
    1..15 | ForEach-Object { if (-not (Test-Path $tf)) { Start-Sleep 1 } }; Start-Sleep 1
    $tok0 = ((Get-Content $tf | Where-Object { $_ -like 'admin_token=*' }) -replace '^admin_token=', '').Trim()
    $env:ENVPIN_TOKEN = $tok0
    & $Exe configure --host 127.0.0.1 --port $port --yes | Out-Null
    & $Exe workspace new dev | Out-Null
    # --- the fence from docs/api.md, with the port substituted
    $S = "http://127.0.0.1:$port"
    $tok = $env:ENVPIN_TOKEN
    Set-Content -Path body.json -Value '{"value":"s3cr3t-value","type":"secret","sensitive":true,"tags":["backend"]}' -NoNewline
    "--- doc fence: PUT via curl.exe --data-binary @body.json"
    curl.exe -s -w "`n[http %{http_code}]`n" -X PUT -H "Authorization: Bearer $tok" -H "Content-Type: application/json" --data-binary "@body.json" "$S/api/v1/workspaces/dev/items/DB_PASSWORD"
    "--- same, PUT again (200 expected on update)"
    curl.exe -s -o NUL -w "[http %{http_code}]`n" -X PUT -H "Authorization: Bearer $tok" -H "Content-Type: application/json" --data-binary "@body.json" "$S/api/v1/workspaces/dev/items/DB_PASSWORD"
    "--- Invoke-RestMethod also works (doc claim)"
    $r = Invoke-RestMethod -Uri "$S/api/v1/workspaces/dev/items/DB_PASSWORD" -Headers @{ Authorization = "Bearer $tok" }
    "IRM GET item: key=$($r.key) version=$($r.version)"
    "--- examples: health, version, ping, list with tags, run flow, audit, export"
    curl.exe -s "$S/api/v1/health"; ""
    curl.exe -s "$S/api/v1/version"; ""
    curl.exe -s -H "Authorization: Bearer $env:ENVPIN_TOKEN" "$S/api/v1/ping" | ForEach-Object { $_ -replace 'epk_[A-Za-z0-9_-]+', 'epk_<r>' }
    curl.exe -s -H "Authorization: Bearer $env:ENVPIN_TOKEN" "$S/api/v1/workspaces/dev/items?tag=backend&tag=postgres&type=secret&mask=true"; ""
    curl.exe -s -H "Authorization: Bearer $env:ENVPIN_TOKEN" "$S/api/v1/workspaces/dev/items?tag=backend&type=secret&mask=true"; ""
    Set-Content -Path env.json -Value '{"workspace":"dev","tags":["backend"],"shell":"json","purpose":"run"}' -NoNewline
    curl.exe -s -X POST -H "Authorization: Bearer $env:ENVPIN_TOKEN" -H "Content-Type: application/json" --data-binary "@env.json" "$S/api/v1/env" | ForEach-Object { $_ -replace '"value":"[^"]*"', '"value":"<v>"' }
    curl.exe -s -H "Authorization: Bearer $env:ENVPIN_TOKEN" "$S/api/v1/workspaces/dev/export?format=env" -o dev.env; "export file lines: " + (Get-Content dev.env).Count
    "--- inline JSON through curl.exe in PowerShell (doc says it mangles quotes): result"
    curl.exe -s -X PUT -H "Authorization: Bearer $tok" -H "Content-Type: application/json" -d '{"value":"inline-value-1","type":"secret","sensitive":true}' "$S/api/v1/workspaces/dev/items/INLINE_KEY"
    ""
} finally { Stop-Process -Id $srv.Id -Force -ErrorAction SilentlyContinue; "[stopped pid $($srv.Id)]" }
