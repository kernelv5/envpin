param([string]$Root)
# Run every README Usage command (Windows) in a fresh dir, in README order; prints rc for each.
# Stdin for prompts is passed via $input to the hook function. Run in a FRESH data dir (server must be fresh).
. "$PSScriptRoot\setup-env.ps1" -Root $Root
$env:Path = "$Root\bin;" + $env:Path
Invoke-Expression (& ep shell init powershell | Out-String)
$work = "$Root\work"; New-Item -ItemType Directory $work -Force | Out-Null; Set-Location $work
Set-Content package.json '{"name":"x","scripts":{"test":"node -e \"console.log(process.env.LOG_LEVEL)\""}}'
$ErrorActionPreference = 'Continue'
function C($label, [scriptblock]$b, $stdin = $null) {
  Write-Host ">>> $label" -ForegroundColor Cyan
  if ($null -ne $stdin) { $o = $stdin | & $b 2>&1 } else { $o = & $b 2>&1 }
  $rc = $LASTEXITCODE
  $o | ForEach-Object { "$_" } | Out-Host
  Write-Host "rc=$rc"
}
C 'secrets set DB_PASSWORD (quick start)' { $input | ep secrets set DB_PASSWORD qs-value --tag backend }
C 'workspace new staging' { ep workspace new staging }
C 'workspace select staging' { ep workspace select staging }
C 'workspace list' { ep workspace list }
C 'secrets set API_KEY (stdin value)' { $input | ep secrets set API_KEY --tag backend --tag stripe --expires 2027-01-31 --desc "Stripe live key" } 'sk-live-abcdef123456'
C 'secrets set LOG_LEVEL debug --plain' { ep secrets set LOG_LEVEL debug --plain --tag backend }
C 'secrets get API_KEY' { ep secrets get API_KEY }
C 'secrets get LOG_LEVEL' { ep secrets get LOG_LEVEL }
C 'secrets history API_KEY (1 version)' { ep secrets history API_KEY }
C 'secrets rollback API_KEY --version 2 (only 1 version)' { ep secrets rollback API_KEY --version 2 }
C 'secrets set API_KEY again (v2)' { $input | ep secrets set API_KEY --tag backend --tag stripe } 'sk-live-second'
C 'secrets rollback API_KEY --version 2' { ep secrets rollback API_KEY --version 2 }
C 'secrets history API_KEY' { ep secrets history API_KEY }
C 'show --type secret --tag backend' { ep show --type secret --tag backend }
C 'show --search db' { ep show --search db }
C 'load --tag backend --tag postgres' { ep load --tag backend --tag postgres }
C 'load --tag backend' { ep load --tag backend }
"LOG_LEVEL=[$env:LOG_LEVEL] API_KEY=[$env:API_KEY]"
C 'unload' { ep unload }
"LOG_LEVEL=[$env:LOG_LEVEL] API_KEY=[$env:API_KEY]"
C 'run --tag backend -- npm test' { ep run --tag backend -- npm test }
C 'security off (answer y)' { $input | ep security off } 'y'
C 'secrets get API_KEY (security off)' { ep secrets get API_KEY }
C 'security on' { ep security on }
C 'copy DB_PASSWORD (still in staging, as README sequence)' { ep copy DB_PASSWORD }
C 'copy API_KEY' { ep copy API_KEY }
C 'generate --length 40 --symbols' { ep generate --length 40 --symbols }
C 'generate --save DB_PASSWORD' { ep generate --save DB_PASSWORD }
$env:EDITOR = 'powershell -NoProfile -Command "Set-Content -Path $args[0] -Value ''# runbook''" '
C 'notes add "Prod runbook" --tag ops (EDITOR fake)' { ep notes add "Prod runbook" --tag ops }
Set-Content .env "A=1`nB=two words`n# c`nC=`"q`"" 
C 'import .env --tag imported' { ep import .env --tag imported }
C 'export --format env -o dev.env (answer y)' { $input | ep export --format env -o dev.env } 'y'
if (Test-Path dev.env) { Get-Content dev.env }
C 'user add ai-agent' { ep user add ai-agent }
C 'user grant ai-agent staging --read' { ep user grant ai-agent staging --read }
C 'token create ...' { ep token create --user ai-agent --workspace staging --run-only --ttl 24h --label "claude-code laptop" }
C 'backup -o envpin-backup.etb (passphrase x2)' { $input | ep backup -o envpin-backup.etb } "pw-correct-horse`npw-correct-horse"
C 'restore envpin-backup.etb' { $input | ep restore envpin-backup.etb } "pw-correct-horse`ny"
