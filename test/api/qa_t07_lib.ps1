# QA helper for T07 REST API checks. Dot-source from pwsh 7:  . test\api\qa_t07_lib.ps1
# Requires $script:Base (e.g. http://127.0.0.1:17731).
$script:Fails = @()
function Call {
    param([string]$Method, [string]$Path, [string]$Token, $Body, [hashtable]$Headers = @{}, [string]$RawBody, $Session)
    $h = @{} + $Headers
    if ($Token) { $h['Authorization'] = "Bearer $Token" }
    $p = @{ Uri = "$script:Base$Path"; Method = $Method; Headers = $h; SkipHttpErrorCheck = $true; UseBasicParsing = $true }
    # pwsh 7 persists -Headers into the session object; clear so each call sends only its own headers
    if ($Session) { $Session.Headers.Clear(); $p['WebSession'] = $Session }
    if ($PSBoundParameters.ContainsKey('RawBody')) { $p['Body'] = [Text.Encoding]::UTF8.GetBytes($RawBody); $p['ContentType'] = 'application/json' }
    elseif ($null -ne $Body) { $p['Body'] = [Text.Encoding]::UTF8.GetBytes(($Body | ConvertTo-Json -Depth 8 -Compress)); $p['ContentType'] = 'application/json' }
    $r = Invoke-WebRequest @p
    $json = $null
    try { if ($r.Content) { $json = $r.Content | ConvertFrom-Json -Depth 20 } } catch {}
    [pscustomobject]@{ Status = [int]$r.StatusCode; Json = $json; Raw = [string]$r.Content; Headers = $r.Headers }
}
function Check {
    param([string]$Name, $Got, $Want)
    if ("$Got" -eq "$Want") { Write-Host "ok    $Name" } else { Write-Host "FAIL  $Name : got [$Got] want [$Want]"; $script:Fails += $Name }
}
function CheckErr {
    param([string]$Name, $Resp, [int]$Status, [string]$Code)
    $okShape = $Resp.Json -and $Resp.Json.error -and $Resp.Json.error.code -and $Resp.Json.error.message
    if ($Resp.Status -eq $Status -and $okShape -and $Resp.Json.error.code -eq $Code) { Write-Host "ok    $Name ($Status $Code)" }
    else { Write-Host "FAIL  $Name : got $($Resp.Status) $($Resp.Raw.Trim()) want $Status $Code"; $script:Fails += $Name }
}
