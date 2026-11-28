param([string]$Root)
. "$PSScriptRoot\setup-env.ps1" -Root $Root
$env:Path = "$Root\bin;" + $env:Path
Set-Location "$Root\work"
Set-Content "$Root\ed.cmd" "@echo off`r`necho # runbook> %1"
$env:EDITOR = "$Root\ed.cmd"
ep notes add "Prod runbook" --tag ops 2>&1 | Out-Host; "rc=$LASTEXITCODE"
ep show --type note 2>&1 | Out-Host
ep export --format env -o dev.env --yes 2>&1 | Out-Host; "rc=$LASTEXITCODE"
Get-Content dev.env
envpin whoami 2>&1 | Out-Host
