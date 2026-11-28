param([string]$Root)
. "$PSScriptRoot\setup-env.ps1" -Root $Root
$env:Path = "$Root\bin;" + $env:Path
ep server
