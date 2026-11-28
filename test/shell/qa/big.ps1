# QA (T11): large secret through the PowerShell hook (Windows env var limit is 32767 chars)
param([string]$Target = 'powershell', [string]$Root = 'C:\path\to\temp\qa11', [int]$Len = 40000)
$w = Join-Path $Root 'win'
$adm = ((Get-Content (Join-Path $w 'data\admin-token.txt')) | ? { $_ -match '^admin_token=' }) -replace 'admin_token=',''
$h = @{ Authorization = "Bearer $adm" }
$body = [Text.Encoding]::UTF8.GetBytes((@{ value = ('y' * $Len); tags = @('big') } | ConvertTo-Json -Compress))
$null = Invoke-RestMethod -Method PUT -Uri 'http://127.0.0.1:7851/api/v1/workspaces/dev/items/QA_BIG' -Headers $h -Body $body -ContentType 'application/json'
$script = @'
Invoke-Expression (& ep shell init powershell | Out-String)
ep -w dev load --tag big
Write-Output "RC=$LASTEXITCODE"
Write-Output ("LEN=" + ([Environment]::GetEnvironmentVariable('QA_BIG') | % { if ($_) { $_.Length } else { 'unset' } }))
Write-Output ("LOADED=" + $env:ENVPIN_LOADED)
ep unload
Write-Output ("AFTER=" + [Environment]::GetEnvironmentVariable('QA_BIG'))
cmd /c echo child-process-still-works
'@
$f = Join-Path $Root 'big.ps1.tmp.ps1'; Set-Content $f $script -Encoding ASCII
$env:PATH = "$Root\bin;$env:PATH"; $env:USERPROFILE = "$w\home"; $env:APPDATA = "$w\appdata"; $env:ENVPIN_CONFIG = "$w\server.yaml"; $env:ENVPIN_CLIENT_CONFIG = "$w\client.yaml"
& "$Target.exe" -NoProfile -ExecutionPolicy Bypass -File $f 2>&1 | % { "$_".Substring(0, [Math]::Min(300, "$_".Length)) }
$null = Invoke-RestMethod -Method DELETE -Uri 'http://127.0.0.1:7851/api/v1/workspaces/dev/items/QA_BIG' -Headers $h
Remove-Item $f -Force
