param([string]$Root)
. "$PSScriptRoot\win-env.ps1" -Root $Root
$env:ENVPIN_TOKEN=$null; Remove-Item Env:ENVPIN_TOKEN -ErrorAction SilentlyContinue
Rn 'ai setup' { ep workspace new ai-agent; ep user add ai-agent; ep user grant ai-agent ai-agent --read; "p4ssw0rd-secret-1" | ep -w ai-agent secrets set DB_PASSWORD ; "stripe-key-abcdef123" | ep -w ai-agent secrets set STRIPE_KEY --tag stripe; ep -w ai-agent secrets set LOG_LEVEL verbose-level --plain --tag backend  }
Rn 'user list' { ep user list }
Rn 'token create run-only' { $o = ep token create --user ai-agent --workspace ai-agent --run-only --ttl 24h --label "claude-code laptop" 2>&1 | Out-String; $o -replace 'epk_[A-Za-z0-9_-]+','epk_<redacted>'; $m=[regex]::Match($o,'epk_[A-Za-z0-9_-]+'); Set-Content "$Root\agent.tok" $m.Value -NoNewline }
Rn 'token create default ttl run-only' { $o = ep token create --user ai-agent --workspace ai-agent --run-only --label dflt 2>&1 | Out-String; $o -replace 'epk_[A-Za-z0-9_-]+','epk_<redacted>' }
Rn 'user add alice --password' { "alice-pass-12345`nalice-pass-12345" | ep user add alice --password }
Rn 'user add alice no tty' { ep user add alice2 }
Rn 'grant alice dev rw' { ep user grant alice dev --read-write; ep user grant alice dev }
Rn 'token create read-only' { $o = ep token create --user alice --workspace dev --read-only --label ci 2>&1 | Out-String; $o -replace 'epk_[A-Za-z0-9_-]+','epk_<redacted>'; $m=[regex]::Match($o,'epk_[A-Za-z0-9_-]+'); Set-Content "$Root\ro.tok" $m.Value -NoNewline }
Rn 'token list' { ep token list }
Rn 'user revoke' { ep user revoke alice dev; ep user list }
Rn 'user delete prompt' { "n" | ep user delete alice }
Rn 'user delete --yes' { ep user delete alice --yes; ep user delete alice --yes }
Rn 'token revoke bad' { ep token revoke tok_nonexistent }
Rn 'user add admin' { ep user add boss --admin }
# Route B: run-only agent
$env:ENVPIN_TOKEN = (Get-Content "$Root\agent.tok" -Raw)
$env:ENVPIN_WORKSPACE = 'ai-agent'
Rn 'agent: run' { ep run --tag backend -- cmd /c "echo level=%LOG_LEVEL% pw=%DB_PASSWORD%" }
Rn 'agent: run all' { ep run -- cmd /c "echo %DB_PASSWORD% %STRIPE_KEY% %ENVPIN_TOKEN:~0,4%" }
Rn 'agent: echo token' { ep run -- cmd /c "echo %ENVPIN_TOKEN%" }
Rn 'agent: get' { ep secrets get DB_PASSWORD }
Rn 'agent: show' { ep show }
Rn 'agent: export' { ep export --yes }
Rn 'agent: copy (SKIPPED)' { 'skip' }
Rn 'agent: security off' { ep security off --yes }
Rn 'agent: set' { ep secrets set X abcdefghij }
Rn 'agent: token list' { ep token list }
Rn 'agent: ping' { ep ping }
Rn 'agent: base64 leak' { ep run -- pwsh -NoProfile -Command '[Convert]::ToBase64String([Text.Encoding]::UTF8.GetBytes($env:DB_PASSWORD))' }
Remove-Item Env:ENVPIN_TOKEN; Remove-Item Env:ENVPIN_WORKSPACE
