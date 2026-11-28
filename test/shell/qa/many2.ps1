# QA (T11 round 3): 4000 small secrets via the PowerShell hook; ENVPIN_LOADED = ~36,000 chars (> 32,766)
param([string]$Target = 'powershell', [string]$Root = 'C:\path\to\temp\qa11')
$w = Join-Path $Root 'win'
$script = @'
Invoke-Expression (& ep shell init powershell | Out-String)
ep -w many load --tag many
Write-Output "RC=$LASTEXITCODE"
Write-Output ("MK set: " + @(Get-ChildItem Env: | ? { $_.Name -like 'MK_*' }).Count)
Write-Output ("LOADED length: " + ([Environment]::GetEnvironmentVariable('ENVPIN_LOADED') | % { if ($_) { $_.Length } else { 'unset' } }))
ep unload
Write-Output "RCU=$LASTEXITCODE"
Write-Output ("MK left: " + @(Get-ChildItem Env: | ? { $_.Name -like 'MK_*' }).Count)
cmd /c echo exec-ok
'@
$f = Join-Path $Root 'many2.tmp.ps1'; Set-Content $f $script -Encoding ASCII
$env:PATH = "$Root\bin;$env:PATH"; $env:USERPROFILE = "$w\home"; $env:APPDATA = "$w\appdata"; $env:ENVPIN_CONFIG = "$w\server.yaml"; $env:ENVPIN_CLIENT_CONFIG = "$w\client.yaml"
& "$Target.exe" -NoProfile -ExecutionPolicy Bypass -File $f 2>&1 | % { "$_".Substring(0, [Math]::Min(250, "$_".Length)) } | select -first 20
Remove-Item $f -Force
