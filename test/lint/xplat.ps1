$env:Path = [Environment]::GetEnvironmentVariable('Path','Machine') + ';' + [Environment]::GetEnvironmentVariable('Path','User')
Set-Location C:\path\to\envpin
foreach ($t in 'windows/amd64','linux/amd64','linux/arm64','darwin/amd64','darwin/arm64') {
  $o,$a = $t.Split('/'); $env:GOOS=$o; $env:GOARCH=$a; $env:CGO_ENABLED='0'
  $b = (go build ./... 2>&1 | Out-String).Trim(); $bc=$LASTEXITCODE
  $v = (go vet ./... 2>&1 | Out-String).Trim(); $vc=$LASTEXITCODE
  "$t build=$bc vet=$vc"; if($b){$b}; if($v){$v}
}
Remove-Item Env:GOOS; Remove-Item Env:GOARCH; Remove-Item Env:CGO_ENABLED
"--- native"
go build ./...; "build=$LASTEXITCODE"
go vet ./...; "vet=$LASTEXITCODE"
"gofmt -l:"; gofmt -l .
"--- HEAD tree QA tests"
Copy-Item internal\crypto\t26_qa_test.go $env:TEMP\qa26\head\internal\crypto\ ; Copy-Item internal\store\t26_qa_test.go $env:TEMP\qa26\head\internal\store\; Copy-Item internal\api\t26_qa_test.go $env:TEMP\qa26\head\internal\api\
Set-Location $env:TEMP\qa26\head
go test -count=1 -v -run T26QA ./internal/crypto ./internal/store ./internal/api 2>&1 | Select-String 'history|PASS|FAIL|ok|Set-Cookie'
