# QA T16 helpers. Dot-source. Never touches the real HOME/APPDATA: every server gets its own temp tree.
$ErrorActionPreference = 'Continue'
Add-Type -AssemblyName System.Net.Http
$global:EXE = if ($env:QA16_EXE) { $env:QA16_EXE } else { Join-Path $env:TEMP 'qa16_ep.exe' }
$global:Servers = @{}
$global:Fails = 0
function Check($name, $cond, $detail = '') { if ($cond) { "PASS  $name" } else { "FAIL  $name  $detail"; $global:Fails++ } }

function Start-Srv([string]$Name, [int]$Port) {
  $d = Join-Path $env:TEMP ("qa16_" + $Name + "_" + [guid]::NewGuid().ToString('N').Substring(0, 6))
  New-Item -ItemType Directory -Force "$d\home" | Out-Null
  $e = @{ HOME = "$d\home"; USERPROFILE = "$d\home"; APPDATA = "$d\home"; LOCALAPPDATA = "$d\home"
    ENVPIN_CONFIG = "$d\server.yaml"; ENVPIN_CLIENT_CONFIG = "$d\client.yaml"
    ENVPIN_STORAGE_DATA_DIR = "$d\data"; ENVPIN_UNLOCK_KEY_FILE = "$d\master.key"; ENVPIN_LISTEN_PORT = "$Port" }
  $old = @{}; foreach ($k in $e.Keys) { $old[$k] = [Environment]::GetEnvironmentVariable($k); [Environment]::SetEnvironmentVariable($k, $e[$k]) }
  $p = Start-Process -FilePath $EXE -ArgumentList 'server' -PassThru -WindowStyle Hidden -RedirectStandardOutput "$d\server.out" -RedirectStandardError "$d\server.err"
  foreach ($k in $e.Keys) { [Environment]::SetEnvironmentVariable($k, $old[$k]) }
  $url = "http://127.0.0.1:$Port"
  for ($i = 0; $i -lt 50; $i++) { try { $null = Invoke-WebRequest "$url/api/v1/health" -UseBasicParsing -TimeoutSec 2; break } catch { Start-Sleep -Milliseconds 300 } }
  $txt = Get-Content "$d\data\admin-token.txt"
  $tok = ($txt | sls '^admin_token=(.*)').Matches[0].Groups[1].Value
  $pw = ($txt | sls '^web_password=(.*)').Matches[0].Groups[1].Value
  $s = [pscustomobject]@{ Name = $Name; Dir = $d; Port = $Port; Url = $url; Proc = $p; Admin = $tok; WebPw = $pw; Env = $e }
  $global:Servers[$Name] = $s
  $s
}
function Stop-Srvs { foreach ($s in $global:Servers.Values) { Stop-Process -Id $s.Proc.Id -Force -ErrorAction SilentlyContinue } }
function Clean-Srvs { Stop-Srvs; Start-Sleep 1; foreach ($s in $global:Servers.Values) { Remove-Item -Recurse -Force $s.Dir -ErrorAction SilentlyContinue } }

# Raw HTTP: returns Status, Text, Bytes, Headers
function Api($Srv, [string]$Method, [string]$Path, [string]$Token = $null, $Body = $null, [hashtable]$Headers = @{}, [string]$Cookie = $null) {
  $hnd = New-Object System.Net.Http.HttpClientHandler; $hnd.UseCookies = $false; $c = New-Object System.Net.Http.HttpClient ($hnd); $c.Timeout = [TimeSpan]::FromMinutes(5)
  $req = New-Object System.Net.Http.HttpRequestMessage ([System.Net.Http.HttpMethod]::new($Method)), ($Srv.Url + $Path)
  if ($Token) { $req.Headers.TryAddWithoutValidation('Authorization', "Bearer $Token") | Out-Null }
  if ($Cookie) { $req.Headers.TryAddWithoutValidation('Cookie', $Cookie) | Out-Null }
  foreach ($k in $Headers.Keys) { $req.Headers.TryAddWithoutValidation($k, $Headers[$k]) | Out-Null }
  if ($null -ne $Body) {
    if ($Body -is [byte[]]) { $req.Content = New-Object System.Net.Http.ByteArrayContent (, $Body); $req.Content.Headers.ContentType = 'application/octet-stream' }
    elseif ($Body -is [string]) { $req.Content = New-Object System.Net.Http.StringContent ($Body, [Text.Encoding]::UTF8, 'application/json') }
    else { $req.Content = New-Object System.Net.Http.StringContent (($Body | ConvertTo-Json -Depth 8 -Compress), [Text.Encoding]::UTF8, 'application/json') }
  }
  try {
    $r = $c.SendAsync($req).GetAwaiter().GetResult()
    $bytes = $r.Content.ReadAsByteArrayAsync().GetAwaiter().GetResult()
    $hd = @{}; foreach ($h in $r.Headers) { $hd[$h.Key] = ($h.Value -join ',') }; foreach ($h in $r.Content.Headers) { $hd[$h.Key] = ($h.Value -join ',') }
    [pscustomobject]@{ Status = [int]$r.StatusCode; Bytes = $bytes; Text = [Text.Encoding]::UTF8.GetString($bytes); Headers = $hd }
  } catch { [pscustomobject]@{ Status = -1; Bytes = @(); Text = $_.Exception.ToString(); Headers = @{} } } finally { $c.Dispose() }
}
function Json($r) { try { $r.Text | ConvertFrom-Json } catch { $null } }

# CLI as server $Srv with token $Tok. Env additions via $Extra. Stdin text via $In. Returns Code/Out/Err.
function EC($Srv, [string]$Tok, [string[]]$a, [string]$In = $null, [hashtable]$Extra = @{}) {
  $psi = New-Object Diagnostics.ProcessStartInfo; $psi.FileName = $EXE; $psi.UseShellExecute = $false
  $psi.RedirectStandardOutput = $true; $psi.RedirectStandardError = $true; $psi.RedirectStandardInput = $true
  $psi.Arguments = ($a | % { if ($_ -match '[\s"]' -or $_ -eq '') { '"' + ($_ -replace '"', '\"') + '"' } else { $_ } }) -join ' '
  foreach ($k in $Srv.Env.Keys) { $psi.EnvironmentVariables[$k] = $Srv.Env[$k] }
  $psi.EnvironmentVariables.Remove('ENVPIN_LISTEN_PORT')
  $psi.EnvironmentVariables['ENVPIN_SERVER'] = $Srv.Url
  if ($Tok) { $psi.EnvironmentVariables['ENVPIN_TOKEN'] = $Tok }
  foreach ($k in $Extra.Keys) { if ($null -eq $Extra[$k]) { $psi.EnvironmentVariables.Remove($k) } else { $psi.EnvironmentVariables[$k] = $Extra[$k] } }
  $p = [Diagnostics.Process]::Start($psi)
  if ($In) { $p.StandardInput.Write($In) }; $p.StandardInput.Close()
  $o = $p.StandardOutput.ReadToEndAsync(); $e = $p.StandardError.ReadToEndAsync(); $p.WaitForExit()
  [pscustomobject]@{ Code = $p.ExitCode; Out = $o.Result; Err = $e.Result }
}
function PutItem($Srv, $Tok, $ws, $key, $value, $extra = @{}) {
  $b = @{ value = $value } + $extra
  Api $Srv PUT "/api/v1/workspaces/$ws/items/$key" $Tok $b
}
function IndexOfBytes([byte[]]$hay, [byte[]]$needle) {
  if ($needle.Length -eq 0) { return -1 }
  $lim = $hay.Length - $needle.Length
  for ($i = 0; $i -le $lim; $i++) { if ($hay[$i] -eq $needle[0]) { $j = 1; while ($j -lt $needle.Length -and $hay[$i + $j] -eq $needle[$j]) { $j++ }; if ($j -eq $needle.Length) { return $i } } }
  -1
}


