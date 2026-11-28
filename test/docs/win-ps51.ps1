param([string]$Root)
. "$PSScriptRoot\win-env.ps1" -Root $Root
$PSStyle = $null
$env:ENVPIN_TOKEN = $AdminTok
Invoke-Expression (& ep shell init powershell | Out-String)
"PS " + $PSVersionTable.PSVersion
"hostile" | Out-Null
ep secrets set H_Q "it's `"q`" `$x ``t värde" --tag h51 --plain | Out-Null
ep load --tag h51
"H_Q=[$env:H_Q]"
ep unload
"after unload H_Q=[$env:H_Q]"
ep security off --yes 2>&1 | Select-Object -Last 1
"ENVPIN_SECURITY=$env:ENVPIN_SECURITY"
ep security on 2>&1 | Out-Null
ep run --tag h51 -- cmd /c "echo %H_Q%"
ep run --tag h51 cmd /c "echo nodash"
"exit=$LASTEXITCODE"
