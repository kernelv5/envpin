param([string]$Base, [string]$Admin, [string]$Out)
. "$PSScriptRoot\qa_t07_lib.ps1"
$script:Base = $Base
$ErrorActionPreference = 'Stop'

# --- anonymous / basic
$r = Call GET /api/v1/health; Check health $r.Status 200; Check health.body $r.Json.status ok
Check version-header ([bool]($r.Headers['X-Envpin-Version'] -join '')) True
$r = Call GET /api/v1/version; Check version $r.Status 200
$r = Call GET /api/v1/ping; CheckErr ping-noauth $r 401 unauthorized
$r = Call GET /api/v1/ping -Token 'epk_garbage'; CheckErr ping-badtoken $r 401 unauthorized
$r = Call GET /api/v1/nonexistent; CheckErr unknown-path $r 404 not_found
$r = Call PATCH /api/v1/ping -Token $Admin; Write-Host "info PATCH /ping => $($r.Status) $($r.Raw.Trim())"
$r = Call DELETE /api/v1/ping -Token $Admin; Write-Host "info DELETE /ping => $($r.Status) $($r.Raw.Trim())"
$r = Call GET /api/v1/ping -Token $Admin; Check ping-admin $r.Status 200; Check ping-role $r.Json.role admin

# --- workspaces & users
$r = Call POST /api/v1/workspaces -Token $Admin -Body @{name='dev'}; Check ws-create-dev $r.Status 201; Check ws-create-body $r.Json.name dev
$r = Call POST /api/v1/workspaces -Token $Admin -Body @{name='prod'}; Check ws-create-prod $r.Status 201
$r = Call POST /api/v1/workspaces -Token $Admin -Body @{name='dev'}; CheckErr ws-create-dup $r 409 conflict
foreach ($bad in 'Bad Name','..','a/b','', 'UPPER', ('x'*200), 'a..b', '-lead') {
  $r = Call POST /api/v1/workspaces -Token $Admin -Body @{name=$bad}; Write-Host "info ws-create name=[$bad] => $($r.Status) $($r.Json.error.code) $($r.Json.error.message)"
}
$r = Call POST /api/v1/workspaces -Token $Admin -RawBody '{"name":"zz","extra":1}'; CheckErr ws-create-unknown-field $r 400 bad_request
$r = Call POST /api/v1/workspaces -Token $Admin -RawBody '{"name":"zz"} {"x":1}'; CheckErr ws-create-trailing $r 400 bad_request
$r = Call POST /api/v1/workspaces -Token $Admin -RawBody 'not json'; CheckErr ws-create-notjson $r 400 bad_request
$r = Call POST /api/v1/workspaces -Token $Admin -RawBody ('{"name":"' + ('a'*70000) + '"}'); CheckErr ws-create-huge $r 413 too_large
$r = Call POST /api/v1/workspaces -Token $Admin -RawBody '{"name":5}'; CheckErr ws-create-wrongtype $r 400 bad_request

$r = Call POST /api/v1/users -Token $Admin -Body @{name='alice'; password='alice-pw-123'}; Check user-create $r.Status 201
Check user-no-hash ($r.Raw -match 'argon|hash|\$') False
$alice = $r.Json.id
$r = Call POST /api/v1/users -Token $Admin -Body @{name='bob'}; Check user-create-bob $r.Status 201; $bob = $r.Json.id; Check bob-haspw $r.Json.has_password False
$r = Call POST /api/v1/users -Token $Admin -Body @{name='bob'}; CheckErr user-dup $r 409 conflict
$r = Call POST /api/v1/users -Token $Admin -Body @{name='carl'; role='superuser'}; CheckErr user-badrole $r 400 bad_request
$r = Call POST /api/v1/users -Token $Admin -Body @{name='bad name!'}; Write-Host "info user bad name => $($r.Status) $($r.Raw.Trim())"
$r = Call GET /api/v1/users -Token $Admin; Check users-list $r.Status 200; Check users-count $r.Json.users.Count 3
Check users-list-no-hash ($r.Raw -match 'argon2|password_hash|PasswordHash') False
$r = Call POST "/api/v1/users/alice/grants" -Token $Admin -Body @{workspace='dev'; access='read-write'}; Check grant-alice-dev $r.Status 200
$r = Call POST "/api/v1/users/$alice/grants" -Token $Admin -Body @{workspace='prod'; access='read'}; Check grant-alice-prod $r.Status 200
$r = Call POST "/api/v1/users/bob/grants" -Token $Admin -Body @{workspace='dev'; access='read'}; Check grant-bob-dev $r.Status 200
$r = Call POST "/api/v1/users/bob/grants" -Token $Admin -Body @{workspace='dev'; access='write'}; CheckErr grant-bad-access $r 400 bad_request
$r = Call POST "/api/v1/users/bob/grants" -Token $Admin -Body @{workspace='nope'; access='read'}; CheckErr grant-nows $r 404 not_found
$r = Call POST "/api/v1/users/ghost/grants" -Token $Admin -Body @{workspace='dev'; access='read'}; CheckErr grant-nouser $r 404 not_found
$r = Call GET "/api/v1/users/alice/grants" -Token $Admin; Check grants-list $r.Json.dev read-write
$r = Call DELETE "/api/v1/users/bob/grants/prod" -Token $Admin; CheckErr revoke-nogrant $r 404 not_found

# tokens for users
$r = Call POST /api/v1/tokens -Token $Admin -Body @{user='alice'; label='alice-full'}; Check tok-alice $r.Status 201; $TA = $r.Json.token; $TAid = $r.Json.id
Check tok-hash-not-returned ($r.Raw -match '"hash"') False
$r = Call POST /api/v1/tokens -Token $Admin -Body @{user='bob'; label='bob'}; $TB = $r.Json.token
$r = Call POST /api/v1/tokens -Token $Admin -Body @{label='admin-ro'; read_only=$true}; Check tok-admin-ro $r.Status 201; $TARO = $r.Json.token
$r = Call POST /api/v1/tokens -Token $Admin -Body @{label='admin-dev-only'; workspaces=@('dev')}; Check tok-admin-narrow $r.Status 201; $TADEV = $r.Json.token
$r = Call POST /api/v1/tokens -Token $Admin -Body @{label='admin-run'; run_only=$true; workspaces=@('dev')}; Check tok-runonly $r.Status 201; $TRUN = $r.Json.token
$exp = [datetime]$r.Json.expires_at; $delta = ($exp.ToUniversalTime() - (Get-Date).ToUniversalTime()).TotalHours
Check runonly-default-ttl-24h ([math]::Round($delta)) 24
$r = Call POST /api/v1/tokens -Token $Admin -Body @{label='short'; ttl='1s'}; Check tok-ttl1s $r.Status 201; $TEXP = $r.Json.token
$r = Call POST /api/v1/tokens -Token $Admin -Body @{label='rev'}; $TREV = $r.Json.token; $TREVid = $r.Json.id
$r = Call POST /api/v1/tokens -Token $Admin -Body @{label='nonexp'; ttl='0'}; Check tok-ttl0 $r.Status 201; Check ttl0-null ($r.Json.expires_at -eq $null) True
$r = Call POST /api/v1/tokens -Token $Admin -Body @{label='x'; ttl='abc'}; CheckErr tok-badttl $r 400 bad_request
$r = Call POST /api/v1/tokens -Token $Admin -Body @{label='x'; ttl='-5h'}; CheckErr tok-negttl $r 400 bad_request
$r = Call POST /api/v1/tokens -Token $Admin -Body @{label='x'; workspaces=@('nope')}; CheckErr tok-nows $r 400 bad_request
$r = Call POST /api/v1/tokens -Token $Admin -Body @{label=('L'*101)}; CheckErr tok-longlabel $r 400 bad_request
$r = Call POST /api/v1/tokens -Token $Admin -Body @{user='ghost'}; CheckErr tok-ghost $r 404 not_found
$r = Call DELETE "/api/v1/tokens/$TREVid" -Token $Admin; Check tok-revoke $r.Status 204
$r = Call GET /api/v1/ping -Token $TREV; CheckErr revoked-token $r 401 unauthorized
$r = Call DELETE "/api/v1/tokens/$TREVid" -Token $Admin; CheckErr tok-revoke-again $r 404 not_found

# --- items (admin)
$r = Call PUT "/api/v1/workspaces/dev/items/DB_URL" -Token $Admin -Body @{value='postgres://u:p@h/db'; tags=@('db','prod'); description='main db'}; Check put-new $r.Status 201
Check put-sensitive-default $r.Json.sensitive True; Check put-type-default $r.Json.type secret; Check put-ver $r.Json.version 1
$r = Call PUT "/api/v1/workspaces/dev/items/DB_URL" -Token $Admin -Body @{value='postgres://u:p@h/db2'; tags=@('db','prod'); description='main db'}; Check put-update $r.Status 200; Check put-update-ver $r.Json.version 2
$r = Call PUT "/api/v1/workspaces/dev/items/API_KEY" -Token $Admin -Body @{value='k-123'; tags=@('prod')}; Check put-api $r.Status 201
$r = Call PUT "/api/v1/workspaces/dev/items/PLAIN" -Token $Admin -Body @{value='hello'; sensitive=$false}; Check put-plain $r.Status 201; Check plain-sens $r.Json.sensitive False
$r = Call PUT "/api/v1/workspaces/dev/items/Meeting%20Notes%20%C3%A9" -Token $Admin -Body @{value="line1`nline2"; type='note'}; Check put-note-space $r.Status 201; Check note-key $r.Json.key ("Meeting Notes " + [char]0xe9)
$r = Call GET "/api/v1/workspaces/dev/items/Meeting%20Notes%20%C3%A9" -Token $Admin; Check get-note $r.Status 200; Check get-note-val $r.Json.value "line1`nline2"
$r = Call PUT "/api/v1/workspaces/dev/items/EXPIRED_ONE" -Token $Admin -Body @{value='old'; expires_at=(Get-Date).ToUniversalTime().AddHours(-1).ToString('o')}; Write-Host "info put-expired-past => $($r.Status) $($r.Raw.Trim())"
$r = Call PUT "/api/v1/workspaces/dev/items/SOON_ONE" -Token $Admin -Body @{value='soon'; expires_at=(Get-Date).ToUniversalTime().AddSeconds(3).ToString('o')}; Write-Host "info put-expires-soon => $($r.Status)"
$r = Call GET "/api/v1/workspaces/dev/items" -Token $Admin; Write-Host "info list: count=$($r.Json.count) keys=$(($r.Json.items|%{$_.key}) -join ',')"
Check list-count-matches $r.Json.count $r.Json.items.Count
Check list-workspace $r.Json.workspace dev
$props = ($r.Json.items[0].PSObject.Properties.Name) -join ','
Write-Host "info item props: $props"
$r = Call GET "/api/v1/workspaces/dev/items?tag=db&tag=prod" -Token $Admin; Check list-tags-and $r.Json.count 1
$r = Call GET "/api/v1/workspaces/dev/items?tag=prod" -Token $Admin; Check list-tag-prod $r.Json.count 2
$r = Call GET "/api/v1/workspaces/dev/items?type=note" -Token $Admin; Check list-type-note $r.Json.count 1
$r = Call GET "/api/v1/workspaces/dev/items?type=bogus" -Token $Admin; CheckErr list-type-bogus $r 400 bad_request
$r = Call GET "/api/v1/workspaces/dev/items?search=main" -Token $Admin; Check list-search-desc $r.Json.count 1
$r = Call GET "/api/v1/workspaces/dev/items?search=postgres" -Token $Admin; Check list-search-never-value $r.Json.count 0
$r = Call GET "/api/v1/workspaces/dev/items?mask=true" -Token $Admin; Check list-mask $r.Status 200
Check list-mask-hides ($r.Raw -match 'postgres://u:p@h/db2|k-123') False
$r = Call GET "/api/v1/workspaces/dev/items?mask=maybe" -Token $Admin; CheckErr list-mask-bad $r 400 bad_request
$r = Call GET "/api/v1/workspaces/dev/items/PLAIN?mask=true" -Token $Admin; Check plain-mask-unmasked $r.Json.value hello
$r = Call GET "/api/v1/workspaces/dev/items/DB_URL?mask=true&reveal=true" -Token $Admin; CheckErr mask-and-reveal $r 400 bad_request
$r = Call GET "/api/v1/workspaces/dev/items/DB_URL?reveal=true" -Token $Admin; Check reveal $r.Status 200; Check reveal-val $r.Json.value 'postgres://u:p@h/db2'
$r = Call GET "/api/v1/workspaces/dev/items/NOPE" -Token $Admin; CheckErr get-missing $r 404 not_found
$r = Call GET "/api/v1/workspaces/nows/items/NOPE" -Token $Admin; CheckErr get-missing-ws $r 404 not_found
$r = Call GET "/api/v1/workspaces/DB/items" -Token $Admin; Write-Host "info get invalid ws name => $($r.Status) $($r.Raw.Trim())"
$r = Call GET "/api/v1/workspaces/dev/items/DB_URL/versions" -Token $Admin; Check versions $r.Status 200; Check versions-count $r.Json.versions.Count 2; Check versions-newest $r.Json.versions[0].version 2
$r = Call POST "/api/v1/workspaces/dev/items/DB_URL/rollback" -Token $Admin -Body @{version=1}; Check rollback $r.Status 200; Check rollback-ver $r.Json.version 3; Check rollback-val $r.Json.value 'postgres://u:p@h/db'
$r = Call POST "/api/v1/workspaces/dev/items/DB_URL/rollback" -Token $Admin -Body @{version=99}; Write-Host "info rollback-missing-version => $($r.Status) $($r.Json.error.code)"; Check rollback-missing-ver404 $r.Status 404
$r = Call POST "/api/v1/workspaces/dev/items/DB_URL/rollback" -Token $Admin -Body @{version=0}; CheckErr rollback-zero $r 400 bad_request

# hostile keys / values
foreach ($k in @('..%2Fetc','a%2Fb','%2e%2e','bad%20key%0Aline','KEY%00X','a%5Cb', ('K'*300), 'lower_ok', '1START', 'has$dollar', 'quote%22d', 'back%60tick')) {
  $r = Call PUT "/api/v1/workspaces/dev/items/$k" -Token $Admin -Body @{value='v'}; Write-Host "info put key=[$k] => $($r.Status) $($r.Json.error.code) $($r.Json.error.message)"
}
$r = Call PUT "/api/v1/workspaces/dev/items/HOSTILE" -Token $Admin -Body @{value="a'b`"c`$d``e`nf\g" + [char]0xe9 + [char]0x4e2d + ' '}; Check put-hostile $r.Status 201
$r = Call GET "/api/v1/workspaces/dev/items/HOSTILE" -Token $Admin; Check hostile-roundtrip $r.Json.value ("a'b`"c`$d``e`nf\g" + [char]0xe9 + [char]0x4e2d + ' ')
$r = Call PUT "/api/v1/workspaces/dev/items/T" -Token $Admin -Body @{value='v'; tags=@('Bad Tag')}; Write-Host "info put bad tag => $($r.Status) $($r.Json.error.message)"
$r = Call PUT "/api/v1/workspaces/dev/items/T" -Token $Admin -Body @{value='v'; type='weird'}; CheckErr put-bad-type $r 400 bad_request
$r = Call PUT "/api/v1/workspaces/dev/items/T" -Token $Admin -RawBody '{"value":"v","bogus":true}'; CheckErr put-unknown-field $r 400 bad_request
$r = Call PUT "/api/v1/workspaces/dev/items/T" -Token $Admin -RawBody '{"value":"v","expires_at":"yesterday"}'; CheckErr put-bad-expiry $r 400 bad_request
$r = Call PUT "/api/v1/workspaces/dev/items/T" -Token $Admin -RawBody ('{"value":"' + ('x'*(1MB+10)) + '"}'); Write-Host "info put 1MB+10 value => $($r.Status) $($r.Json.error.code) $($r.Json.error.message)"
$r = Call PUT "/api/v1/workspaces/dev/items/T" -Token $Admin -RawBody ('{"value":"' + ('x'*(9MB)) + '"}'); CheckErr put-9MB $r 413 too_large
$r = Call PUT "/api/v1/workspaces/dev/items/T" -Token $Admin -RawBody ''; CheckErr put-empty-body $r 400 bad_request
$r = Call PUT "/api/v1/workspaces/dev/items/T" -Token $Admin -Body @{value=''}; Write-Host "info put empty value => $($r.Status) $($r.Raw.Trim())"

# --- save tokens for next stage
@{alice=$alice; bob=$bob; TA=$TA; TAid=$TAid; TB=$TB; TARO=$TARO; TADEV=$TADEV; TRUN=$TRUN; TEXP=$TEXP; TREV=$TREV} | ConvertTo-Json | Set-Content $Out
Write-Host "FAILS: $($script:Fails.Count) $($script:Fails -join '; ')"
