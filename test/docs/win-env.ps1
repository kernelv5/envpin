# dot-source: . win-env.ps1 -Root <tempdir>   (sets isolated env + helper functions)
param([string]$Root)
$PSStyle.OutputRendering = "PlainText"
$st = Get-Content "$Root\state.json" | ConvertFrom-Json
$env:USERPROFILE="$Root\home"; $env:HOME="$Root\home"; $env:APPDATA="$Root\home\AppData\Roaming"; $env:LOCALAPPDATA="$Root\home\AppData\Local"
Remove-Item Env:ENVPIN_* -ErrorAction SilentlyContinue
$env:Path = "$Root\bin;" + $env:Path
$global:Port = $st.port
$global:S = "http://127.0.0.1:$($st.port)"
$global:AdminTok = ((Get-Content $st.tokfile | Where-Object { $_ -like 'admin_token=*' }) -replace '^admin_token=','').Trim()
$global:WebPw = ((Get-Content $st.tokfile | Where-Object { $_ -like 'web_password=*' }) -replace '^web_password=','').Trim()
function global:Rn($label, [scriptblock]$b) {
  Write-Host "--- $label"
  $out = & $b 2>&1 | Out-String
  $code = $LASTEXITCODE
  Write-Host ($out.TrimEnd()); Write-Host "[exit=$code]"
}
