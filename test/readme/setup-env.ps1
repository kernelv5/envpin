# QA T23 newcomer harness: fresh-env setup for Windows. Dot-source: . setup-env.ps1 -Root <dir> -Port <n>
param([string]$Root, [int]$RelPort = 18923)
New-Item -ItemType Directory $Root -Force | Out-Null
$env:USERPROFILE = $Root; $env:HOME = $Root; $env:APPDATA = "$Root\AppData\Roaming"; $env:LOCALAPPDATA = "$Root\AppData\Local"
New-Item -ItemType Directory $env:APPDATA, $env:LOCALAPPDATA -Force | Out-Null
$env:ENVPIN_CONFIG = "$Root\AppData\Roaming\envpin\server.yaml"
$env:ENVPIN_CLIENT_CONFIG = "$Root\AppData\Roaming\envpin\client.yaml"
$env:ENVPIN_DOWNLOAD_BASE = "http://127.0.0.1:$RelPort/download"
$env:ENVPIN_VERSION = '1.0.0'
$env:ENVPIN_INSTALL_DIR = "$Root\bin"
$env:ENVPIN_NO_PATH_UPDATE = '1'
