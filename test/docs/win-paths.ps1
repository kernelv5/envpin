# Checks install.md "Default paths" on Windows with an isolated profile (no ENVPIN_CONFIG). usage: pwsh -File win-paths.ps1 -Bin <exe> -Root <dir under TEMP>
param([string]$Bin,[string]$Root)
if (-not $Root.StartsWith($env:TEMP)) { throw "Root must be under TEMP" }
New-Item -ItemType Directory -Force "$Root\home\AppData\Roaming","$Root\home\AppData\Local" | Out-Null
$env:USERPROFILE="$Root\home"; $env:HOME="$Root\home"; $env:APPDATA="$Root\home\AppData\Roaming"; $env:LOCALAPPDATA="$Root\home\AppData\Local"
Remove-Item Env:ENVPIN_* -ErrorAction SilentlyContinue
$port = Get-Random -Minimum 41000 -Maximum 45000
$p = Start-Process -FilePath $Bin -ArgumentList 'server','--port',"$port" -PassThru -WindowStyle Hidden -RedirectStandardOutput "$Root\o.txt" -RedirectStandardError "$Root\e.txt"
Start-Sleep 3
try {
  Get-ChildItem "$Root\home" -Recurse -File | ForEach-Object { $_.FullName.Substring($Root.Length) }
  & $Bin configure --host 127.0.0.1 --port $port --yes | Out-Null
  Get-ChildItem "$Root\home" -Recurse -Filter config.yaml | ForEach-Object { "client config: " + $_.FullName.Substring($Root.Length) }
  "ACL of master.key:"; icacls "$Root\home\AppData\Roaming\envpin\master.key"
} finally { Stop-Process -Id $p.Id -Force }
