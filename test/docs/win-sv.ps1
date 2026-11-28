param([string]$Root)
. "$PSScriptRoot\win-env.ps1" -Root $Root
ep configure --host 127.0.0.1 --port 1 --scheme http | Out-Null
Rn 'show version, server down' { ep show version }
Rn 'ping, server down' { ep ping }
Rn 'status, server down' { ep status }
ep configure --host 127.0.0.1 --port $Port --yes | Out-Null
