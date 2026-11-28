# fc: PowerShell fence of docs/cli.md in an isolated profile. Run with -NoProfile.
$ErrorActionPreference = 'Continue'
$root = Join-Path $env:TEMP ('fc-t24-' + [guid]::NewGuid().ToString('N').Substring(0,8))
New-Item -ItemType Directory -Path $root | Out-Null
$exe = Join-Path $root 'ep.exe'
$bin = Join-Path $root 'bin'; New-Item -ItemType Directory -Path $bin | Out-Null
$repo = 'C:\path\to\envpin'
$env:Path = [Environment]::GetEnvironmentVariable('Path','Machine') + ';' + [Environment]::GetEnvironmentVariable('Path','User')
Push-Location $repo; & go build -o $exe ./cmd/ep; Pop-Location
if (-not (Test-Path $exe)) { 'BUILD FAILED'; exit 1 }
Copy-Item $exe (Join-Path $bin 'ep.exe')
$h = Join-Path $root 'home'; New-Item -ItemType Directory -Path $h | Out-Null
$env:HOME = $h; $env:USERPROFILE = $h; $env:APPDATA = Join-Path $h 'AppData'; $env:LOCALAPPDATA = Join-Path $h 'Local'
New-Item -ItemType Directory -Path $env:APPDATA | Out-Null
Get-ChildItem Env: | Where-Object { $_.Name -like 'ENVPIN_*' } | ForEach-Object { Remove-Item "Env:$($_.Name)" }
$env:Path = "$bin;$env:Path"
$port = Get-Random -Minimum 20000 -Maximum 35000
$sp = Start-Process -FilePath $exe -ArgumentList @('server','--port',"$port") -PassThru -WindowStyle Hidden -RedirectStandardOutput (Join-Path $root 's.out') -RedirectStandardError (Join-Path $root 's.err')
try {
  for ($i=0; $i -lt 60; $i++) { Start-Sleep -Milliseconds 300; try { Invoke-RestMethod "http://127.0.0.1:$port/api/v1/version" | Out-Null; break } catch {} }
  $tf = Join-Path $env:APPDATA 'envpin\data\admin-token.txt'
  $tok = ((Get-Content $tf) | Where-Object { $_ -like 'admin_token=*' }) -replace '^admin_token=',''
  "127.0.0.1`n$port`n" | & ep configure | Out-Null
  $env:ENVPIN_TOKEN = $tok; & ep login | Out-Null; Remove-Item Env:ENVPIN_TOKEN
  'pv-ps' | & ep secrets set PSV --plain | Out-Null
  $ver = $PSVersionTable.PSVersion.ToString(); "== PowerShell $ver"
  # the fence, verbatim from docs/cli.md
  $doc = Get-Content (Join-Path $repo 'docs\cli.md') -Raw
  $m = [regex]::Match($doc, '```powershell\r?\n(Invoke-Expression \(& ep shell init powershell \| Out-String\))\r?\n```')
  if (-not $m.Success) { 'FENCE NOT FOUND'; exit 1 }
  $fence = $m.Groups[1].Value; "fence: $fence"
  $errs = $null; $tokens = $null
  [void][System.Management.Automation.Language.Parser]::ParseInput($fence, [ref]$tokens, [ref]$errs); "parse errors: $($errs.Count)"
  Invoke-Expression $fence
  "envpin is: " + (Get-Command ep).CommandType
  & ep load; "load rc ok; PSV=$env:PSV"
  & ep secrets get NOPE 2>&1 | Out-Null; "LASTEXITCODE after failure: $LASTEXITCODE"
} finally {
  if ($sp -and -not $sp.HasExited) { Stop-Process -Id $sp.Id -Force }
  Start-Sleep -Milliseconds 800
  if ($root -like (Join-Path $env:TEMP 'fc-t24-*') -and (Test-Path $root)) { Remove-Item -Recurse -Force $root }
}
