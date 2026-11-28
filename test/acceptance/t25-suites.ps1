# T25 (lead): full static + test suites on the working tree. pwsh 7, run from PowerShell (not Git Bash).
param([string]$Repo = (Resolve-Path "$PSScriptRoot\..\..").Path)
$ErrorActionPreference = 'Continue'
$env:Path = [Environment]::GetEnvironmentVariable('Path','Machine') + ';' + [Environment]::GetEnvironmentVariable('Path','User')
$env:Path += ";$(go env GOPATH)\bin"
Push-Location $Repo
try {
  "go: $(go version)"
  $f = gofmt -l . ; "gofmt -l: $(@($f).Count) files"
  go build ./...; "go build exit $LASTEXITCODE"
  go vet ./...; "go vet exit $LASTEXITCODE"
  $t = go test -count=1 ./... 2>&1
  "go test (windows): ok=$(@($t | Select-String '^ok').Count) FAIL=$(@($t | Select-String '^(FAIL|--- FAIL)').Count) exit $LASTEXITCODE"
  $t | Select-String '^(FAIL|--- FAIL)' | ForEach-Object Line
  foreach ($os in 'windows', 'linux', 'darwin') { $env:GOOS = $os; "golangci-lint GOOS=${os}: $((golangci-lint run ./... 2>&1 | Select-Object -Last 1))"; }
  Remove-Item Env:GOOS
  "govulncheck: $((govulncheck ./... 2>&1 | Select-Object -Last 1))"
  $tmp = Join-Path $env:TEMP ("t25-x-" + [guid]::NewGuid().ToString('N').Substring(0, 8)); New-Item -ItemType Directory $tmp | Out-Null
  foreach ($t2 in 'linux/amd64', 'linux/arm64', 'darwin/amd64', 'darwin/arm64', 'windows/amd64') {
    $o, $a = $t2.Split('/'); $env:GOOS = $o; $env:GOARCH = $a; $env:CGO_ENABLED = '0'
    go build -o (Join-Path $tmp "envpin-$o-$a") ./cmd/ep; "cross build ${t2}: exit $LASTEXITCODE"
  }
  Remove-Item Env:GOOS, Env:GOARCH, Env:CGO_ENABLED
  if ($tmp -like '*\t25-x-*') { Remove-Item -LiteralPath $tmp -Recurse -Force }
  "== test/shell/run.ps1 (real bash, zsh, PowerShell 5.1, pwsh 7 hooks)"
  $r = pwsh -NoProfile -File test/shell/run.ps1 2>&1; "run.ps1 exit $LASTEXITCODE; PASS lines=$(@($r | Select-String '--- PASS').Count) FAIL lines=$(@($r | Select-String '--- FAIL').Count)"
  "== WSL go test -race ./..."
  $wslRepo = (wsl -d Ubuntu -- wslpath -a ($Repo -replace '\\', '/')).Trim()
  $w = wsl -d Ubuntu -- bash -lc "cd '$wslRepo' && export GOCACHE=/tmp/gocache GOPATH=/tmp/gopath GOFLAGS=-buildvcs=false && go vet ./... && go test -race -count=1 ./... 2>&1"
  "wsl race: ok=$(@($w | Select-String '^ok').Count) FAIL=$(@($w | Select-String '^(FAIL|--- FAIL)').Count) exit $LASTEXITCODE"
  $w | Select-String '^(FAIL|--- FAIL)' | ForEach-Object Line
}
finally { Pop-Location }
