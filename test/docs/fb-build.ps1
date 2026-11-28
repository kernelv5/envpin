# fb: fresh build of the Windows and Linux binaries into a new unique temp root. usage: powershell -File fb-build.ps1 ; prints the root
$env:Path = [Environment]::GetEnvironmentVariable('Path','Machine') + ';' + [Environment]::GetEnvironmentVariable('Path','User')
$root = Join-Path $env:TEMP ("fb-" + [guid]::NewGuid().ToString('N').Substring(0,8))
New-Item -ItemType Directory $root | Out-Null
Set-Content -Path (Join-Path $env:TEMP 'fb-root.txt') -Value $root
Set-Location (Join-Path $PSScriptRoot '..\..')
go build -o (Join-Path $root 'envpin-fb.exe') ./cmd/ep; "win build rc=$LASTEXITCODE"
$env:GOOS = 'linux'; $env:GOARCH = 'amd64'; $env:CGO_ENABLED = '0'
go build -o (Join-Path $root 'envpin-fb-linux') ./cmd/ep; "linux build rc=$LASTEXITCODE"
Get-ChildItem $root | Select-Object Name, Length
