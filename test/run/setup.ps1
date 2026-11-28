# QA setup for ep run (Windows host). Dot-source: . test\run\setup.ps1
$ErrorActionPreference='Stop'
$global:QA = Join-Path $env:TEMP ("qa_run_" + [guid]::NewGuid().ToString('N').Substring(0,8))
New-Item -ItemType Directory -Force $QA | Out-Null
$global:QAEXE = if($env:QA_EXE){ $env:QA_EXE } else { Join-Path $env:TEMP 'qa_ep.exe' }
foreach($d in 'home','appdata','data'){ New-Item -ItemType Directory -Force "$QA\$d" | Out-Null }
$global:Port = (Get-Random -Min 20000 -Max 40000)
$env:HOME="$QA\home"; $env:USERPROFILE="$QA\home"; $env:APPDATA="$QA\appdata"; $env:LOCALAPPDATA="$QA\appdata"
$env:ENVPIN_CONFIG="$QA\server.yaml"; $env:ENVPIN_CLIENT_CONFIG="$QA\client.yaml"
$env:ENVPIN_STORAGE_DATA_DIR="$QA\data"; $env:ENVPIN_UNLOCK_KEY_FILE="$QA\master.key"
$env:ENVPIN_LISTEN_PORT="$Port"
$global:Srv = Start-Process -FilePath $QAEXE -ArgumentList 'server' -PassThru -RedirectStandardOutput "$QA\server.out" -RedirectStandardError "$QA\server.err" -WindowStyle Hidden
Start-Sleep 3
$env:ENVPIN_SERVER="http://127.0.0.1:$Port"
"QA=$QA Port=$Port pid=$($Srv.Id)"

