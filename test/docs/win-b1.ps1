param([string]$Root)
. "$PSScriptRoot\win-env.ps1" -Root $Root
Get-Content ((Get-Content "$Root\state.json" | ConvertFrom-Json).tokfile) | ForEach-Object { ($_ -replace '=.*','=<hidden>') }
Rn 'configure piped' { "127.0.0.1`n$Port`n" | ep configure }
Rn 'ping before login' { ep ping }
Rn 'login via env' { $env:ENVPIN_TOKEN=$AdminTok; ep login; Remove-Item Env:ENVPIN_TOKEN }
Rn 'ping' { ep ping }
Rn 'status' { ep status }
Rn 'show version' { ep show version }
Rn 'configure --yes' { ep configure --host 127.0.0.1 --port $Port --yes }
Rn 'configure --scheme http' { ep configure --host 127.0.0.1 --port $Port --scheme http }
Rn 'workspace show' { ep workspace show }
Rn 'workspace list' { ep workspace list }
Rn 'workspace new dev' { ep workspace new dev }
Rn 'workspace new staging' { ep workspace new staging }
Rn 'workspace select dev' { ep workspace select dev }
Rn 'workspace list' { ep workspace list }
Rn 'ws new old' { ep workspace new old }
Rn 'secrets set old key' { ep -w old secrets set X v1234567890 }
Rn 'ws delete old (nonempty)' { ep workspace delete old }
Rn 'ws delete old --force' { ep workspace delete old --force }
Rn 'ws delete default' { ep workspace delete default }
Rn 'ws delete old (gone)' { ep workspace delete old }
Rn 'set piped DB_PASSWORD' { "s3cr3t-pass-value" | ep secrets set DB_PASSWORD }
Rn 'set LOG_LEVEL' { ep secrets set LOG_LEVEL debug --plain --tag backend }
Rn 'set API_KEY' { ep secrets set API_KEY sk-live-abcdefghijkl --tag backend --expires 2027-01-31 --desc "Stripe live key" }
Rn 'get DB_PASSWORD' { ep secrets get DB_PASSWORD }
Rn 'get LOG_LEVEL' { ep secrets get LOG_LEVEL }
Rn 'show' { ep show }
Rn 'show type tag' { ep show --type secret --tag backend }
Rn 'show search' { ep show --search db }
Rn 'show json' { ep show --json }
Rn 'history' { ep secrets history DB_PASSWORD }
Rn 'update + history' { "another-value-123456" | ep secrets set DB_PASSWORD; ep secrets history DB_PASSWORD }
Rn 'rollback v1' { ep secrets rollback DB_PASSWORD --version 1 }
Rn 'rollback no version' { ep secrets rollback DB_PASSWORD }
Rn 'delete --yes' { ep secrets set OLD_KEY abc12345678 ; ep secrets delete OLD_KEY --yes }
Rn 'delete prompt (no)' { "n" | ep secrets delete LOG_LEVEL }
Rn 'generate' { ep generate }
Rn 'generate 48 sym' { ep generate --length 48 --symbols }
Rn 'generate 7' { ep generate --length 7 }
Rn 'generate 129' { ep generate --length 129 }
Rn 'generate save' { ep generate --save GEN_PW }
Rn 'security' { ep security }
Rn 'security status' { ep security status }
Rn 'completion powershell' { ep completion powershell | Select-Object -First 3 }
Rn 'shell init powershell' { ep shell init powershell | Select-Object -First 3 }
