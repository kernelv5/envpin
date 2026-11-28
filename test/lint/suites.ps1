$env:Path = [Environment]::GetEnvironmentVariable('Path','Machine') + ';' + [Environment]::GetEnvironmentVariable('Path','User')
$env:Path += ";" + (go env GOPATH) + "\bin"
Set-Location C:\path\to\envpin
$r = go test -count=1 ./... 2>&1 | Out-String
($r -split "`r?`n" | Where-Object { $_ -notmatch '^ok|no test files' }) 
"ok packages: " + (($r -split "`r?`n") | Where-Object { $_ -match '^ok' }).Count
"FAIL lines: " + (($r -split "`r?`n") | Where-Object { $_ -match '^FAIL|^--- FAIL' }).Count
"--- govulncheck"
govulncheck ./... 2>&1 | Select-Object -Last 6
