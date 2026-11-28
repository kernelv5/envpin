param([string]$Base, [string]$Admin)
# Round-2 checks: reveal-denied audit action, NUL handling, note titles, Retry-After, 405 code, past expiry
. "$PSScriptRoot\qa_t07_lib.ps1"
$script:Base = $Base
$W = '/api/v1/workspaces'
$r = Call POST /api/v1/workspaces -Token $Admin -Body @{name='r2'}; Check r2-ws $r.Status 201
$r = Call PUT "$W/r2/items/SEC" -Token $Admin -Body @{value='secret-r2-value'}; Check r2-put $r.Status 201
$r = Call POST /api/v1/tokens -Token $Admin -Body @{label='r2-run'; run_only=$true; workspaces=@('r2')}; $RUN = $r.Json.token
$r = Call GET "$W/r2/items/SEC?reveal=true" -Token $RUN; CheckErr runonly-reveal $r 403 forbidden
# NUL in secret value
$r = Call PUT "$W/r2/items/NULV" -Token $Admin -RawBody '{"value":"a\u0000b"}'; CheckErr nul-secret-rejected $r 400 bad_request
Check nul-not-echoed ($r.Raw -match 'a.{0,6}b' -and $r.Raw -match 'a\\u0000b|a b') False
Write-Host "info NUL msg: $($r.Json.error.message)"
$r = Call GET "$W/r2/items/NULV" -Token $Admin; CheckErr nul-not-stored $r 404 not_found
$r = Call PUT "$W/r2/items/NULNOTE" -Token $Admin -RawBody '{"value":"a\u0000b","type":"note"}'; Write-Host "info NUL in note => $($r.Status) $($r.Json.error.message)"
$r = Call POST /api/v1/env -Token $Admin -Body @{workspace='r2'; shell='bash'}; Check env-still-ok $r.Status 200; Check env-keys ($r.Json.keys -join ',') SEC
# note titles
foreach ($k in '%20lead','trail%20','%20both%20') { $r = Call PUT "$W/r2/items/$k" -Token $Admin -Body @{value='n'; type='note'}; CheckErr "note-title-space-[$k]" $r 400 bad_request }
$r = Call PUT "$W/r2/items/Inner%20Space%20ok" -Token $Admin -Body @{value='n'; type='note'}; Check note-inner-space-ok $r.Status 201
$r = Call PATCH /api/v1/ping -Token $Admin; CheckErr 405-code $r 405 method_not_allowed
Check 405-allow ($r.Headers['Allow'] -join ',') 'GET'
$r = Call DELETE "$W/r2/items" -Token $Admin; Write-Host "info DELETE on items collection => $($r.Status) $($r.Json.error.code) allow=$($r.Headers['Allow'])"
# past expiry accepted and flagged
$r = Call PUT "$W/r2/items/PAST" -Token $Admin -Body @{value='p'; expires_at='2020-01-01T00:00:00Z'}; Check past-expiry-accepted $r.Status 201; Check past-expiry-flagged $r.Json.expired True
$r = Call POST /api/v1/env -Token $Admin -Body @{workspace='r2'; shell='json'}; Check past-skipped ($r.Json.skipped -join ',') PAST
# duplicate JSON keys
$r = Call PUT "$W/r2/items/DUP" -Token $Admin -RawBody '{"value":"a","value":"b"}'; Write-Host "info duplicate JSON keys => $($r.Status)"
# Retry-After on 429
1..12 | % { $x = Call GET /api/v1/ping -Token "epk_bad$_" }
Write-Host "info last status $($x.Status)"
Check 429-status $x.Status 429
Check 429-retry-after ($x.Headers['Retry-After'] -join ',') 60
# 429 on login too
$l = Call POST /api/v1/auth/login -Body @{username='admin'; password='nope'}; Check login-429 $l.Status 429; Check login-429-retry-after ($l.Headers['Retry-After'] -join ',') 60
Write-Host "FAILS: $($script:Fails.Count) $($script:Fails -join '; ')"
