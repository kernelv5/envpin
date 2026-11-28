$env:Path = [Environment]::GetEnvironmentVariable('Path','Machine') + ';' + [Environment]::GetEnvironmentVariable('Path','User')
$env:Path += ";" + (go env GOPATH) + "\bin"
Set-Location C:\path\to\envpin
golangci-lint --version
"--- windows"; golangci-lint run ./... 2>&1 | Select-Object -Last 8; "exit=$LASTEXITCODE"
"--- linux/amd64 via GOOS (windows host)"; $env:GOOS='linux'; golangci-lint run ./... 2>&1 | Select-Object -Last 8; "exit=$LASTEXITCODE"
"--- darwin/amd64"; $env:GOOS='darwin'; $env:GOARCH='amd64'; golangci-lint run ./... 2>&1 | Select-Object -Last 8; "exit=$LASTEXITCODE"
"--- darwin/arm64"; $env:GOARCH='arm64'; golangci-lint run ./... 2>&1 | Select-Object -Last 8; "exit=$LASTEXITCODE"
