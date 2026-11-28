# T09 QA smoke: configure/login/ping/status/workspace/user/token against a real HTTP server.
# Usage: powershell -File test/EnvCli/t09_e2e.ps1 -Exe <path\to\ep.exe> [-Port 17750]
param([Parameter(Mandatory)][string]$Exe, [int]$Port = 17750)
$ErrorActionPreference = "Stop"
$tmp = Join-Path ([IO.Path]::GetTempPath()) ("envpin-t09-" + [guid]::NewGuid().ToString("N").Substring(0,8))
New-Item -ItemType Directory $tmp | Out-Null
$fail = 0
function Check($name, $cond) { if ($cond) { "PASS $name" } else { "FAIL $name"; $script:fail++ } }
function EnvCli([string[]]$a, [string]$in = "") {
  $psi = New-Object Diagnostics.ProcessStartInfo; $psi.FileName = $Exe; $psi.UseShellExecute = $false
  $psi.RedirectStandardOutput = $psi.RedirectStandardError = $psi.RedirectStandardInput = $true
  $psi.Arguments = ($a | % { if ($_ -match '[\s"]') { '"' + ($_ -replace '"','\"') + '"' } else { $_ } }) -join ' '
  $p = [Diagnostics.Process]::Start($psi); if ($in) { $p.StandardInput.Write($in) }; $p.StandardInput.Close()
  $o = $p.StandardOutput.ReadToEndAsync(); $e = $p.StandardError.ReadToEndAsync(); $p.WaitForExit()
  [pscustomobject]@{ Code = $p.ExitCode; Out = $o.Result; Err = $e.Result }
}
$env:HOME = $env:USERPROFILE = "$tmp\home"; $env:APPDATA = "$tmp\home\AppData"
$env:ENVPIN_CONFIG = "$tmp\server.yaml"; $env:ENVPIN_CLIENT_CONFIG = "$tmp\client.yaml"
$env:ENVPIN_LISTEN_PORT = $Port
$srv = Start-Process -PassThru -WindowStyle Hidden $Exe -ArgumentList "server" -RedirectStandardOutput "$tmp\s.out" -RedirectStandardError "$tmp\s.err"
Remove-Item Env:ENVPIN_LISTEN_PORT
try {
  Start-Sleep 4
  $tok = ((Get-Content "$tmp\home\AppData\envpin\data\admin-token.txt" | sls 'admin_token=').ToString() -split '=')[1].Trim()
  Check "configure --yes" ((EnvCli @("configure","--host","127.0.0.1","--port","$Port","--yes")).Code -eq 0)
  $r = EnvCli @("login") "bogus`n"; Check "bad token rejected" ($r.Code -ne 0)
  Check "bad token not saved" (-not ((Get-Content $env:ENVPIN_CLIENT_CONFIG -Raw) -match 'token'))
  Check "login via stdin" ((EnvCli @("login") "$tok`n").Code -eq 0)
  Check "config owner-only" (((icacls $env:ENVPIN_CLIENT_CONFIG) -join "`n") -notmatch 'BUILTIN\\Users|Everyone|Authenticated Users')
  Check "ping" ((EnvCli @("ping")).Out -match 'status: ok')
  foreach ($c in @(@("ping"),@("status"),@("show","version"),@("workspace","show"),@("workspace","list"),@("user","list"),@("token","list"))) {
    $r = EnvCli ($c + "--json"); $ok = $true; try { $null = $r.Out | ConvertFrom-Json } catch { $ok = $false }
    Check ("json: " + ($c -join ' ')) ($ok -and $r.Code -eq 0)
  }
  Check "workspace new" ((EnvCli @("workspace","new","dev")).Code -eq 0)
  Check "workspace select" ((EnvCli @("workspace","select","dev")).Code -eq 0)
  Check "-w override" ((EnvCli @("workspace","show","-w","default")).Out.Trim() -eq "default")
  Check "user add" ((EnvCli @("user","add","agent")).Code -eq 0)
  Check "user grant" ((EnvCli @("user","grant","agent","dev","--read")).Code -eq 0)
  $r = EnvCli @("token","create","--user","agent","-w","dev","--run-only","--ttl","1h","--json")
  Check "token create prints token once" (($r.Out | ConvertFrom-Json).token -like 'epk_*')
  Check "token list hides tokens" ((EnvCli @("token","list")).Out -notmatch 'epk_')
  $env:ENVPIN_SERVER = "http://127.0.0.1:1"
  $r = EnvCli @("ping"); Check "server down -> exit 1 + friendly" ($r.Code -eq 1 -and $r.Err -match 'cannot reach server')
  Remove-Item Env:ENVPIN_SERVER
  $env:ENVPIN_SERVER = "http://127.0.0.1:1"; $env:ENVPIN_TOKEN = $tok
  $r = EnvCli @("login"); Check "login refuses ENVPIN_SERVER mismatch" ($r.Code -ne 0 -and $r.Err -match 'ENVPIN_SERVER points to')
  Remove-Item Env:ENVPIN_SERVER, Env:ENVPIN_TOKEN
  Check "env override not persisted" ((Get-Content $env:ENVPIN_CLIENT_CONFIG -Raw) -notmatch '1:1\b')
} finally {
  Stop-Process -Id $srv.Id -Force -ErrorAction SilentlyContinue
  Start-Sleep 1; Remove-Item -Recurse -Force $tmp -ErrorAction SilentlyContinue
}
if ($fail) { "$fail check(s) failed"; exit 1 } else { "all passed" }




