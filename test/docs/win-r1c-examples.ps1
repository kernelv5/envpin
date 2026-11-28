# T24 QA 1c: docs/cli.md + ai-agents.md + install.md example commands on Windows (pwsh 7). Fake editor, no clipboard, no service, no download.
# usage: pwsh -NoProfile -File win-r1c-examples.ps1 -Root <tempdir>
param([string]$Root)
. "$PSScriptRoot\win-env.ps1" -Root $Root 2>$null
$env:ENVPIN_TOKEN=$AdminTok
Remove-Item Env:EDITOR,Env:VISUAL -ErrorAction SilentlyContinue
Set-Content "$Root\ed.cmd" "@echo note-body-text> %1" -Encoding ascii
Rn 'configure --host --port --yes' { ep configure --host 127.0.0.1 --port $Port --yes }
Rn 'configure --scheme http' { ep configure --host 127.0.0.1 --port $Port --scheme http }
Rn 'login (token from env)' { ep login }
Rn 'ping' { ep ping }
Rn 'status' { ep status }
Rn 'show version' { ep show version }
Rn 'workspace new staging / dev / ai-agent' { ep workspace new staging; ep workspace new dev; ep workspace new ai-agent; ep workspace new old }
Rn 'workspace show/list/select' { ep workspace select dev; ep workspace show; ep workspace list }
Rn 'workspace delete old, then force on non-empty' { ep workspace delete old; ep workspace new old2; ep -w old2 secrets set K1 abcdefghijkl; ep workspace delete old2; ep workspace delete old2 --force }
Rn 'global flag example: -w staging show --type secret' { ep -w staging show --type secret }
Rn 'secrets set examples (piped value stands for the prompt)' {
  'prompt-value-123' | ep secrets set DB_PASSWORD
  ep secrets set LOG_LEVEL debug --plain --tag backend
  ep secrets set API_KEY longvalue-abc123 --tag backend --expires 2027-01-31 --desc "Stripe live key" }
Rn 'secrets get / history / rollback / delete' {
  ep secrets get DB_PASSWORD; ep secrets get LOG_LEVEL
  'prompt-value-456' | ep secrets set DB_PASSWORD | Out-Null
  ep secrets history DB_PASSWORD
  ep secrets rollback DB_PASSWORD --version 1
  ep secrets set OLD_KEY abcdefghijkl | Out-Null; ep secrets delete OLD_KEY --yes }
Rn 'secrets delete w/o --yes, piped n' { ep secrets set OLD2 abcdefghijkl | Out-Null; 'n' | ep secrets delete OLD2 }
Rn 'show examples' { ep show; ep show --type secret --tag backend; ep show --search db; ep show --json | Select-Object -First 12 }
Rn 'generate examples' { ep generate; ep generate --length 48 --symbols; ep generate --save GEN_PW; ep generate --length 7; ep generate --length 129 }
Rn 'notes add / edit via fake editor' { $env:EDITOR="$Root\ed.cmd"; ep notes add "Prod runbook" --tag ops; ep notes edit "Prod runbook"; ep show --type note; Remove-Item Env:EDITOR }
Rn 'notes title 200/201/slash' { $env:EDITOR="$Root\ed.cmd"; ep notes add ('t'*200); ep notes add ('t'*201); ep notes add 'a/b'; Remove-Item Env:EDITOR }
Rn 'hook load / unload examples' {
  Invoke-Expression (& ep shell init powershell | Out-String)
  ep load; ep load --tag backend --tag postgres; ep -w dev load --verbose
  "DB_PASSWORD set: $([bool]$env:DB_PASSWORD)  LOADED=$env:ENVPIN_LOADED"
  ep unload; "after unload DB_PASSWORD set: $([bool]$env:DB_PASSWORD)" }
Rn 'run examples (cmd stands in for npm/go/deploy.sh)' {
  Invoke-Expression (& ep shell init powershell | Out-String)
  ep run -- cmd /c "echo pw=%DB_PASSWORD% lvl=%LOG_LEVEL%"
  ep run --tag backend -- cmd /c "echo lvl=%LOG_LEVEL% tok=%ENVPIN_TOKEN%"
  ep run --tag backend cmd /c "echo nodash %LOG_LEVEL%"
  ep run -w dev --tag backend --tag stripe -- cmd /c echo ok
  ep run -- cmd /c exit 7; "exit=$LASTEXITCODE"
  ep run -- no-such-cmd-xyz; "exit=$LASTEXITCODE" }
Rn 'security examples (hook)' {
  Invoke-Expression (& ep shell init powershell | Out-String)
  ep security; ep security off --yes; ep secrets get DB_PASSWORD; ep security on; ep secrets get DB_PASSWORD }
Rn 'import / export examples' {
  Set-Content "$Root\imp.env" "IMP_A=aaaaaaaaaa`nIMP_B=bbbbbbbbbb" -Encoding ascii
  ep import "$Root\imp.env"; ep import "$Root\imp.env" --tag prod --tag imported --overwrite
  Set-Content "$Root\imp.json" '{"IMP_C":"cccccccccc"}' -Encoding ascii; ep import "$Root\imp.json" --overwrite -w staging
  ep export --yes -o "$Root\bk.env"; ep export --format json --tag prod --yes -o "$Root\prod.json"; ep export --yes -o "$Root\bk.env"; (Get-Content "$Root\prod.json" | Measure-Object -Line).Lines }
Rn 'user / token examples' {
  ep user add ai-agent; ep user add alice --admin; ep user grant ai-agent ai-agent --read; ep user grant alice dev --read-write; ep user list
  ep -w ai-agent secrets set DB_PASSWORD agent-db-secret-9 | Out-Null
  ep token create --user ai-agent --workspace ai-agent --run-only --ttl 24h --label "claude-code laptop" | ForEach-Object { $_ -replace 'epk_[A-Za-z0-9_-]+','epk_<redacted>' }
  ep token create --user alice --workspace dev --read-only --label ci | ForEach-Object { $_ -replace 'epk_[A-Za-z0-9_-]+','epk_<redacted>' }
  ep token list; ep user revoke alice dev; ep user delete alice --yes }
Rn 'agent route B with run-only token' {
  $tk = (ep token create --user ai-agent --workspace ai-agent --run-only --ttl 24h --label t2 | Select-String 'epk_[A-Za-z0-9_-]+').Matches[0].Value
  $save=$env:ENVPIN_TOKEN; $env:ENVPIN_TOKEN=$tk; $env:ENVPIN_WORKSPACE='ai-agent'
  ep run --tag backend -- cmd /c "echo got=%DB_PASSWORD%"
  ep run -- cmd /c "echo got=%DB_PASSWORD%"
  ep secrets get DB_PASSWORD
  ep show
  Remove-Item Env:ENVPIN_WORKSPACE; $env:ENVPIN_TOKEN=$save }
Rn 'token revoke' { $l = ep token list --json | ConvertFrom-Json; $l | Select-Object -First 1 | ForEach-Object { $_.id }; ep token revoke $l[0].id }
Rn 'completion powershell' { ep completion powershell | Out-String | Invoke-Expression; 'completion loaded' }
Rn 'backup/restore examples' {
  $env:ENVPIN_BACKUP_PASSPHRASE='backup-pass-1'
  ep backup -o "$Root\x.etb"; ep backup -o "$Root\x.etb"; ep backup -o "$Root\x.etb" --force
  ep restore "$Root\x.etb" --yes; ep ping
  Remove-Item Env:ENVPIN_BACKUP_PASSPHRASE }
Rn 'logout' { ep logout; ep ping }
Rn 'server install --dry-run' { ep server install --dry-run | Select-Object -First 14 }
Rn 'server --address 0.0.0.0 without tls (refuse)' { ep server --address 0.0.0.0 --port 1 --config "$Root\x-server.yaml" --data-dir "$Root\xdata" --key-file "$Root\x.key" }
