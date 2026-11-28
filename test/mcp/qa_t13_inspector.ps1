. "$PSScriptRoot\qa_t13_lib.ps1"
Start-QA -Flags @('--mcp-allow-run')
try {
Seed-QA
$url = "$Base/mcp"
function Insp { param([string[]]$More, [string]$Tok)
  $a = @('-y','@modelcontextprotocol/inspector','--cli',$url,'--transport','http','--header',"Authorization: Bearer $Tok") + $More
  $o = & npx.cmd @a 2>&1 | Out-String; "exit=$LASTEXITCODE`n$o" }
Write-Host "=== tools/list (agent)"; (Insp @('--method','tools/list') $Agent).Substring(0,1500)
Write-Host "=== list_items"; Insp @('--method','tools/call','--tool-name','list_items','--tool-arg','workspace=default','--tool-arg','tags=a') $Agent | % { $_.Substring(0,[Math]::Min(900,$_.Length)) }
Write-Host "=== run_with_secrets echo"; Insp @('--method','tools/call','--tool-name','run_with_secrets','--tool-arg','command=cmd /c echo %SEC_A%','--tool-arg','workspace=default') $Agent
Write-Host "=== get_secret run-only"; Insp @('--method','tools/call','--tool-name','get_secret','--tool-arg','workspace=default','--tool-arg','key=SEC_A') $Agent
Write-Host "=== get_secret reader"; Insp @('--method','tools/call','--tool-name','get_secret','--tool-arg','workspace=default','--tool-arg','key=SEC_A') $Reader
Write-Host "=== bad token"; Insp @('--method','tools/list') 'epk_wrong' | % { $_.Substring(0,[Math]::Min(600,$_.Length)) }
Write-Host "=== revoked"; Insp @('--method','tools/list') $Revoked | % { $_.Substring(0,[Math]::Min(400,$_.Length)) }
} finally { Stop-QA }
