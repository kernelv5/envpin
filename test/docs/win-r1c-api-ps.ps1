# T24 QA 1c: docs/api.md "Windows and PowerShell" example, literally (token + URL substituted from the test server). usage: <pwsh|powershell> -NoProfile -File win-r1c-api-ps.ps1 -Root <dir>
param([string]$Root)
. "$PSScriptRoot\win-env.ps1" -Root $Root 2>$null
"PS " + $PSVersionTable.PSVersion
$wd = Join-Path $Root 'apips'; New-Item -ItemType Directory -Force $wd | Out-Null; Set-Location $wd
$S = "http://127.0.0.1:$Port"
$tok = $AdminTok
Set-Content -Path body.json -Value '{"value":"s3cr3t-value","type":"secret","sensitive":true,"tags":["backend"]}' -NoNewline
curl.exe -s -X PUT -H "Authorization: Bearer $tok" -H "Content-Type: application/json" --data-binary "@body.json" "$S/api/v1/workspaces/dev/items/DB_PASSWORD_PS"
''
curl.exe -s -H "Authorization: Bearer $tok" "$S/api/v1/workspaces/dev/items?mask=true&tag=backend" | Select-Object -First 1 | ForEach-Object { $_.Substring(0,[Math]::Min(200,$_.Length)) }
