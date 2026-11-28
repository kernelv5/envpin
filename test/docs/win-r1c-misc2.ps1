# T24 QA 1c: more doc claims on Windows (pwsh 7): token ttl defaults, no-hook message, show version w/o server, Route B via ENVPIN_SERVER, rekey while running.
param([string]$Root)
. "$PSScriptRoot\win-env.ps1" -Root $Root 2>$null
$env:ENVPIN_TOKEN=$AdminTok
$env:ENVPIN_CONFIG="$Root\home\envpin-server.yaml"
ep configure --host 127.0.0.1 --port $Port --yes | Out-Null
Rn 'token create without --user (default: you), no --ttl' { ep token create --label qa-default | ForEach-Object { $_ -replace 'epk_[A-Za-z0-9_-]+','epk_R' } }
Rn 'token create --ttl 0' { ep token create --label qa-ttl0 --ttl 0 | ForEach-Object { $_ -replace 'epk_[A-Za-z0-9_-]+','epk_R' } }
Rn 'token create run-only no --ttl (24h doc)' { ep user add qa-agent | Out-Null; ep user grant qa-agent default --read | Out-Null; ep token create --user qa-agent --workspace default --run-only --label qa-ro | ForEach-Object { $_ -replace 'epk_[A-Za-z0-9_-]+','epk_R' } }
Rn 'token list' { ep token list }
Rn 'token revoke tok_...' { $id = (ep token list | Select-String 'qa-ttl0' | ForEach-Object { ($_.Line -split '\s+')[0] }); "id=$id"; ep token revoke $id }
Rn 'load WITHOUT hook (doc: prints line to add + suggests run)' { ep load }
Rn 'unload WITHOUT hook' { ep unload }
Rn 'security off WITHOUT hook' { ep security off --yes }
Rn 'Route B: run-only token via ENVPIN_SERVER only (no client config), default ws' {
  $tk = (ep token create --user qa-agent --workspace ai-agent --run-only --label qa-ro2 2>&1 | Select-String 'epk_[A-Za-z0-9_-]+').Matches[0].Value
  $env:ENVPIN_CLIENT_CONFIG="$Root\home\none.yaml"; $env:ENVPIN_TOKEN=$tk; $env:ENVPIN_SERVER="http://127.0.0.1:$Port"
  'without ENVPIN_WORKSPACE:'; ep run -- cmd /c "echo got=%DB_PASSWORD%"
  $env:ENVPIN_WORKSPACE='ai-agent'; 'with ENVPIN_WORKSPACE:'; ep run -- cmd /c "echo got=%DB_PASSWORD%"
  Remove-Item Env:ENVPIN_WORKSPACE,Env:ENVPIN_SERVER,Env:ENVPIN_CLIENT_CONFIG; $env:ENVPIN_TOKEN=$AdminTok }
Rn 'rekey while server running (doc: command fails)' { $env:ENVPIN_NEW_MASTER_PASSWORD='use-a-long-passphrase'; ep server rekey --to password --config "$Root\home\envpin-server.yaml" --data-dir "$Root\home\AppData\Roaming\envpin\data" --key-file "$Root\home\AppData\Roaming\envpin\master.key"; Remove-Item Env:ENVPIN_NEW_MASTER_PASSWORD }
Rn 'unreachable server: ping / show version / status' { $env:ENVPIN_SERVER='http://127.0.0.1:1'; ep ping; ep show version; "exit=$LASTEXITCODE"; Remove-Item Env:ENVPIN_SERVER }
Rn 'rate limit: 12 bad tokens then good' { 1..12 | ForEach-Object { (curl.exe -s -o NUL -w '%{http_code} ' -H 'Authorization: Bearer epk_bad' "$S/api/v1/ping") }; ''; curl.exe -s -w ' %{http_code}' -H "Authorization: Bearer $AdminTok" "$S/api/v1/ping" }
