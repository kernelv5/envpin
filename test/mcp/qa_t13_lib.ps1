# QA helper for T13 (MCP). Dot-source from pwsh 7:  . test\mcp\qa_t13_lib.ps1 ; Start-QA -Flags @('--mcp-allow-run')
$ErrorActionPreference = 'Stop'
$script:Fails = @()
function Check { param([string]$Name, $Got, $Want)
  if ("$Got" -eq "$Want") { Write-Host "ok    $Name" } else { Write-Host "FAIL  $Name : got [$Got] want [$Want]"; $script:Fails += $Name } }
function CheckTrue { param([string]$Name, [bool]$Cond, $Info = '')
  if ($Cond) { Write-Host "ok    $Name" } else { Write-Host "FAIL  $Name : $Info"; $script:Fails += $Name } }

function Start-QA {
  param([string[]]$Flags = @(), [hashtable]$ExtraEnv = @{}, [string]$Exe = (Join-Path $env:TEMP 'qa13\t13mcpsrv.exe'))
  $script:QA = Join-Path $env:TEMP ('qa13_' + [guid]::NewGuid().ToString('N').Substring(0,8))
  foreach ($d in 'home','appdata','data','work') { New-Item -ItemType Directory -Force "$script:QA\$d" | Out-Null }
  $script:Port = Get-Random -Min 20000 -Max 40000
  $env:HOME = "$script:QA\home"; $env:USERPROFILE = "$script:QA\home"; $env:APPDATA = "$script:QA\appdata"; $env:LOCALAPPDATA = "$script:QA\appdata"
  $env:ENVPIN_CONFIG = "$script:QA\server.yaml"; $env:ENVPIN_CLIENT_CONFIG = "$script:QA\client.yaml"
  $env:ENVPIN_STORAGE_DATA_DIR = "$script:QA\data"; $env:ENVPIN_UNLOCK_KEY_FILE = "$script:QA\master.key"
  $env:ENVPIN_LISTEN_PORT = "$script:Port"
  foreach ($k in $ExtraEnv.Keys) { Set-Item "env:$k" $ExtraEnv[$k] }
  $argList = @('server') + $Flags
  $script:Srv = Start-Process -FilePath $Exe -ArgumentList $argList -PassThru -RedirectStandardOutput "$script:QA\server.out" -RedirectStandardError "$script:QA\server.err" -WindowStyle Hidden
  for ($i = 0; $i -lt 40; $i++) { Start-Sleep -Milliseconds 300; try { Invoke-RestMethod "http://127.0.0.1:$script:Port/api/v1/health" | Out-Null; break } catch {} }
  $script:Base = "http://127.0.0.1:$script:Port"
  $script:Adm = (Get-Content "$script:QA\data\admin-token.txt" | Select-String 'epk_\S+').Matches[0].Value
  foreach ($k in $ExtraEnv.Keys) { Remove-Item "env:$k" -ErrorAction SilentlyContinue }
  Write-Host "QA=$script:QA port=$script:Port pid=$($script:Srv.Id)"
}
function Stop-QA { param([switch]$Keep)
  if ($script:Srv -and -not $script:Srv.HasExited) { Stop-Process -Id $script:Srv.Id -Force -ErrorAction SilentlyContinue }
  Start-Sleep -Milliseconds 500
  if (-not $Keep -and $script:QA) { Remove-Item -Recurse -Force $script:QA -ErrorAction SilentlyContinue } }

function Api { param([string]$M, [string]$P, $Body, [string]$Tok = $script:Adm)
  $req = @{ Uri = "$script:Base$P"; Method = $M; Headers = @{ Authorization = "Bearer $Tok" }; SkipHttpErrorCheck = $true }
  if ($null -ne $Body) { $req.Body = [Text.Encoding]::UTF8.GetBytes(($Body | ConvertTo-Json -Depth 6 -Compress)); $req.ContentType = 'application/json' }
  $r = Invoke-WebRequest @req
  $j = $null; try { $j = $r.Content | ConvertFrom-Json -Depth 30 } catch {}
  [pscustomobject]@{ Status = [int]$r.StatusCode; Json = $j; Raw = [string]$r.Content } }

# Raw MCP POST. $Body is an object (serialized) unless -Raw is given.
function Mcp { param([string]$Tok, $Body, [string]$Raw, [hashtable]$Headers = @{}, [string]$Method = 'POST', [string]$Path = '/mcp')
  $h = @{} + $Headers
  if ($Tok) { $h['Authorization'] = "Bearer $Tok" }
  $req = @{ Uri = "$script:Base$Path"; Method = $Method; Headers = $h; SkipHttpErrorCheck = $true; UseBasicParsing = $true }
  if ($PSBoundParameters.ContainsKey('Raw')) { $req.Body = [Text.Encoding]::UTF8.GetBytes($Raw); $req.ContentType = 'application/json' }
  elseif ($null -ne $Body) { $req.Body = [Text.Encoding]::UTF8.GetBytes(($Body | ConvertTo-Json -Depth 10 -Compress)); $req.ContentType = 'application/json' }
  $r = Invoke-WebRequest @req
  $j = $null; try { $j = $r.Content | ConvertFrom-Json -Depth 30 } catch {}
  [pscustomobject]@{ Status = [int]$r.StatusCode; Json = $j; Raw = [string]$r.Content; Headers = $r.Headers } }
$script:IdN = 0
function Rpc { param([string]$Tok, [string]$Method, $Params, [hashtable]$Headers = @{})
  $script:IdN++
  $b = [ordered]@{ jsonrpc = '2.0'; id = $script:IdN; method = $Method }
  if ($null -ne $Params) { $b.params = $Params }
  Mcp -Tok $Tok -Body $b -Headers $Headers }
function Tool { param([string]$Tok, [string]$Name, $A)
  $r = Rpc -Tok $Tok -Method 'tools/call' -Params @{ name = $Name; arguments = $A }
  [pscustomobject]@{ Status = $r.Status; Raw = $r.Raw; Err = $r.Json.error; IsError = $r.Json.result.isError; Text = ($r.Json.result.content | select -First 1).text; S = $r.Json.result.structuredContent } }

function Seed-QA {
  Api POST '/api/v1/workspaces' @{ name = 'other' } | Out-Null
  function Put($ws, $k, $v, $tags, $extra = @{}) { $o = @{ value = $v; tags = @($tags) } + $extra; $r = Api PUT "/api/v1/workspaces/$ws/items/$k" $o; if ($r.Status -ge 300) { Write-Host "seed $k -> $($r.Status) $($r.Raw)" } }
  $script:V = [ordered]@{ SEC_A = 'alphaSecretValue111'; SEC_B = 'bravoSecretValue222'; SEC_NONE = 'untaggedSecretValue444'; SEC_QUOTE = 'he said "hi" & ''yo'' $HOME %PATH% ; rm -rf'; SEC_NL = "line1secret`nline2secret"; SEC_UNI = "p$([char]0xE4)ssw$([char]0xF6)rd-$([char]0x65E5)$([char]0x672C)"; SEC_SHORT = 'abc'; SEC_OTHER = 'otherWorkspaceSecret999' }
  Put 'default' SEC_A $V.SEC_A @('a'); Put 'default' SEC_B $V.SEC_B @('b'); Put 'default' SEC_NONE $V.SEC_NONE @()
  Put 'default' SEC_QUOTE $V.SEC_QUOTE @('a'); Put 'default' SEC_NL $V.SEC_NL @('a'); Put 'default' SEC_UNI $V.SEC_UNI @('a'); Put 'default' SEC_SHORT $V.SEC_SHORT @('a')
  Put 'default' CFG_PLAIN 'plainConfigValue555' @('a') @{ sensitive = $false }
  Put 'default' SEC_EXPIRED 'expiredSecretValue666' @('a') @{ expires_at = (Get-Date).ToUniversalTime().AddDays(-1).ToString('o') }
  Put 'other' SEC_OTHER $V.SEC_OTHER @('o')
  $r = Api PUT '/api/v1/workspaces/default/items/MY_NOTE' @{ type = 'note'; value = 'noteBodyTextXYZ private'; tags = @('n') }; if ($r.Status -ge 300) { Write-Host "note -> $($r.Status) $($r.Raw)" }
  $script:NoteBody = 'noteBodyTextXYZ private'
  # users + tokens
  $r = Api POST '/api/v1/users' @{ name = 'reader'; role = 'user' }; if ($r.Status -ge 300) { Write-Host "user $($r.Raw)" }
  $r = Api POST '/api/v1/users/reader/grants' @{ workspace = 'default'; access = 'read' }; if ($r.Status -ge 300) { Write-Host "grant $($r.Raw)" }
  $t = Api POST '/api/v1/tokens' @{ user = 'reader'; label = 'reader-laptop'; ttl = '24h' }; $script:Reader = $t.Json.token
  $t = Api POST '/api/v1/tokens' @{ run_only = $true; workspaces = @('default'); label = 'claude-code laptop' }; $script:Agent = $t.Json.token; $script:AgentId = $t.Json.id
  $t = Api POST '/api/v1/tokens' @{ run_only = $true; workspaces = @('default'); label = 'second agent' }; $script:Agent2 = $t.Json.token; $script:Agent2Id = $t.Json.id
  $t = Api POST '/api/v1/tokens' @{ run_only = $true; workspaces = @('default'); label = 'to-revoke' }; $script:Revoked = $t.Json.token; $script:RevokedId = $t.Json.id
  Api DELETE "/api/v1/tokens/$script:RevokedId" | Out-Null
  $t = Api POST '/api/v1/tokens' @{ run_only = $true; workspaces = @('default'); label = 'expiring'; ttl = '2s' }; $script:Expiring = $t.Json.token; if (-not $script:Expiring) { Write-Host "ttl 2s -> $($t.Raw)" }
  $t = Api POST '/api/v1/tokens' @{ read_only = $true; label = 'admin-readonly' }; $script:AdmRO = $t.Json.token
  Write-Host "seeded. agent=$($script:Agent.Substring(0,8)).. reader=$($script:Reader.Substring(0,8))..."
}
function Audit { param([string]$Q = '') (Api GET "/api/v1/audit?limit=500$Q").Json }



