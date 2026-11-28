$env:Path = [Environment]::GetEnvironmentVariable('Path','Machine') + ';' + [Environment]::GetEnvironmentVariable('Path','User')
$q = "$env:TEMP\qa26"
Set-Location C:\path\to\envpin
go build -o "$q\envpin-t26-new.exe" ./cmd/ep; "new=$LASTEXITCODE"
Set-Location "$q\head"
go build -o "$q\envpin-t26-head.exe" ./cmd/ep; "head=$LASTEXITCODE"
& "$q\envpin-t26-new.exe" --help | Select-Object -First 60
