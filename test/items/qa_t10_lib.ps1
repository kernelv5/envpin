# QA T10 helpers: isolated env + real server + CLI runner. Dot-source this file.
# Usage: . test\items\qa_t10_lib.ps1; Start-QA -Exe <ep.exe> -Port 17760; ...; Stop-QA
$script:fail = 0
function Check($name, $cond, $detail = "") {
  if ($cond) { "PASS $name" } else { "FAIL $name  $detail"; $script:fail++ }
}
function Quote-Arg([string]$a) {
  if ($a -eq "") { return '""' }
  if ($a -notmatch '[\s"]') { return $a }
  $s = $a -replace '(\\*)"', '$1$1\"'
  $s = $s -replace '(\\+)$', '$1$1'
  return '"' + $s + '"'
}
# Runs the CLI. $in = stdin text ($null: closed empty). $envs = hashtable of env overrides for this call.
function EnvCli([string[]]$a, $in = $null, [hashtable]$envs = @{}) {
  $psi = New-Object Diagnostics.ProcessStartInfo; $psi.FileName = $script:Exe; $psi.UseShellExecute = $false
  $psi.RedirectStandardOutput = $psi.RedirectStandardError = $psi.RedirectStandardInput = $true
  $psi.StandardOutputEncoding = [Text.Encoding]::UTF8; $psi.StandardErrorEncoding = [Text.Encoding]::UTF8
  $psi.Arguments = ($a | % { Quote-Arg $_ }) -join ' '
  foreach ($k in $envs.Keys) { if ($null -eq $envs[$k]) { $psi.EnvironmentVariables.Remove($k) } else { $psi.EnvironmentVariables[$k] = [string]$envs[$k] } }
  $p = [Diagnostics.Process]::Start($psi)
  if ($null -ne $in) { $b = (New-Object Text.UTF8Encoding($false)).GetBytes($in); try { $p.StandardInput.BaseStream.Write($b, 0, $b.Length); $p.StandardInput.BaseStream.Flush() } catch {} }
  try { $p.StandardInput.Close() } catch {}
  $o = $p.StandardOutput.ReadToEndAsync(); $e = $p.StandardError.ReadToEndAsync(); $p.WaitForExit()
  [pscustomobject]@{ Code = $p.ExitCode; Out = $o.Result; Err = $e.Result }
}
function Start-QA([string]$Exe, [int]$Port = 17760) {
  $script:Exe = $Exe; $script:Port = $Port
  $script:tmp = Join-Path ([IO.Path]::GetTempPath()) ("envpin-qa10-" + [guid]::NewGuid().ToString("N").Substring(0,8))
  New-Item -ItemType Directory $script:tmp | Out-Null
  $tmp = $script:tmp
  $env:HOME = $env:USERPROFILE = "$tmp\home"; $env:APPDATA = "$tmp\home\AppData"; $env:LOCALAPPDATA = "$tmp\home\Local"; $env:LOCALAPPDATA = "$tmp\home\Local"
  New-Item -ItemType Directory -Force $env:APPDATA, $env:LOCALAPPDATA | Out-Null
  $env:ENVPIN_CONFIG = "$tmp\server.yaml"; $env:ENVPIN_CLIENT_CONFIG = "$tmp\client.yaml"
  $env:ENVPIN_LISTEN_PORT = $Port
  $script:srv = Start-Process -PassThru -WindowStyle Hidden $Exe -ArgumentList "server" -RedirectStandardOutput "$tmp\s.out" -RedirectStandardError "$tmp\s.err"
  Remove-Item Env:ENVPIN_LISTEN_PORT
  for ($i = 0; $i -lt 40; $i++) { Start-Sleep -Milliseconds 300; if (Test-Path "$env:APPDATA\envpin\data\admin-token.txt") { break } }
  $raw = Get-Content "$env:APPDATA\envpin\data\admin-token.txt" -Raw
  $script:admin = [regex]::Match($raw, 'epk_[A-Za-z0-9_\-]+').Value
  Start-Sleep 1
  $null = EnvCli @("configure", "--host", "127.0.0.1", "--port", "$Port", "--yes")
  $r = EnvCli @("login") "$($script:admin)`n"
  if ($r.Code -ne 0) { "login failed: $($r.Err)" }
}
function Stop-QA {
  if ($script:srv) { Stop-Process -Id $script:srv.Id -Force -ErrorAction SilentlyContinue }
  Start-Sleep 1
  Remove-Item -Recurse -Force $script:tmp -ErrorAction SilentlyContinue
}
