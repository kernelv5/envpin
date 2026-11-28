param([string]$Base, [string]$Admin, [string]$State)
. "$PSScriptRoot\qa_t07_lib.ps1"
$script:Base = $Base
$s = Get-Content $State | ConvertFrom-Json
$W = '/api/v1/workspaces'

# fixtures
$r = Call PUT "$W/dev/items/DESC_ITEM" -Token $Admin -Body @{value='dv'; description='main postgres'; tags=@('x')}; Check put-desc $r.Status 201
$r = Call GET "$W/dev/items?search=postgres" -Token $Admin; Check list-search-desc $r.Json.count 1
$r = Call PUT "$W/prod/items/P_SECRET" -Token $Admin -Body @{value='prod-secret-value'}; Check put-prod $r.Status 201
$r = Call PUT "$W/dev/items/T20" -Token $Admin -Body @{value='v'; tags=@(1..21 | % { "t$_" })}; Write-Host "info 21 tags => $($r.Status) $($r.Json.error.message)"
$r = Call PUT "$W/dev/items/T21" -Token $Admin -Body @{value='v'; description=('d'*501)}; Write-Host "info 501 desc => $($r.Status) $($r.Json.error.message)"

Write-Host "--- alice (rw dev, read prod)"
$A = $s.TA
$r = Call GET $W -Token $A; Check alice-ws-list ((($r.Json.workspaces | % { "$($_.name):$($_.access)" }) | sort) -join ',') 'dev:read-write,prod:read'
$r = Call GET "$W/dev/items" -Token $A; Check alice-read-dev $r.Status 200
$r = Call PUT "$W/dev/items/ALICE_K" -Token $A -Body @{value='av'}; Check alice-write-dev $r.Status 201
$r = Call PUT "$W/prod/items/ALICE_K" -Token $A -Body @{value='av'}; CheckErr alice-write-prod-denied $r 403 forbidden
$r = Call DELETE "$W/prod/items/P_SECRET" -Token $A; CheckErr alice-delete-prod-denied $r 403 forbidden
$r = Call POST "$W/prod/items/P_SECRET/rollback" -Token $A -Body @{version=1}; CheckErr alice-rollback-prod-denied $r 403 forbidden
$r = Call GET "$W/prod/items/P_SECRET" -Token $A; Check alice-read-prod $r.Status 200
$r = Call POST /api/v1/workspaces -Token $A -Body @{name='alice-ws'}; CheckErr alice-create-ws $r 403 forbidden
$r = Call DELETE "$W/dev" -Token $A; CheckErr alice-delete-ws $r 403 forbidden
$r = Call GET /api/v1/users -Token $A; CheckErr alice-list-users $r 403 forbidden
$r = Call POST /api/v1/users -Token $A -Body @{name='evil'; role='admin'}; CheckErr alice-create-user $r 403 forbidden
$r = Call GET /api/v1/settings -Token $A; CheckErr alice-settings $r 403 forbidden
$r = Call PUT /api/v1/settings -Token $A -Body @{ui_idle_timeout='5m'}; CheckErr alice-put-settings $r 403 forbidden
$r = Call GET /api/v1/server -Token $A; CheckErr alice-server $r 403 forbidden
$r = Call POST "/api/v1/users/$($s.alice)/grants" -Token $A -Body @{workspace='dev'; access='read-write'}; CheckErr alice-grant-self $r 403 forbidden
$r = Call POST "/api/v1/users/$($s.alice)/password" -Token $A -Body @{password='newpass12345'}; CheckErr alice-setpw $r 403 forbidden
# token creation rules
$r = Call POST /api/v1/tokens -Token $A -Body @{label='mine'; workspaces=@('dev')}; Check alice-tok-self $r.Status 201; $AT2 = $r.Json.token; $AT2id = $r.Json.id
$r = Call POST /api/v1/tokens -Token $A -Body @{label='mine-all'}; Check alice-tok-self-nows $r.Status 201
Write-Host "info alice token with no workspaces => workspaces=[$($r.Json.workspaces -join ',')] (should inherit all her grants only)"
$AT3 = $r.Json.token
$r = Call GET "$W/dev/items" -Token $AT3; Check alice-tok3-dev $r.Status 200
$r = Call GET $W -Token $AT3; Write-Host "info alice no-ws token sees: $(($r.Json.workspaces|%{$_.name}) -join ',')"
$r = Call POST /api/v1/tokens -Token $A -Body @{label='other'; user='bob'}; CheckErr alice-tok-for-bob $r 403 forbidden
$r = Call POST /api/v1/tokens -Token $A -Body @{label='other'; user='admin'}; CheckErr alice-tok-for-admin $r 403 forbidden
$r = Call POST /api/v1/tokens -Token $A -Body @{label='wide'; workspaces=@('default')}; CheckErr alice-tok-outside-grants $r 403 forbidden
$r = Call POST /api/v1/tokens -Token $A -Body @{label='wide'; workspaces=@('nonexistent')}; CheckErr alice-tok-nonexistent-ws $r 403 forbidden
$r = Call POST /api/v1/tokens -Token $A -Body @{label='self-by-name'; user='alice'}; Check alice-tok-self-byname $r.Status 201
$r = Call GET /api/v1/tokens -Token $A; Check alice-tok-list-own ((($r.Json.tokens | % { $_.user } | sort -Unique) -join ',')) alice
$r = Call GET /api/v1/tokens -Token $Admin; Check admin-tok-list-all ((($r.Json.tokens | % { $_.user } | sort -Unique) -join ',')) 'admin,alice,bob'
Check tok-list-no-hash ($r.Raw -match '"hash"|epk_') False
$r = Call DELETE "/api/v1/tokens/$AT2id" -Token $A; Check alice-revoke-own $r.Status 204
$r = Call GET /api/v1/tokens -Token $Admin; $bobTok = ($r.Json.tokens | ? { $_.label -eq 'bob' }).id
$r = Call DELETE "/api/v1/tokens/$bobTok" -Token $A; CheckErr alice-revoke-bobs $r 403 forbidden
# narrowed alice token cannot manage tokens
$r = Call POST /api/v1/tokens -Token $AT3 -Body @{label='x'}; Write-Host "info alice no-ws token create => $($r.Status)"
$r = Call POST /api/v1/tokens -Token $s.TADEV -Body @{label='x'}; CheckErr narrowed-admin-token-create $r 403 forbidden
$r = Call GET /api/v1/tokens -Token $s.TADEV; CheckErr narrowed-admin-token-list $r 403 forbidden
$r = Call GET /api/v1/users -Token $s.TADEV; CheckErr narrowed-admin-users $r 403 forbidden
$r = Call GET /api/v1/settings -Token $s.TADEV; CheckErr narrowed-admin-settings $r 403 forbidden
$r = Call POST /api/v1/workspaces -Token $s.TADEV -Body @{name='sneaky'}; CheckErr narrowed-admin-create-ws $r 403 forbidden

Write-Host "--- bob (read dev)"
$B = $s.TB
$r = Call GET "$W/dev/items/DB_URL" -Token $B; Check bob-read $r.Status 200
$r = Call PUT "$W/dev/items/BOBK" -Token $B -Body @{value='x'}; CheckErr bob-write-denied $r 403 forbidden
$r = Call DELETE "$W/dev/items/DB_URL" -Token $B; CheckErr bob-delete-denied $r 403 forbidden
$r = Call GET "$W/prod/items" -Token $B; CheckErr bob-prod-hidden $r 404 not_found
$r = Call GET "$W/prod/items/P_SECRET" -Token $B; CheckErr bob-prod-item-hidden $r 404 not_found
$r = Call GET "$W/nows/items" -Token $B; CheckErr bob-nows $r 404 not_found
Check bob-hidden-msg-same ((Call GET "$W/prod/items" -Token $B).Raw) ((Call GET "$W/nows/items" -Token $B).Raw)
$r = Call GET $W -Token $B; Check bob-ws-list ($r.Json.workspaces | % name) dev
$r = Call POST /api/v1/env -Token $B -Body @{workspace='prod'; shell='bash'}; CheckErr bob-env-hidden $r 404 not_found
$r = Call POST /api/v1/tokens -Token $B -Body @{label='b2'}; Check bob-tok-self $r.Status 201

Write-Host "--- admin read-only token"
$RO = $s.TARO
$r = Call GET "$W/dev/items/DB_URL" -Token $RO; Check ro-read $r.Status 200
$r = Call PUT "$W/dev/items/ROK" -Token $RO -Body @{value='x'}; CheckErr ro-write $r 403 forbidden
$r = Call DELETE "$W/dev/items/DB_URL" -Token $RO; CheckErr ro-delete $r 403 forbidden
$r = Call POST "$W/dev/items/DB_URL/rollback" -Token $RO -Body @{version=1}; CheckErr ro-rollback $r 403 forbidden
$r = Call POST /api/v1/workspaces -Token $RO -Body @{name='ro-ws'}; CheckErr ro-ws-create $r 403 forbidden
$r = Call GET /api/v1/users -Token $RO; CheckErr ro-users $r 403 forbidden
$r = Call POST /api/v1/env -Token $RO -Body @{workspace='dev'; shell='bash'}; Check ro-env-load $r.Status 200
$r = Call GET /api/v1/ping -Token $RO; Check ro-ping $r.Json.read_only True

Write-Host "--- admin dev-only narrowed token"
$r = Call GET "$W/prod/items" -Token $s.TADEV; CheckErr narrowed-prod-hidden $r 404 not_found
$r = Call GET "$W/dev/items" -Token $s.TADEV; Check narrowed-dev $r.Status 200
$r = Call GET $W -Token $s.TADEV; Check narrowed-ws-list ($r.Json.workspaces | % name) dev

Write-Host "--- run-only token (dev)"
$RU = $s.TRUN
$r = Call GET "$W/dev/items" -Token $RU; CheckErr run-list $r 403 forbidden
$r = Call GET "$W/dev/items?mask=true" -Token $RU; CheckErr run-list-mask $r 403 forbidden
$r = Call GET "$W/dev/items/DB_URL" -Token $RU; CheckErr run-get $r 403 forbidden
$r = Call GET "$W/dev/items/DB_URL?mask=true" -Token $RU; CheckErr run-get-mask $r 403 forbidden
$r = Call GET "$W/dev/items/DB_URL?reveal=true" -Token $RU; CheckErr run-reveal $r 403 forbidden
$r = Call GET "$W/dev/items/DB_URL/versions" -Token $RU; CheckErr run-versions $r 403 forbidden
$r = Call GET "$W/dev/items/DB_URL/versions?mask=true" -Token $RU; CheckErr run-versions-mask $r 403 forbidden
$r = Call PUT "$W/dev/items/RUNK" -Token $RU -Body @{value='x'}; CheckErr run-put $r 403 forbidden
$r = Call DELETE "$W/dev/items/DB_URL" -Token $RU; CheckErr run-delete $r 403 forbidden
$r = Call POST "$W/dev/items/DB_URL/rollback" -Token $RU -Body @{version=1}; CheckErr run-rollback $r 403 forbidden
foreach ($sh in 'bash','zsh','powershell','json') {
  $r = Call POST /api/v1/env -Token $RU -Body @{workspace='dev'; shell=$sh}; CheckErr "run-env-load-$sh" $r 403 forbidden
  if ($sh -ne 'json') { $r = Call POST /api/v1/env -Token $RU -Body @{workspace='dev'; shell=$sh; purpose='run'}; CheckErr "run-env-run-$sh" $r 403 forbidden }
}
$r = Call POST /api/v1/env -Token $RU -Body @{workspace='dev'; shell='json'; purpose='run'}; Check run-env-run-json $r.Status 200; Check run-env-has-vars ($r.Json.vars.Count -gt 0) True
$r = Call POST /api/v1/env -Token $RU -Body @{workspace='prod'; shell='json'; purpose='run'}; CheckErr run-env-run-json-prod $r 404 not_found
$r = Call GET $W -Token $RU; Check run-ws-list $r.Status 200
$r = Call GET /api/v1/ping -Token $RU; Check run-ping $r.Status 200
$r = Call GET /api/v1/tokens -Token $RU; CheckErr run-tokens-list $r 403 forbidden
$r = Call POST /api/v1/tokens -Token $RU -Body @{label='x'}; CheckErr run-token-create $r 403 forbidden
$r = Call GET /api/v1/users -Token $RU; CheckErr run-users $r 403 forbidden

Write-Host "--- expired token"
Start-Sleep 2
$r = Call GET /api/v1/ping -Token $s.TEXP; CheckErr expired-token $r 401 unauthorized
$r = Call GET /api/v1/tokens -Token $Admin; Write-Host "info tokens: $(($r.Json.tokens | % { $_.label }) -join ',')"

Write-Host "--- users admin ops"
$r = Call DELETE "/api/v1/users/admin" -Token $Admin; CheckErr delete-self $r 409 conflict
$r = Call POST /api/v1/users -Token $Admin -Body @{name='admin2'; role='admin'; password='admin2-password'}; Check create-admin2 $r.Status 201; $a2 = $r.Json.id
$r = Call DELETE "/api/v1/users/$a2" -Token $Admin; Check delete-admin2 $r.Status 204
$r = Call DELETE "/api/v1/users/ghost" -Token $Admin; CheckErr delete-ghost $r 404 not_found
$r = Call POST "/api/v1/users/alice/password" -Token $Admin -Body @{password=''}; CheckErr setpw-empty $r 400 bad_request
$r = Call POST "/api/v1/users/bob/password" -Token $Admin -Body @{password='bobpass-12345'}; Check setpw $r.Status 204
$r = Call DELETE "/api/v1/users/bob/grants/dev" -Token $Admin; Check revoke-grant $r.Status 200; Check revoke-grant-gone ($r.Json.grants.PSObject.Properties.Name.Count) 0
$r = Call GET "$W/dev/items" -Token $B; CheckErr bob-after-revoke $r 404 not_found
$r = Call POST /api/v1/users -Token $Admin -Body @{name='temp'}; $tmp = $r.Json.id
$r = Call POST /api/v1/tokens -Token $Admin -Body @{user='temp'; label='tmp'}; $TT = $r.Json.token
$r = Call DELETE "/api/v1/users/$tmp" -Token $Admin; Check delete-user $r.Status 204
$r = Call GET /api/v1/ping -Token $TT; CheckErr deleted-user-token $r 401 unauthorized

Write-Host "--- settings & server"
$r = Call GET /api/v1/settings -Token $Admin; Check settings-get $r.Status 200; Write-Host "info settings: $($r.Raw.Trim())"
$r = Call PUT /api/v1/settings -Token $Admin -Body @{ui_idle_timeout='30m'; clipboard_clear='45s'}; Check settings-put $r.Status 200; Check settings-put-val $r.Json.ui_idle_timeout 30m
Write-Host "info settings after: $($r.Raw.Trim())"
$r = Call PUT /api/v1/settings -Token $Admin -Body @{ui_idle_timeout='1s'}; CheckErr settings-too-small $r 400 bad_request
$r = Call PUT /api/v1/settings -Token $Admin -Body @{ui_idle_timeout='junk'}; CheckErr settings-junk $r 400 bad_request
$r = Call PUT /api/v1/settings -Token $Admin -Body @{ui_idle_timeout='100h'}; CheckErr settings-too-big $r 400 bad_request
$r = Call GET /api/v1/server -Token $Admin; Check server-info $r.Status 200; Write-Host "info server: $($r.Raw.Trim())"

Write-Host "--- workspaces delete"
$r = Call DELETE "$W/default" -Token $Admin; Write-Host "info delete default => $($r.Status) $($r.Raw.Trim())"
$r = Call DELETE "$W/prod" -Token $Admin; CheckErr delete-nonempty-ws $r 409 conflict
$r = Call DELETE "$W/prod?force=true" -Token $Admin; Check delete-ws-force $r.Status 204
$r = Call DELETE "$W/nows" -Token $Admin; CheckErr delete-ws-missing $r 404 not_found
$r = Call DELETE "$W/dev?force=maybe" -Token $Admin; CheckErr delete-ws-badforce $r 400 bad_request
$r = Call DELETE "$W/dev/items/ALICE_K" -Token $Admin; Check delete-item $r.Status 204
$r = Call DELETE "$W/dev/items/ALICE_K" -Token $Admin; CheckErr delete-item-again $r 404 not_found
Write-Host "FAILS: $($script:Fails.Count) $($script:Fails -join '; ')"
