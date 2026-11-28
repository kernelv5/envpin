# T24 QA 1c: L5 `$?` / $LASTEXITCODE with and without the hook, incl. the documented example. usage: <pwsh|powershell> -NoProfile -File win-r1c-l5.ps1 -Root <tempdir>
param([string]$Root)
. "$PSScriptRoot\win-env.ps1" -Root $Root 2>$null
ep configure --host 127.0.0.1 --port $Port --yes | Out-Null
$env:ENVPIN_TOKEN=$AdminTok
"PS " + $PSVersionTable.PSVersion
function P($label,$q,$l){ "{0,-40} `$?={1} LASTEXITCODE={2}" -f $label,$q,$l }
"--- NO hook"
ep secrets get NOPE 2>$null; $q=$?; $l=$LASTEXITCODE; P 'secrets get NOPE (pass-through)' $q $l
ep run -- cmd /c exit 7 2>$null; $q=$?; $l=$LASTEXITCODE; P 'run -- cmd /c exit 7' $q $l
ep security bogus 2>$null; $q=$?; $l=$LASTEXITCODE; P 'security bogus' $q $l
ep load --bogusflag 2>$null; $q=$?; $l=$LASTEXITCODE; P 'load --bogusflag' $q $l
ep ping 2>$null >$null; $q=$?; $l=$LASTEXITCODE; P 'ping (success)' $q $l
"--- WITH hook"
Invoke-Expression (& ep shell init powershell | Out-String)
"envpin is a: " + (Get-Command ep).CommandType
ep secrets get NOPE 2>$null; $q=$?; $l=$LASTEXITCODE; P 'secrets get NOPE (pass-through)' $q $l
ep run -- cmd /c exit 7 2>$null; $q=$?; $l=$LASTEXITCODE; P 'run -- cmd /c exit 7' $q $l
ep security bogus 2>$null; $q=$?; $l=$LASTEXITCODE; P 'security bogus (hooked)' $q $l
ep load --bogusflag 2>$null; $q=$?; $l=$LASTEXITCODE; P 'load --bogusflag (hooked)' $q $l
ep ping 2>$null >$null; $q=$?; $l=$LASTEXITCODE; P 'ping (success)' $q $l
"--- documented example, literally (hook loaded)"
ep secrets get NOPE; if ($LASTEXITCODE -ne 0) { Write-Error "envpin failed" }
"after example: `$LASTEXITCODE=$LASTEXITCODE"
