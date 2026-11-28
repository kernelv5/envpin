param([string]$Root, [string]$Shell = 'powershell', [int]$RelPort = 18923)
# Orchestrates a fresh newcomer run on Windows: install (README line), server, quick start, then Usage.
$ErrorActionPreference = 'Continue'
Remove-Item $Root -Recurse -Force -ErrorAction SilentlyContinue
New-Item -ItemType Directory $Root -Force | Out-Null
Write-Host "== install ($Shell)"
& $Shell -NoProfile -Command ". '$PSScriptRoot\setup-env.ps1' -Root '$Root' -RelPort $RelPort; irm http://127.0.0.1:$RelPort/install.ps1 | iex" 2>&1 | Select-Object -First 4
$p = Start-Process $Shell -ArgumentList @('-NoProfile','-File',"$PSScriptRoot\win-server.ps1",'-Root',$Root) -WindowStyle Hidden -PassThru -RedirectStandardOutput "$Root\server.out" -RedirectStandardError "$Root\server.err"
"SERVER_WRAPPER_PID=$($p.Id)"
Start-Sleep 4
Get-Content "$Root\server.out" | Select-Object -First 3
Write-Host "== quick start"
& $Shell -NoProfile -File "$PSScriptRoot\win-client.ps1" -Root $Root 2>&1 | ForEach-Object { "$_" }
