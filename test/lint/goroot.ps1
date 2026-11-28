$env:Path = [Environment]::GetEnvironmentVariable('Path','Machine') + ';' + [Environment]::GetEnvironmentVariable('Path','User')
Remove-Item Env:GOROOT -ErrorAction SilentlyContinue
Set-Location C:\path\to\envpin
go test -count=1 -v ./test/lint 2>&1 | Select-String 'GOROOT env'
