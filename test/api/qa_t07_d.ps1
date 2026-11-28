param([string]$Base, [string]$Admin, [string]$AdminPw)
. "$PSScriptRoot\qa_t07_lib.ps1"
$script:Base = $Base
$W = '/api/v1/workspaces'
function RawLogin($u, $p) {
  $body = @{username=$u; password=$p} | ConvertTo-Json -Compress
  $sess = New-Object Microsoft.PowerShell.Commands.WebRequestSession
  $r = Invoke-WebRequest -Uri "$Base/api/v1/auth/login" -Method POST -Body ([Text.Encoding]::UTF8.GetBytes($body)) -ContentType 'application/json' -SkipHttpErrorCheck -WebSession $sess -UseBasicParsing
  [pscustomobject]@{ Status=[int]$r.StatusCode; Raw=[string]$r.Content; Json=($r.Content | ConvertFrom-Json); SetCookie=($r.Headers['Set-Cookie'] -join ' | '); Session=$sess }
}
$l1 = RawLogin 'admin' 'wrong-password'; $l2 = RawLogin 'nosuchuser' 'wrong-password'; $l3 = RawLogin 'carl' 'x'
Check login-wrong-pw $l1.Status 401; Check login-unknown-user $l2.Status 401
Check login-same-message $l1.Raw $l2.Raw
Check login-no-cookie-on-failure ($l1.SetCookie -eq '') True
$r = Call POST /api/v1/auth/login -Body @{username='admin'; password='x'; extra=1}; CheckErr login-unknown-field $r 400 bad_request
$r = Call POST /api/v1/auth/login -RawBody ''; CheckErr login-empty $r 400 bad_request
$r = Call POST /api/v1/auth/login -RawBody ('{"username":"' + ('a'*70000) + '","password":"x"}'); CheckErr login-huge $r 413 too_large

$L = RawLogin 'admin' $AdminPw
Check login-ok $L.Status 200
Write-Host "info Set-Cookie: $($L.SetCookie)"
Check cookie-httponly ($L.SetCookie -match '(?i)httponly') True
Check cookie-samesite-strict ($L.SetCookie -match '(?i)samesite=strict') True
Check cookie-path ($L.SetCookie -match '(?i)path=/') True
Check cookie-not-secure-on-http ($L.SetCookie -match '(?i)secure') False
Check login-no-hash ($L.Raw -match 'argon|password_hash') False
Check login-csrf-present ($L.Json.csrf_token.Length -ge 16) True
Check login-user $L.Json.user.name admin
$csrf = $L.Json.csrf_token; $S = $L.Session
$r = Call GET /api/v1/auth/session -Session $S; Check session-get $r.Status 200
$r = Call GET /api/v1/auth/session -Token $Admin; CheckErr session-bearer-only $r 403 forbidden
$r = Call GET /api/v1/auth/session; CheckErr session-none $r 401 unauthorized
$r = Call GET "$W" -Session $S; Check cookie-get-no-csrf $r.Status 200
$r = Call POST /api/v1/workspaces -Session $S -Body @{name='csrf-ws'}; CheckErr cookie-post-no-csrf $r 403 forbidden
$r = Call POST /api/v1/workspaces -Session $S -Body @{name='csrf-ws'} -Headers @{'X-CSRF-Token'='wrong'}; CheckErr cookie-post-bad-csrf $r 403 forbidden
$r = Call POST /api/v1/workspaces -Session $S -Body @{name='csrf-ws'} -Headers @{'X-CSRF-Token'=$csrf}; Check cookie-post-csrf $r.Status 201
$r = Call PUT "$W/csrf-ws/items/K" -Session $S -Body @{value='v'}; CheckErr cookie-put-no-csrf $r 403 forbidden
$r = Call PUT "$W/csrf-ws/items/K" -Session $S -Body @{value='v'} -Headers @{'X-CSRF-Token'=$csrf}; Check cookie-put-csrf $r.Status 201
$r = Call DELETE "$W/csrf-ws/items/K" -Session $S; CheckErr cookie-delete-no-csrf $r 403 forbidden
$r = Call DELETE "$W/csrf-ws/items/K" -Session $S -Headers @{'X-CSRF-Token'=$csrf}; Check cookie-delete-csrf $r.Status 204
$r = Call GET "$W/csrf-ws/items/K" -Session $S; CheckErr cookie-get-after-delete $r 404 not_found
$r = Call GET /api/v1/users -Session $S; Check admin-session-users $r.Status 200
$r = Call POST /api/v1/tokens -Session $S -Body @{label='from-session'} -Headers @{'X-CSRF-Token'=$csrf}; Check session-create-token $r.Status 201
# Bearer + CSRF not needed for tokens
$r = Call POST /api/v1/workspaces -Token $Admin -Body @{name='bearer-ws'}; Check bearer-no-csrf-needed $r.Status 201
# logout
$r = Call POST /api/v1/auth/logout -Session $S; CheckErr logout-no-csrf $r 403 forbidden
$r = Call POST /api/v1/auth/logout -Token $Admin; CheckErr logout-bearer $r 403 forbidden
$r = Call POST /api/v1/auth/logout -Session $S -Headers @{'X-CSRF-Token'=$csrf}; Check logout $r.Status 204
Write-Host "info logout Set-Cookie: $($r.Headers['Set-Cookie'])"
$r = Call GET /api/v1/auth/session -Session $S; CheckErr session-after-logout $r 401 unauthorized
# user (alice) session
$A = RawLogin 'alice' 'alice-pw-123'; Check alice-login $A.Status 200
$r = Call GET /api/v1/users -Session $A.Session; CheckErr alice-session-users $r 403 forbidden
$r = Call GET /api/v1/tokens -Session $A.Session; Check alice-session-tokens $r.Status 200
$r = Call POST /api/v1/tokens -Session $A.Session -Body @{label='sess-tok'; user='admin'} -Headers @{'X-CSRF-Token'=$A.Json.csrf_token}; CheckErr alice-session-token-for-admin $r 403 forbidden
# admin resets alice's password -> session ends
$r = Call POST /api/v1/users/alice/password -Token $Admin -Body @{password='alice-new-pw-456'}; Check admin-setpw $r.Status 204
$r = Call GET /api/v1/auth/session -Session $A.Session; CheckErr alice-session-killed-by-pwchange $r 401 unauthorized
$o = RawLogin 'alice' 'alice-pw-123'; Check old-pw-rejected $o.Status 401
$n = RawLogin 'alice' 'alice-new-pw-456'; Check new-pw-ok $n.Status 200
# no-password user can't log in
$r = Call POST /api/v1/users -Token $Admin -Body @{name='nopw'}; $x = RawLogin 'nopw' ''; Check nopw-empty-pw $x.Status 401
$x = RawLogin 'nopw' 'anything'; Check nopw-any-pw $x.Status 401
# stale cookie doesn't count toward rate limit (D16)
$stale = New-Object Microsoft.PowerShell.Commands.WebRequestSession
$stale.Cookies.Add((New-Object System.Net.Cookie('envpin_session','bogus','/','127.0.0.1')))
1..15 | % { $r = Call GET /api/v1/ping -Session $stale }
Check stale-cookie-401-not-429 $r.Status 401
$r = Call GET /api/v1/ping -Token $Admin; Check admin-still-ok-after-stale-cookies $r.Status 200
Write-Host "FAILS: $($script:Fails.Count) $($script:Fails -join '; ')"
