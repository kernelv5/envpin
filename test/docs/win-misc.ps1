# T24 r1b Windows misc: help-example commands, install --dry-run, rekey flow. usage: pwsh -File win-misc.ps1 -Root <w2 root> -Bin <exe>
param([string]$Root,[string]$Bin)
. "$PSScriptRoot\win-env.ps1" -Root $Root
ep configure --host 127.0.0.1 --port $Port --yes | Out-Null
$env:ENVPIN_TOKEN=$AdminTok; ep login | Out-Null; Remove-Item Env:ENVPIN_TOKEN
Rn 'status --json (help example)' { ep status --json }
Rn 'secrets set OLD_KEY' { ep secrets set OLD_KEY abcdefgh1234 }
Rn 'secrets delete OLD_KEY (help example, answer y)' { "y" | ep secrets delete OLD_KEY }
Rn 'secrets set OLD_KEY again; delete --yes' { ep secrets set OLD_KEY abcdefgh1234; ep secrets delete OLD_KEY --yes }
Rn 'history + rollback (help example)' { ep secrets history DB_PASSWORD; ep secrets rollback DB_PASSWORD --version 2 }
Rn 'logout (help example)' { ep logout }
Rn 'status after logout' { ep status }
Rn 'ping after logout' { ep ping }
Rn 'secrets get after logout' { ep secrets get DB_PASSWORD }
Rn 'server install --dry-run (Windows)' { ep server install --dry-run }
Rn 'show version without server (docs: prints client version and an error)' { ep configure --host 127.0.0.1 --port 1 --yes | Out-Null; ep show version; ep ping; ep configure --host 127.0.0.1 --port $Port --yes | Out-Null }
# rekey flow with a separate data dir
$k = "$Root\rk"; New-Item -ItemType Directory -Force $k | Out-Null
$env:ENVPIN_CONFIG="$k\s.yaml"; $env:ENVPIN_STORAGE_DATA_DIR="$k\data"; $env:ENVPIN_UNLOCK_KEY_FILE="$k\master.key"
$p2 = Get-Random -Minimum 41000 -Maximum 45000
$pr = Start-Process -FilePath $Bin -ArgumentList 'server','--port',"$p2" -PassThru -WindowStyle Hidden -RedirectStandardOutput "$k\o1.txt" -RedirectStandardError "$k\e1.txt"
Start-Sleep 3; Stop-Process -Id $pr.Id -Force; Start-Sleep 1
Rn 'rekey --to password (env)' { $env:ENVPIN_NEW_MASTER_PASSWORD='use-a-long-passphrase'; ep server rekey --to password; Remove-Item Env:ENVPIN_NEW_MASTER_PASSWORD }
$env:ENVPIN_MASTER_PASSWORD='use-a-long-passphrase'
$pr = Start-Process -FilePath $Bin -ArgumentList 'server','--port',"$p2" -PassThru -WindowStyle Hidden -RedirectStandardOutput "$k\o2.txt" -RedirectStandardError "$k\e2.txt"
Start-Sleep 3
Rn 'server with password up' { Get-Content "$k\o2.txt" | ForEach-Object { $_ -replace [regex]::Escape($k),'<K>' } }
Rn 'rekey while server running (docs: fails)' { ep server rekey --to keyfile --key-file "$k\new.key" }
Stop-Process -Id $pr.Id -Force; Start-Sleep 1
Rn 'rekey --to keyfile --key-file' { ep server rekey --to keyfile --key-file "$k\new.key" }
Remove-Item Env:ENVPIN_MASTER_PASSWORD
Rn 'files' { Get-ChildItem $k -Recurse -File | ForEach-Object { $_.FullName.Substring($k.Length) } }
