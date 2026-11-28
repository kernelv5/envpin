# T24 QA 1c: `generate --save` on an existing secret keeps tags, description and expiry (cli.md). usage: pwsh -File win-r1c-gen.ps1 -Root <dir>
param([string]$Root)
. "$PSScriptRoot\win-env.ps1" -Root $Root 2>$null
$env:ENVPIN_TOKEN=$AdminTok; $env:ENVPIN_CONFIG="$Root\home\envpin-server.yaml"
ep configure --host 127.0.0.1 --port $Port --yes | Out-Null
ep workspace select dev | Out-Null
Rn 'before' { ep show --json | Select-String -Pattern '"key": "API_KEY"' -Context 0,12 | Out-String }
Rn 'generate --save API_KEY' { ep generate --save API_KEY }
Rn 'after (tags/description/expires_at must be unchanged, version 2)' { ep show --json | Select-String -Pattern '"key": "API_KEY"' -Context 0,14 | Out-String }
