# T25 final acceptance run (lead), Windows part. pwsh 7. Isolated temp state, random ports, own PIDs only.
param([string]$Repo = (Resolve-Path "$PSScriptRoot\..\..").Path)
$ErrorActionPreference = 'Continue'
$env:Path = [Environment]::GetEnvironmentVariable('Path','Machine') + ';' + [Environment]::GetEnvironmentVariable('Path','User')
$root = Join-Path $env:TEMP ("t25-lead-" + [guid]::NewGuid().ToString('N').Substring(0,8))
New-Item -ItemType Directory -Force $root, "$root\home", "$root\bin" | Out-Null
$env:GOPATH = (go env GOPATH); $env:GOCACHE = (go env GOCACHE); $env:GOMODCACHE = (go env GOMODCACHE); $env:GOFLAGS = "-buildvcs=false"
$env:APPDATA = "$root\home"; $env:USERPROFILE = "$root\home"; $env:HOME = "$root\home"; $env:LOCALAPPDATA = "$root\home"
$env:ENVPIN_CLIENT_CONFIG = "$root\client.yaml"
Remove-Item Env:ENVPIN_TOKEN, Env:ENVPIN_SERVER, Env:ENVPIN_WORKSPACE, Env:ENVPIN_SECURITY -ErrorAction SilentlyContinue
$pids = @()
$script:res = @()
function Add-Result($id, $ok, $detail) { $s = if ($ok) { 'PASS' } else { 'FAIL' }; $script:res += "$s  $id  $detail"; Write-Host "$s  $id  $detail" }
function ReadShared($p) { $fs = [IO.File]::Open($p, [IO.FileMode]::Open, [IO.FileAccess]::Read, [IO.FileShare]::ReadWrite); try { $ms = [IO.MemoryStream]::new(); $fs.CopyTo($ms); $ms.ToArray() } finally { $fs.Dispose() } }
function FreePort { $l = [Net.Sockets.TcpListener]::new([Net.IPAddress]::Loopback, 0); $l.Start(); $p = $l.LocalEndpoint.Port; $l.Stop(); $p }
function StartServer($name, $port, [string[]]$extra) {
  $dir = "$root\$name"; New-Item -ItemType Directory -Force $dir | Out-Null
  $a = @('server','--port',"$port",'--data-dir',"$dir\data",'--key-file',"$dir\master.key",'--config',"$dir\envpin-server.yaml") + $extra
  $p = Start-Process -FilePath $e -ArgumentList $a -PassThru -NoNewWindow -RedirectStandardOutput "$dir\out.log" -RedirectStandardError "$dir\err.log"
  $script:pids += $p.Id
  return $p
}
function WaitHealth($url, [switch]$Insecure) {
  for ($i = 0; $i -lt 100; $i++) {
    try { $r = if ($Insecure) { Invoke-WebRequest "$url/api/v1/health" -SkipCertificateCheck -TimeoutSec 2 } else { Invoke-WebRequest "$url/api/v1/health" -TimeoutSec 2 }; if ($r.StatusCode -eq 200) { return $true } } catch { }
    Start-Sleep -Milliseconds 100
  }
  return $false
}
function AdminToken($name) { $t = Get-Content "$root\$name\data\admin-token.txt" -Raw; if ($t -match 'epk_[A-Za-z0-9_-]{43}') { $Matches[0] } }
function Api($method, $url, $token, $body) {
  $h = @{}; if ($token) { $h['Authorization'] = "Bearer $token" }
  try {
    $p = @{ Method = $method; Uri = $url; Headers = $h; TimeoutSec = 20; SkipHttpErrorCheck = $true }
    if ($null -ne $body) { $p['Body'] = $body; $p['ContentType'] = 'application/json' }
    $r = Invoke-WebRequest @p
    [pscustomobject]@{ Status = [int]$r.StatusCode; Body = [string]$r.Content }
  } catch { [pscustomobject]@{ Status = -1; Body = "$_" } }
}
function Mcp($url, $token, $obj) {
  $h = @{ Authorization = "Bearer $token"; Accept = 'application/json, text/event-stream' }
  try { $r = Invoke-WebRequest -Method POST -Uri "$url/mcp" -Headers $h -Body ($obj | ConvertTo-Json -Depth 8 -Compress) -ContentType 'application/json' -SkipHttpErrorCheck -TimeoutSec 60
    [pscustomobject]@{ Status = [int]$r.StatusCode; Body = [string]$r.Content } } catch { [pscustomobject]@{ Status = -1; Body = "$_" } }
}
try {
  # ---- build
  $e = "$root\bin\ep.exe"
  Push-Location $Repo
  go build -o $e ./cmd/ep; $b1 = $LASTEXITCODE
  go build -ldflags "-X github.com/kernelv5/envpin/internal/version.Version=0.1.0" -o "$root\bin\envpin-old.exe" ./cmd/ep; $b2 = $LASTEXITCODE
  Pop-Location
  Add-Result 'build' ($b1 -eq 0 -and $b2 -eq 0) "go build exit $b1 / old-version build exit $b2"

  # ---- C1: start server, configure, login, ping
  $sw = [Diagnostics.Stopwatch]::StartNew()
  $port = FreePort; $url = "http://127.0.0.1:$port"
  $s1 = StartServer 's1' $port @('--mcp-allow-run','--mcp-run-allowlist','cmd')
  $up = WaitHealth $url
  $admin = AdminToken 's1'
  $o1 = & $e configure --yes --port $port 2>&1 | Out-String
  $env:ENVPIN_TOKEN = $admin; $o2 = & $e login 2>&1 | Out-String; $lrc = $LASTEXITCODE; Remove-Item Env:ENVPIN_TOKEN
  $o3 = & $e ping 2>&1 | Out-String; $prc = $LASTEXITCODE
  $sw.Stop()
  Add-Result 'C1 server-configure-login-ping' ($up -and $admin -and $lrc -eq 0 -and $prc -eq 0 -and $o3 -match 'status:\s*ok') ("{0:n1}s; ping: {1}" -f $sw.Elapsed.TotalSeconds, (($o3 -split "`n" | Select-Object -First 4) -join ' | ').Trim())
  $cfgHasTok = (Get-Content $env:ENVPIN_CLIENT_CONFIG -Raw) -match 'epk_'
  Add-Result 'C1 token stored in isolated client config' $cfgHasTok "client config $env:ENVPIN_CLIENT_CONFIG"

  # ---- seed
  $V1 = 'Zx9-ACCEPT-db-password-7731'; $V2 = 'Qk4-ACCEPT-api-key-55120-long'; $V3 = 'short7'
  & $e secrets set DB_PASSWORD $V1 --tag a --tag b --desc 'DESC-ACCEPT-main-postgres' | Out-Null
  & $e secrets set API_KEY $V2 --tag a | Out-Null
  & $e secrets set B_ONLY 'Bb-ACCEPT-only-b-000111' --tag b | Out-Null
  & $e secrets set SHORTY $V3 --tag a --tag b | Out-Null
  & $e secrets set LOG_LEVEL debug --plain --tag a --tag b | Out-Null
  $seedList = & $e show --json 2>&1 | Out-String
  Add-Result 'seed' ($seedList -match 'DB_PASSWORD' -and $seedList -match 'LOG_LEVEL') 'five secrets created in default workspace'

  # ---- C2 (non-shell part): load without hook explains itself
  $o = & $e load --tag a --tag b 2>&1 | Out-String; $rc = $LASTEXITCODE
  Add-Result 'C2 load without hook -> explanatory error' ($rc -ne 0 -and $o -match 'shell init' -and $o -match 'ep run' -and $o -notmatch [regex]::Escape($V1)) "exit $rc; mentions 'shell init' and 'ep run'"

  # ---- C3: masking
  $o = & $e show 2>&1 | Out-String
  $masked = ($o -notmatch [regex]::Escape($V1)) -and ($o -match 'Zx9-\*{8}') -and ($o -notmatch [regex]::Escape($V3)) -and ($o -match 'debug')
  Add-Result 'C3 show masks by default' $masked "first4+******** for long value, short value fully masked, non-sensitive clear"
  $o = & $e secrets get DB_PASSWORD 2>&1 | Out-String
  Add-Result 'C3 secrets get masks by default' ($o -notmatch [regex]::Escape($V1)) ($o.Trim())
  $env:ENVPIN_SECURITY = 'off'; $o = & $e show 2>&1 | Out-String; Remove-Item Env:ENVPIN_SECURITY
  Add-Result 'C3 ENVPIN_SECURITY=off reveals in that process env only' ($o -match [regex]::Escape($V1)) 'value visible with the session variable set'
  $o = & $e show 2>&1 | Out-String
  Add-Result 'C3 masked again without the variable' ($o -notmatch [regex]::Escape($V1)) 'fresh environment is masked'

  # ---- C4: data file has no clear text
  $hits = @()
  foreach ($f in Get-ChildItem "$root\s1\data" -Recurse -File | Where-Object Name -ne 'admin-token.txt') {
    $bytes = ReadShared $f.FullName; $latin = [Text.Encoding]::GetEncoding(28591).GetString($bytes)
    foreach ($needle in @($V1, $V2, $V3, 'Bb-ACCEPT-only-b-000111', 'DESC-ACCEPT-main-postgres')) {
      $n8 = [Text.Encoding]::GetEncoding(28591).GetString([Text.Encoding]::UTF8.GetBytes($needle))
      $n16 = [Text.Encoding]::GetEncoding(28591).GetString([Text.Encoding]::Unicode.GetBytes($needle))
      if ($latin.Contains($n8) -or $latin.Contains($n16)) { $hits += "$($f.Name):$needle" }
    }
  }
  $keyVisible = [Text.Encoding]::GetEncoding(28591).GetString((ReadShared (Get-ChildItem "$root\s1\data" -Recurse -File | Sort-Object Length -Descending | Select-Object -First 1).FullName)).Contains('DB_PASSWORD')
  Add-Result 'C4 data dir contains no clear-text values/descriptions' ($hits.Count -eq 0) ("files scanned: " + ((Get-ChildItem "$root\s1\data" -Recurse -File).Name -join ',') + "; hits: $($hits -join ';'); key names visible (expected, scan works): $keyVisible")

  # ---- C5: read-only cannot write; run-only cannot read
  & $e user add agent 2>&1 | Out-Null
  & $e user grant agent default --read-write 2>&1 | Out-Null
  $ro = ((& $e token create --user agent --read-only --label ro-agent --json 2>&1 | Out-String) | Select-String 'epk_[A-Za-z0-9_-]{43}').Matches.Value
  $rn = ((& $e token create --user agent --run-only --label run-agent --json 2>&1 | Out-String) | Select-String 'epk_[A-Za-z0-9_-]{43}').Matches.Value
  Add-Result 'C5 tokens created' ([bool]$ro -and [bool]$rn) 'read-only and run-only tokens for user agent (read-write grant on default)'
  $w = Api PUT "$url/api/v1/workspaces/default/items/NEWKEY" $ro '{"value":"x-ACCEPT-ro","type":"secret"}'
  $d = Api DELETE "$url/api/v1/workspaces/default/items/API_KEY" $ro $null
  $rd = Api GET "$url/api/v1/workspaces/default/items/API_KEY" $ro $null
  $imp = Api POST "$url/api/v1/workspaces/default/import?format=env" $ro "X_RO=1"
  Add-Result 'C5 read-only token cannot write' ($w.Status -eq 403 -and $d.Status -eq 403 -and $imp.Status -eq 403 -and $rd.Status -eq 200) "PUT $($w.Status), DELETE $($d.Status), import $($imp.Status), GET $($rd.Status)"
  $paths = @(
    @('GET', "/api/v1/workspaces/default/items", $null), @('GET', "/api/v1/workspaces/default/items/DB_PASSWORD", $null),
    @('GET', "/api/v1/workspaces/default/items/DB_PASSWORD/versions", $null), @('GET', "/api/v1/workspaces/default/export?format=env", $null),
    @('GET', "/api/v1/workspaces/default/export?format=json", $null), @('POST', "/api/v1/env", '{"workspace":"default","tags":["a"],"shell":"bash"}'),
    @('POST', "/api/v1/env", '{"workspace":"default","tags":["a"],"shell":"powershell"}'), @('POST', "/api/v1/env", '{"workspace":"default","tags":["a"],"shell":"json"}'),
    @('POST', "/api/v1/backup", '{"passphrase":"Backup-ACCEPT-pass-1"}'))
  $leaks = @(); $codes = @()
  foreach ($p in $paths) { $r = Api $p[0] ($url + $p[1]) $rn $p[2]; $codes += "$($p[0]) $($p[1].Split('?')[0].Replace('/api/v1','')) $($r.Status)"; if ($r.Body.Contains($V1) -or $r.Body.Contains($V2)) { $leaks += $p[1] } }
  $maskedList = Api GET "$url/api/v1/workspaces/default/items?mask=true" $rn $null
  if ($maskedList.Body.Contains($V1)) { $leaks += 'items?mask=true' }
  Add-Result 'C5 run-only token gets no value from any REST route' ($leaks.Count -eq 0) (($codes -join '; ') + "; items?mask=true $($maskedList.Status); leaks: $($leaks.Count)")
  $init = Mcp $url $rn @{ jsonrpc = '2.0'; id = 1; method = 'initialize'; params = @{ protocolVersion = '2025-03-26'; capabilities = @{}; clientInfo = @{ name = 't25'; version = '1' } } }
  $gs = Mcp $url $rn @{ jsonrpc = '2.0'; id = 2; method = 'tools/call'; params = @{ name = 'get_secret'; arguments = @{ workspace = 'default'; key = 'DB_PASSWORD' } } }
  $rnote = Mcp $url $rn @{ jsonrpc = '2.0'; id = 3; method = 'tools/call'; params = @{ name = 'read_note'; arguments = @{ workspace = 'default'; title = 'x' } } }
  $li = Mcp $url $rn @{ jsonrpc = '2.0'; id = 4; method = 'tools/call'; params = @{ name = 'list_items'; arguments = @{ workspace = 'default' } } }
  $mcpLeak = ($gs.Body + $rnote.Body + $li.Body).Contains($V1) -or ($gs.Body + $li.Body).Contains($V2)
  Add-Result 'C5 run-only token gets no value from MCP tools' ($init.Status -eq 200 -and -not $mcpLeak -and $li.Body -match 'DB_PASSWORD' -and $gs.Body -match 'rror|denied|not allowed|forbidden') ("initialize $($init.Status); get_secret: " + $gs.Body.Substring(0, [Math]::Min(160, $gs.Body.Length)) + " ; list_items lists keys without values")
  $gsAdmin = Mcp $url $admin @{ jsonrpc = '2.0'; id = 5; method = 'tools/call'; params = @{ name = 'get_secret'; arguments = @{ workspace = 'default'; key = 'DB_PASSWORD' } } }
  Add-Result 'C5 control: normal token CAN read via MCP (test is meaningful)' ($gsAdmin.Body.Contains($V1)) 'admin get_secret returns the value'

  # ---- C6: run via CLI and MCP without the value in output
  $env:ENVPIN_TOKEN = $rn
  $o = & $e run --tag a --tag b -- cmd /c "echo got=%DB_PASSWORD% & echo err=%DB_PASSWORD% 1>&2" 2>&1 | Out-String; $rc = $LASTEXITCODE
  Remove-Item Env:ENVPIN_TOKEN
  Add-Result 'C6 CLI run with run-only token: value injected, output redacted' ($rc -eq 0 -and $o -match 'got=\[REDACTED:DB_PASSWORD\]' -and $o -match 'err=\[REDACTED:DB_PASSWORD\]' -and -not $o.Contains($V1)) ("exit $rc; " + ($o -replace "\s+", ' ').Trim())
  $env:ENVPIN_TOKEN = $rn
  $o = & $e run --tag a -- cmd /c "exit 7" 2>&1 | Out-String; $rc = $LASTEXITCODE
  Remove-Item Env:ENVPIN_TOKEN
  Add-Result 'C6 exit code of the command is propagated' ($rc -eq 7) "exit $rc"
  $mr = Mcp $url $rn @{ jsonrpc = '2.0'; id = 6; method = 'tools/call'; params = @{ name = 'run_with_secrets'; arguments = @{ command = 'cmd /c echo got=%DB_PASSWORD%'; workspace = 'default'; tags = @('a', 'b') } } }
  Add-Result 'C6 MCP run_with_secrets with run-only token: output redacted' ($mr.Status -eq 200 -and $mr.Body -match 'REDACTED:DB_PASSWORD' -and -not $mr.Body.Contains($V1)) ($mr.Body.Substring(0, [Math]::Min(220, $mr.Body.Length)) -replace "\s+", ' ')
  $mr2 = Mcp $url $rn @{ jsonrpc = '2.0'; id = 7; method = 'tools/call'; params = @{ name = 'run_with_secrets'; arguments = @{ command = 'powershell -c echo hi'; workspace = 'default' } } }
  Add-Result 'C6 MCP allowlist refuses a command outside it' ($mr2.Body -match 'allow' -and $mr2.Body -notmatch '"hi') ($mr2.Body.Substring(0, [Math]::Min(160, $mr2.Body.Length)) -replace "\s+", ' ')
  $logs = (Get-Content "$root\s1\out.log", "$root\s1\err.log" -Raw -ErrorAction SilentlyContinue) -join "`n"
  Add-Result 'server log contains no secret value' (-not $logs.Contains($V1) -and -not $logs.Contains($V2)) "log bytes: $($logs.Length)"
  $aud = Api GET "$url/api/v1/audit" $admin $null
  Add-Result 'audit log has entries with token label and no values' ($aud.Status -eq 200 -and $aud.Body -match 'run-agent' -and -not $aud.Body.Contains($V1) -and -not $aud.Body.Contains($V2)) "audit status $($aud.Status), bytes $($aud.Body.Length)"

  # ---- C7: 0.0.0.0 without TLS refuses; allowed_cidrs rejects other IPs
  $p2 = FreePort; New-Item -ItemType Directory -Force "$root\s2" | Out-Null
  $o = & $e server --address 0.0.0.0 --port $p2 --data-dir "$root\s2\data" --key-file "$root\s2\master.key" --config "$root\s2\envpin-server.yaml" 2>&1 | Out-String; $rc = $LASTEXITCODE
  Add-Result 'C7 0.0.0.0 without TLS refuses to start' ($rc -ne 0 -and $o -match 'TLS') ("exit $rc; " + ($o -replace "\s+", ' ').Trim().Substring(0, [Math]::Min(170, ($o -replace "\s+", ' ').Trim().Length)))
  $lan = (Get-NetIPAddress -AddressFamily IPv4 | Where-Object { $_.IPAddress -notlike '127.*' -and $_.IPAddress -notlike '169.254.*' -and $_.AddressState -eq 'Preferred' } | Select-Object -First 1).IPAddress
  $p3 = FreePort
  $s3 = StartServer 's3' $p3 @('--address', '0.0.0.0', '--tls', '--allowed-cidrs', '10.99.0.0/16')
  $up3 = WaitHealth "https://127.0.0.1:$p3" -Insecure
  $viaLoop = try { (Invoke-WebRequest "https://127.0.0.1:$p3/api/v1/health" -SkipCertificateCheck -SkipHttpErrorCheck -TimeoutSec 5).StatusCode } catch { "ERR $_" }
  $viaLan = try { $r = Invoke-WebRequest "https://${lan}:$p3/api/v1/health" -SkipCertificateCheck -SkipHttpErrorCheck -TimeoutSec 5; "$([int]$r.StatusCode) $($r.Content)" } catch { "ERR $($_.Exception.Message)" }
  $viaLanTok = try { $r = Invoke-WebRequest "https://${lan}:$p3/api/v1/ping" -Headers @{ Authorization = "Bearer $(AdminToken 's3')" } -SkipCertificateCheck -SkipHttpErrorCheck -TimeoutSec 5; "$([int]$r.StatusCode)" } catch { "ERR $($_.Exception.Message)" }
  Add-Result 'C7 TLS server on 0.0.0.0 starts; loopback allowed' ($up3 -and "$viaLoop" -eq '200') "loopback health $viaLoop"
  Add-Result 'C7 allowed_cidrs rejects a client address outside the list (before auth)' ("$viaLan" -match '^403' -and "$viaLanTok" -eq '403') "from $lan (not in 10.99.0.0/16): health -> $viaLan ; ping with valid admin token -> $viaLanTok"
  Stop-Process -Id $s3.Id -Force -ErrorAction SilentlyContinue

  # ---- C8: 50-line .env round trip
  $rand = [Random]::new(42); $map = [ordered]@{}; $lines = @('# generated for T25', '')
  $specials = @('simple', 'with space', 'quote''single', 'dq"double', 'dollar$HOME', 'back`tick', 'hash#inside', 'eq=inside=eq', 'semi;colon', 'pipe|amp&', 'tab	inside', 'ünï-日本-😀', 'back\slash\n', '  lead-trail  ', '$(echo no)')
  for ($i = 1; $i -le 50; $i++) {
    $k = "RT_KEY_{0:d2}" -f $i; $v = $specials[($i - 1) % $specials.Count] + "-" + $rand.Next(100000, 999999); $map[$k] = $v
    $q = if ($v.Contains("'")) { '"' + $v + '"' } else { "'" + $v + "'" }
    $lines += if ($i % 5 -eq 0) { "export $k=$q" } else { "$k=$q" }
  }
  [IO.File]::WriteAllText("$root\in.env", ($lines -join "`n") + "`n", [Text.UTF8Encoding]::new($false))
  $ow1 = & $e workspace new rt1 2>&1 | Out-String; & $e workspace new rt2 2>&1 | Out-Null
  $oi = & $e import "$root\in.env" -w rt1 2>&1 | Out-String
  & $e export -w rt1 --format env --yes -o "$root\out.env" 2>&1 | Out-Null
  & $e import "$root\out.env" -w rt2 2>&1 | Out-Null
  function WsMap($ws) { $j = (Api GET "$url/api/v1/workspaces/$ws/items" $admin $null).Body | ConvertFrom-Json; $m = @{}; foreach ($it in $j.items) { $m[$it.key] = $it.value }; $m }
  $m1 = WsMap 'rt1'; $m2 = WsMap 'rt2'; $bad = @()
  foreach ($k in $map.Keys) { if ($m1[$k] -cne $map[$k]) { $bad += "rt1:$k" }; if ($m2[$k] -cne $map[$k]) { $bad += "rt2:$k" } }
  Add-Result 'C8 50-line .env import -> export -> import gives the same variables' ($m1.Count -eq 50 -and $m2.Count -eq 50 -and $bad.Count -eq 0) ("imported $($m1.Count), re-imported $($m2.Count), mismatches: $($bad.Count) $(($bad | Select-Object -First 6) -join ',') || ws new: $($ow1.Trim()) || import said: $(($oi -replace '\s+',' ').Trim())")

  # ---- C9: backup on one machine restores on another (fresh data dir, different master key)
  $env:ENVPIN_BACKUP_PASSPHRASE = 'Backup-ACCEPT-pass-1'
  $ob = & $e backup -o "$root\full.etb" 2>&1 | Out-String; $brc = $LASTEXITCODE
  $bk = [Text.Encoding]::GetEncoding(28591).GetString([IO.File]::ReadAllBytes("$root\full.etb"))
  Add-Result 'C9 backup written, no clear text inside' ($brc -eq 0 -and -not $bk.Contains($V1) -and -not $bk.Contains('DB_PASSWORD') -and -not $bk.Contains($V2)) "exit $brc, $((Get-Item "$root\full.etb").Length) bytes"
  $p4 = FreePort; $url4 = "http://127.0.0.1:$p4"
  $s4 = StartServer 's4' $p4 @()
  $up4 = WaitHealth $url4; $admin4 = AdminToken 's4'
  $k1 = [Convert]::ToHexString([IO.File]::ReadAllBytes("$root\s1\master.key")); $k4 = [Convert]::ToHexString([IO.File]::ReadAllBytes("$root\s4\master.key"))
  $env:ENVPIN_SERVER = $url4; $env:ENVPIN_TOKEN = $admin4
  $env:ENVPIN_BACKUP_PASSPHRASE = 'wrong-passphrase-xx'
  $ow = & $e restore "$root\full.etb" --yes 2>&1 | Out-String; $wrc = $LASTEXITCODE
  $env:ENVPIN_BACKUP_PASSPHRASE = 'Backup-ACCEPT-pass-1'
  $or = & $e restore "$root\full.etb" --yes 2>&1 | Out-String; $rrc = $LASTEXITCODE
  Remove-Item Env:ENVPIN_SERVER, Env:ENVPIN_TOKEN, Env:ENVPIN_BACKUP_PASSPHRASE
  $g = Api GET "$url4/api/v1/workspaces/default/items/DB_PASSWORD" $admin $null
  $g2 = Api GET "$url4/api/v1/workspaces/rt1/items" $admin $null; $outEnvSample = (Get-Content "$root\out.env" | Select-String "RT_KEY_0[34]=" | ForEach-Object Line) -join " ## "
  $oldTok = Api GET "$url4/api/v1/ping" $admin4 $null
  Add-Result 'C9 wrong passphrase changes nothing' ($wrc -ne 0) "exit $wrc"
  Add-Result 'C9 restore on a second server with a different master key' ($up4 -and $k1 -ne $k4 -and $rrc -eq 0 -and $g.Status -eq 200 -and $g.Body.Contains($V1) -and ($g2.Body | ConvertFrom-Json).count -eq 50) "master keys differ: $($k1 -ne $k4); restore exit $rrc; DB_PASSWORD readable with the ORIGINAL admin token; rt1 has $(($g2.Body | ConvertFrom-Json).count) items; export sample: $outEnvSample; second server's own first-run token now -> $($oldTok.Status)"
  Stop-Process -Id $s4.Id -Force -ErrorAction SilentlyContinue

  # ---- C10: show version
  $o = & $e show version 2>&1 | Out-String; $rc = $LASTEXITCODE
  Add-Result 'C10 show version: client + server, compatible' ($o -match 'Client:' -and $o -match 'Server:' -and $o -match '(?i)status:\s*compatible') (($o -replace "\s+", ' ').Trim())
  $o = & "$root\bin\envpin-old.exe" show version 2>&1 | Out-String
  Add-Result 'C10 show version warns on mismatch' ($o -match '0\.1\.0' -and $o -match 'Server:' -and $o -match '(?i)incompatible|warning') (($o -replace "\s+", ' ').Trim())

  Write-Host "`n==== SUMMARY: $(@($script:res | Where-Object { $_ -like 'PASS*' }).Count) PASS, $(@($script:res | Where-Object { $_ -like 'FAIL*' }).Count) FAIL"
}
finally {
  foreach ($id in $pids) { Stop-Process -Id $id -Force -ErrorAction SilentlyContinue }
  Start-Sleep -Milliseconds 500
  $script:res | Set-Content (Join-Path $env:TEMP 't25-lead-results.txt')
  if ($root -like "$([IO.Path]::GetTempPath())t25-lead-*") { Remove-Item -LiteralPath $root -Recurse -Force -ErrorAction SilentlyContinue }
}
