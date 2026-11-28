# L5: $? vs $LASTEXITCODE after failed hooked load/unload/security, run in whichever PowerShell executes this.
param([string]$Root)
. "$PSScriptRoot\win-env.ps1" -Root $Root
ep configure --host 127.0.0.1 --port $Port --yes | Out-Null
$env:ENVPIN_TOKEN = $AdminTok
Invoke-Expression (& ep shell init powershell | Out-String)
"PS " + $PSVersionTable.PSVersion
ep -w nosuchws load 2>$null; "failed load: `$?=$? LASTEXITCODE=$LASTEXITCODE"
ep -w nosuchws unload 2>$null; "failed unload: `$?=$? LASTEXITCODE=$LASTEXITCODE"
ep -w nosuchws security off --yes 2>$null; "failed security off: `$?=$? LASTEXITCODE=$LASTEXITCODE"
ep load --tag zzznone 2>$null; "ok load: `$?=$? LASTEXITCODE=$LASTEXITCODE"
ep -w nosuchws show 2>$null; "failed non-hooked show: `$?=$? LASTEXITCODE=$LASTEXITCODE"
