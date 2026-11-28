# T24 QA 1c: ai-agents.md Route B / README claim: ENVPIN_SERVER + run-only token, workspace default vs ENVPIN_WORKSPACE. usage: pwsh -File win-r1c-routeb.ps1 -Root <dir>
param([string]$Root)
. "$PSScriptRoot\win-env.ps1" -Root $Root 2>$null
$env:ENVPIN_TOKEN=$AdminTok
$env:ENVPIN_CONFIG="$Root\home\envpin-server.yaml"
ep configure --host 127.0.0.1 --port $Port --yes | Out-Null
$tk = (ep token create --user ai-agent --workspace ai-agent --run-only --label qa-rb 2>&1 | Select-String 'epk_[A-Za-z0-9_-]+').Matches[0].Value
$env:ENVPIN_CLIENT_CONFIG="$Root\home\none.yaml"; $env:ENVPIN_TOKEN=$tk; $env:ENVPIN_SERVER="http://127.0.0.1:$Port"
Rn 'no client config; without ENVPIN_WORKSPACE (doc: workspace not found)' { ep run -- cmd /c "echo got=%DB_PASSWORD%" }
$env:ENVPIN_WORKSPACE='ai-agent'
Rn 'with ENVPIN_WORKSPACE' { ep run -- cmd /c "echo got=%DB_PASSWORD%"; ep run --tag nomatch -- cmd /c "echo none=%DB_PASSWORD%" }
Rn 'nested envpin call inside run (token in child env)' { ep run -- ep ping }
Rn 'run-only token: show / get / export' { ep show; ep secrets get DB_PASSWORD; ep export --yes }
