param([string]$Base, [string]$Admin)
. "$PSScriptRoot\qa_t07_lib.ps1"
$script:Base = $Base
$W = '/api/v1/workspaces'
# traversal / odd paths (raw via curl to avoid client-side normalization)
foreach ($p in '/api/v1/workspaces/..%2Fdev/items', '/api/v1/workspaces/%2e%2e/items', '/api/v1/workspaces/dev%2Fitems/x', '/api/v1/workspaces/dev/items/..%2F..%2Fusers', '/api/v1/workspaces/dev/items/%00', '/api/v1/workspaces//items', '/api/v1//ping', '/api/v1/workspaces/dev/items/DB_URL/', '/api/v1/workspaces/dev/items/DB_URL%2Fversions') {
  $o = (curl.exe -s -w " [%{http_code}]" -H "Authorization: Bearer $Admin" --path-as-is "$Base$p") -join ' '
  Write-Host ("info {0,-60} => {1}" -f $p, $o.Substring(0, [Math]::Min(150, $o.Length)))
}
# null / array / scalar bodies
foreach ($b in 'null', '[]', '"str"', '123', '{"value":"a","value":"b"}') {
  $r = Call PUT "$W/dev/items/NULLB" -Token $Admin -RawBody $b; Write-Host "info PUT body=$b => $($r.Status) $($r.Json.error.message)"
}
# NUL in value then env load
$r = Call PUT "$W/dev/items/NULVAL" -Token $Admin -RawBody '{"value":"a\u0000b"}'; Write-Host "info PUT value with NUL => $($r.Status) $($r.Json.error.message)"
if ($r.Status -lt 300) {
  $e = Call POST /api/v1/env -Token $Admin -Body @{workspace='dev'; shell='bash'}; Write-Host "info env bash with NUL secret in ws => $($e.Status) $($e.Json.error.message)"
  $e = Call POST /api/v1/env -Token $Admin -Body @{workspace='dev'; shell='json'}; Write-Host "info env json with NUL secret => $($e.Status)"
  Call DELETE "$W/dev/items/NULVAL" -Token $Admin | Out-Null
}
# note keys
foreach ($k in 'My%20Note', 'a%2Fb', '%20lead', 'trail%20', ('N'*300), 'new%0Aline', 'T%C3%ADtulo%20%E4%B8%AD') {
  $r = Call PUT "$W/dev/items/$k" -Token $Admin -Body @{value='n'; type='note'}; Write-Host "info note key=[$($k.Substring(0,[Math]::Min(20,$k.Length)))] => $($r.Status) $($r.Json.error.message)"
}
# type change secret->note on same key
$r = Call PUT "$W/dev/items/SW" -Token $Admin -Body @{value='1'}; $r = Call PUT "$W/dev/items/SW" -Token $Admin -Body @{value='2'; type='note'}; Write-Host "info secret->note same key => $($r.Status) $($r.Json.error.message)"
# versions cap 10
1..13 | % { Call PUT "$W/dev/items/VERS" -Token $Admin -Body @{value="v$_"} | Out-Null }
$r = Call GET "$W/dev/items/VERS/versions" -Token $Admin; Check versions-capped-10 $r.Json.versions.Count 10; Check versions-newest-13 $r.Json.versions[0].version 13
$r = Call POST "$W/dev/items/VERS/rollback" -Token $Admin -Body @{version=1}; Write-Host "info rollback to pruned v1 => $($r.Status)"
# HEAD / OPTIONS
$o = curl.exe -s -I -H "Authorization: Bearer $Admin" "$Base$W/dev/items/DB_URL"; Write-Host "info HEAD item => $(($o | select -first 1))"
$o = curl.exe -s -i -X OPTIONS "$Base$W/dev/items" ; Write-Host "info OPTIONS => $(($o | select -first 1))"
# content-type not json still accepted?
$o = curl.exe -s -w " [%{http_code}]" -X POST -H "Authorization: Bearer $Admin" -H "Content-Type: text/plain" -d '{\"name\":\"ctype-ws\"}' "$Base$W"; Write-Host "info POST text/plain body => $o"
# concurrency
$jobs = 1..30 | % { Start-ThreadJob { param($b,$a,$i) . $using:PSScriptRoot\qa_t07_lib.ps1; $script:Base=$b; (Call PUT "/api/v1/workspaces/dev/items/CONC" -Token $a -Body @{value="c$i"}).Status } -ArgumentList $Base,$Admin,$_ }
$codes = $jobs | Receive-Job -Wait | group | % { "$($_.Name)x$($_.Count)" }; Write-Host "info 30 concurrent PUT same key => $($codes -join ' ')"
$r = Call GET "$W/dev/items/CONC" -Token $Admin; Write-Host "info CONC final version=$($r.Json.version) (expect 30)"
# audit-bloat: long username in failed login
$r = Call POST /api/v1/auth/login -Body @{username=('u'*20000); password='x'}; Write-Host "info login with 20k username => $($r.Status)"
# secret as key name
$r = Call GET "$W/dev/items/hunter2-actual-password-123" -Token $Admin; Write-Host "info get unknown key => $($r.Status)"
# X-Forwarded-For must not influence rate limiting / IP
$r = Call GET /api/v1/ping -Token $Admin -Headers @{'X-Forwarded-For'='1.2.3.4'}; Write-Host "info ping with XFF => $($r.Status)"
Write-Host "FAILS: $($script:Fails.Count) $($script:Fails -join '; ')"
