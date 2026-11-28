# -ExtraStr: extra server args separated by | (args with spaces are quoted)
# Starts an isolated ep server for T24 docs QA. Usage: pwsh -File win-start.ps1 -Bin <exe> -Root <tempdir> [-Extra "args"]
param([string]$Bin,[string]$Root,[string]$ExtraStr="")
$ErrorActionPreference='Stop'
if (-not $Root.StartsWith($env:TEMP)) { throw "Root must be under TEMP" }
New-Item -ItemType Directory -Force -Path "$Root\home\AppData\Roaming","$Root\bin" | Out-Null
Copy-Item $Bin "$Root\bin\ep.exe" -Force
$Extra = @(); if ($ExtraStr) { $Extra = $ExtraStr -split "\|" | ForEach-Object { if ($_ -match " ") { "`"$_`"" } else { $_ } } }
$port = (Get-Random -Minimum 20000 -Maximum 40000)
$env:USERPROFILE="$Root\home"; $env:HOME="$Root\home"; $env:APPDATA="$Root\home\AppData\Roaming"
$env:LOCALAPPDATA="$Root\home\AppData\Local"
Remove-Item Env:ENVPIN_* -ErrorAction SilentlyContinue
$env:ENVPIN_CONFIG="$Root\home\envpin-server.yaml"
$p = Start-Process -FilePath "$Root\bin\ep.exe" -ArgumentList (@('server','--port',"$port") + $Extra) -PassThru -WindowStyle Hidden -RedirectStandardOutput "$Root\server.out" -RedirectStandardError "$Root\server.err"
Start-Sleep 3
$tokFile = Get-ChildItem "$Root\home" -Recurse -Filter admin-token.txt | Select-Object -First 1
@{port=$port;pid=$p.Id;tokfile=$tokFile.FullName} | ConvertTo-Json | Set-Content "$Root\state.json"
Get-Content "$Root\state.json"
