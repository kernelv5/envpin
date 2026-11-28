# QA T16 (backup/restore) end-to-end on two Windows servers with different master keys.
# Usage: powershell -File test\backup\qa_t16_win.ps1   (QA16_EXE overrides the binary)
. "$PSScriptRoot\qa_t16_lib.ps1"
$PASS = 'correct horse battery'
$A = Start-Srv 'A' (Get-Random -Min 20000 -Max 30000)
$B = Start-Srv 'B' (Get-Random -Min 30001 -Max 40000)
$WORK = Join-Path $env:TEMP ('qa16_work_' + [guid]::NewGuid().ToString('N').Substring(0, 6)); New-Item -ItemType Directory $WORK | Out-Null
try {
  Check 'different master keys' ((Get-FileHash $A.Env.ENVPIN_UNLOCK_KEY_FILE).Hash -ne (Get-FileHash $B.Env.ENVPIN_UNLOCK_KEY_FILE).Hash)
  # ---- populate A
  $hostile = "he said `"hi`" & 'yo' ``tick`` `$HOME %PATH% ; rm -rf \ \n`nline2secret`r`nline3 Ã¼nÃ¯-Ã§ðŸ˜€"
  $V = @{ SEC_PLAIN = 'zzAlphaSecretValue111'; SEC_HOSTILE = $hostile; SEC_UNI = 'pÃ¤sswÃ¶rd-æ—¥æœ¬èªž-Î©-ðŸ”' }
  Api $A POST /api/v1/workspaces $A.Admin @{ name = 'proj' } | Out-Null
  foreach ($k in $V.Keys) { $r = PutItem $A $A.Admin default $k $V[$k] @{ description = "descr-of-$k-QAMARK"; tags = @('qatag') }; Check "A put $k" ($r.Status -in 200, 201) $r.Text }
  PutItem $A $A.Admin proj PROJ_SECRET 'projSecretValue222' @{ description = 'projdescQAMARK' } | Out-Null
  $noteBody = "# Private note QANOTEBODY`nsecond line with token epk_fake and `$pecial"
  $r = PutItem $A $A.Admin default MY_NOTE $noteBody @{ type = 'note'; description = 'notedescQAMARK' }; Check 'A put note' ($r.Status -in 200, 201) $r.Text
  foreach ($n in 1..3) { PutItem $A $A.Admin default HIST_KEY "history-v$n-QAHIST" | Out-Null }
  $r = PutItem $A $A.Admin default PLAIN_CFG 'plainConfigQA' @{ sensitive = $false }
  Api $A POST /api/v1/users $A.Admin @{ name = 'alice'; password = 'AlicePassw0rd-QA!' } | Out-Null
  $alice = (Json (Api $A GET /api/v1/users $A.Admin)).users | ? name -eq 'alice'
  Check 'A alice created' ($null -ne $alice)
  Api $A POST "/api/v1/users/$($alice.id)/grants" $A.Admin @{ workspace = 'proj'; access = 'read-write' } | Out-Null
  $aliceTok = (Json (Api $A POST /api/v1/tokens $A.Admin @{ user = 'alice'; label = 'alice-cli'; ttl = '720h' })).token
  $roTok = (Json (Api $A POST /api/v1/tokens $A.Admin @{ read_only = $true; label = 'ro-QA' })).token
  $runTok = (Json (Api $A POST /api/v1/tokens $A.Admin @{ run_only = $true; label = 'run-QA' })).token
  $narrowTok = (Json (Api $A POST /api/v1/tokens $A.Admin @{ workspaces = @('proj'); label = 'narrow-QA' })).token
  Check 'A tokens created' ($aliceTok -and $roTok -and $runTok -and $narrowTok)
  $lr = Api $A POST /api/v1/auth/login $null @{ username = 'admin'; password = $A.WebPw }
  $cookie = ($lr.Headers['Set-Cookie'] -split ';')[0]
  Check 'A web login ok' ($lr.Status -eq 200 -and $cookie) $lr.Text
  Check 'A session valid pre-backup' ((Api $A GET /api/v1/auth/session $null $null @{} $cookie).Status -eq 200)

  # ---- populate B with different data
  Api $B POST /api/v1/workspaces $B.Admin @{ name = 'onlyB' } | Out-Null
  PutItem $B $B.Admin default B_ONLY 'bOnlyValue' | Out-Null
  Api $B POST /api/v1/users $B.Admin @{ name = 'bob'; password = 'BobPassw0rd-QA!' } | Out-Null
  $bobTok = (Json (Api $B POST /api/v1/tokens $B.Admin @{ user = 'bob'; label = 'bobtok' })).token
  $blr = Api $B POST /api/v1/auth/login $null @{ username = 'admin'; password = $B.WebPw }
  $bcookie = ($blr.Headers['Set-Cookie'] -split ';')[0]
  Check 'B session valid pre-restore' ((Api $B GET /api/v1/auth/session $null $null @{} $bcookie).Status -eq 200)

  # ---- BACKUP via CLI
  $f = "$WORK\a.etb"
  $r = EC $A $A.Admin @('backup', '-o', $f) -Extra @{ ENVPIN_BACKUP_PASSPHRASE = $PASS }
  Check 'cli backup exit 0' ($r.Code -eq 0) ($r.Out + $r.Err)
  Check 'backup msg has no passphrase' (($r.Out + $r.Err) -notmatch [regex]::Escape($PASS))
  $bytes = [IO.File]::ReadAllBytes($f); "backup size: $($bytes.Length)"
  # permissions
  $acl = (icacls $f) -join "`n"
  Check 'backup file owner-only ACL' ($acl -notmatch 'BUILTIN\\Users|Everyone|Authenticated Users|BUILTIN\\Administrators' ) $acl
  # no clear text
  $needles = @('zzAlphaSecretValue111', 'descr-of-', 'QAMARK', 'QANOTEBODY', 'projSecretValue222', 'QAHIST', 'plainConfigQA', 'epk_', $aliceTok, 'alice', 'AlicePassw0rd', '$argon2', 'argon2', 'SEC_PLAIN', 'MY_NOTE', 'PROJ_SECRET', 'proj', 'admin', 'workspace', 'default', 'ro-QA', 'alice-cli', 'qatag', $A.WebPw, 'Ã¼nÃ¯', 'password', 'hash')
  foreach ($n in $needles) {
    $nb = [Text.Encoding]::UTF8.GetBytes($n)
    Check "backup has no plaintext '$n'" ((IndexOfBytes $bytes $nb) -lt 0)
  }
  # also utf-16
  Check 'backup has no utf16 QAMARK' ((IndexOfBytes $bytes ([Text.Encoding]::Unicode.GetBytes('QAMARK'))) -lt 0)
  # randomness: byte distribution roughly uniform after header
  $hist = New-Object int[] 256; foreach ($xb in $bytes[64..($bytes.Length - 1)]) { $hist[$xb]++ }
  $exp = ($bytes.Length - 64) / 256.0; $chi = 0.0; foreach ($xh in $hist) { $chi += [math]::Pow($xh - $exp, 2) / $exp }
  Check "backup body looks random (chi2=$([int]$chi))" ($chi -lt 400)
  $hdr = [Text.Encoding]::ASCII.GetString($bytes[0..15]) -replace '[^\x20-\x7e]', '.'
  "header bytes: $hdr  hex: $(($bytes[0..31] | % { $_.ToString('x2') }) -join '')"
  # two backups differ (random salt/nonce)
  $f2 = "$WORK\a2.etb"; $null = EC $A $A.Admin @('backup', '-o', $f2) -Extra @{ ENVPIN_BACKUP_PASSPHRASE = $PASS }
  Check 'two backups differ (salt/nonce)' ((Get-FileHash $f).Hash -ne (Get-FileHash $f2).Hash)

  # no overwrite without --force
  $before = (Get-FileHash $f).Hash
  $r = EC $A $A.Admin @('backup', '-o', $f) -Extra @{ ENVPIN_BACKUP_PASSPHRASE = $PASS }
  Check 'backup refuses overwrite w/o --force' ($r.Code -ne 0 -and $r.Err -match 'already exists' -and (Get-FileHash $f).Hash -eq $before) ($r.Err)
  $r = EC $A $A.Admin @('backup', '-o', $f, '--force') -Extra @{ ENVPIN_BACKUP_PASSPHRASE = $PASS }
  Check 'backup --force overwrites' ($r.Code -eq 0 -and (Get-FileHash $f).Hash -ne $before) ($r.Err)
  $acl = (icacls $f) -join "`n"
  Check 'overwritten file still owner-only' ($acl -notmatch 'BUILTIN\\Users|Everyone|Authenticated Users')
  $r = EC $A $A.Admin @('backup') -Extra @{ ENVPIN_BACKUP_PASSPHRASE = $PASS }
  Check 'backup w/o -o errors' ($r.Code -ne 0 -and $r.Err -match '-o')
  # passphrase validation (CLI)
  foreach ($bad in @('short', ' leadingspace1', 'trailing12 ')) {
    $r = EC $A $A.Admin @('backup', '-o', "$WORK\bad.etb") -Extra @{ ENVPIN_BACKUP_PASSPHRASE = $bad }
    Check "backup rejects passphrase '$bad'" ($r.Code -ne 0 -and -not (Test-Path "$WORK\bad.etb")) $r.Err
  }
  # passphrase via stdin twice (no terminal)
  $r = EC $A $A.Admin @('backup', '-o', "$WORK\stdin.etb") -In "$PASS`n$PASS`n"
  "stdin-passphrase backup: code=$($r.Code) out=$($r.Out.Trim()) err=$($r.Err.Trim())"
  $r = EC $A $A.Admin @('backup', '-o', "$WORK\mismatch.etb") -In "$PASS`nother-pass-123`n"
  "mismatch passphrase: code=$($r.Code) err=$($r.Err.Trim()) exists=$(Test-Path $WORK\mismatch.etb)"

  # ---- authorization: backup/restore with non-admin / narrowed / ro / run-only
  $bk = '{"passphrase":"abcdefgh1234"}'
  foreach ($t in @(@('alice', $aliceTok), @('narrow', $narrowTok))) {
    $r = Api $A POST /api/v1/backup $t[1] $bk; Check "backup as $($t[0]) -> 403" ($r.Status -eq 403) "$($r.Status) $($r.Text)"
    $r = Api $A POST /api/v1/restore $t[1] $bytes @{ 'X-Backup-Passphrase' = $PASS }; Check "restore as $($t[0]) -> 403" ($r.Status -eq 403) "$($r.Status) $($r.Text)"
  }
  foreach ($t in @(@('readonly', $roTok), @('runonly', $runTok))) {
    $r = Api $A POST /api/v1/backup $t[1] $bk; Check "backup as $($t[0]) -> 403" ($r.Status -eq 403) "$($r.Status) $($r.Text.Substring(0,[Math]::Min(200,$r.Text.Length)))"
    $r = Api $A POST /api/v1/restore $t[1] $bytes @{ 'X-Backup-Passphrase' = $PASS }; Check "restore as $($t[0]) -> 403" ($r.Status -eq 403) "$($r.Status)"
  }
  $r = Api $A POST /api/v1/backup $null $bk; Check 'backup no token -> 401' ($r.Status -eq 401) $r.Status
  $r = Api $A POST /api/v1/backup 'epk_bogus' $bk; Check 'backup bad token -> 401' ($r.Status -eq 401) $r.Status
  $r = Api $A POST /api/v1/restore $null $bytes @{ 'X-Backup-Passphrase' = $PASS }; Check 'restore no token -> 401' ($r.Status -eq 401) $r.Status
  # web session (cookie) for admin without CSRF header
  $r = Api $A POST /api/v1/backup $null $bk @{} $cookie; "backup via cookie without CSRF: $($r.Status)"
  Check 'backup via cookie w/o CSRF is refused' ($r.Status -in 401, 403) $r.Status
  # Cli as alice (non-admin)
  $r = EC $A $aliceTok @('backup', '-o', "$WORK\alice.etb") -Extra @{ ENVPIN_BACKUP_PASSPHRASE = $PASS }
  Check 'cli backup as non-admin: friendly error, no file' ($r.Code -ne 0 -and $r.Err -match 'administrator' -and -not (Test-Path "$WORK\alice.etb")) $r.Err
  $r = EC $A $narrowTok @('backup', '-o', "$WORK\narrow.etb") -Extra @{ ENVPIN_BACKUP_PASSPHRASE = $PASS }
  Check 'cli backup as narrowed admin: friendly error' ($r.Code -ne 0 -and $r.Err -match 'administrator' -and -not (Test-Path "$WORK\narrow.etb")) $r.Err

  # ---- API-level backup validity
  $r = Api $A POST /api/v1/backup $A.Admin '{"passphrase":""}'; Check 'api empty passphrase -> 400' ($r.Status -eq 400) $r.Status
  $r = Api $A POST /api/v1/backup $A.Admin '{"passphrase":"short"}'; Check 'api short passphrase -> 400' ($r.Status -eq 400) $r.Status
  $r = Api $A POST /api/v1/backup $A.Admin '{}'; Check 'api missing passphrase -> 400' ($r.Status -eq 400) $r.Status
  $r = Api $A POST /api/v1/backup $A.Admin 'notjson'; Check 'api bad json -> 400' ($r.Status -eq 400) $r.Status
  $r = Api $A POST /api/v1/backup $A.Admin '{"passphrase":"abcdefgh1234"}'
  Check 'api backup 200 octet-stream' ($r.Status -eq 200 -and $r.Headers['Content-Type'] -match 'octet-stream') "$($r.Status) $($r.Headers['Content-Type'])"
  "Content-Disposition: $($r.Headers['Content-Disposition'])"; "Cache-Control: $($r.Headers['Cache-Control'])"

  # ---- RESTORE on B: failure modes first (nothing must change)
  function BState { $i = Json (Api $B GET /api/v1/workspaces/default/items $B.Admin); (($i.items | % key | sort) -join ',') + '|' + ((Json (Api $B GET /api/v1/users $B.Admin)).users | % name | sort) -join ',' }
  $s0 = BState; "B state before: $s0"
  $HDR = @{ 'X-Backup-Passphrase' = $PASS }
  $r = Api $B POST /api/v1/restore $B.Admin $bytes @{ 'X-Backup-Passphrase' = 'wrong-passphrase-1' }; Check 'restore wrong passphrase -> 400/401/403/422' ($r.Status -in 400, 401, 403, 422) "$($r.Status) $($r.Text)"
  Check 'wrong passphrase msg does not echo passphrase' ($r.Text -notmatch 'wrong-passphrase-1')
  $r = Api $B POST /api/v1/restore $B.Admin $bytes @{}; Check 'restore missing passphrase header -> 400' ($r.Status -eq 400) $r.Status
  $r = Api $B POST /api/v1/restore $B.Admin ([byte[]]@()) $HDR; Check 'restore empty body -> 400' ($r.Status -eq 400) $r.Status
  $r = Api $B POST /api/v1/restore $B.Admin ([byte[]](1..200 | % { Get-Random -Max 256 })) $HDR; Check 'restore random bytes -> 400' ($r.Status -eq 400) $r.Text
  $r = Api $B POST /api/v1/restore $B.Admin ([Text.Encoding]::UTF8.GetBytes('hello world not a backup')) $HDR; Check 'restore text file -> 400' ($r.Status -eq 400) $r.Text
  $trunc = $bytes[0..($bytes.Length - 20)]; $r = Api $B POST /api/v1/restore $B.Admin ([byte[]]$trunc) $HDR; Check 'restore truncated -> 400' ($r.Status -eq 400) $r.Text
  $trunc = $bytes[0..40]; $r = Api $B POST /api/v1/restore $B.Admin ([byte[]]$trunc) $HDR; Check 'restore very truncated -> 400' ($r.Status -eq 400) $r.Text
  foreach ($pos in @(5, 20, 40, [int]($bytes.Length / 2), ($bytes.Length - 1))) {
    $t = [byte[]]$bytes.Clone(); $t[$pos] = $t[$pos] -bxor 0x01
    $r = Api $B POST /api/v1/restore $B.Admin $t $HDR; Check "restore tampered byte@$pos -> 400" ($r.Status -eq 400) "$($r.Status) $($r.Text)"
  }
  $t = [byte[]]($bytes + [byte[]](1, 2, 3)); $r = Api $B POST /api/v1/restore $B.Admin $t $HDR; "restore with appended trailing bytes: $($r.Status) $($r.Text)"
  Check 'state unchanged after all failed restores' ((BState) -eq $s0) (BState)
  Check 'B session still valid after failed restores' ((Api $B GET /api/v1/auth/session $null $null @{} $bcookie).Status -eq 200)

  # CLI: bad file / missing file / wrong passphrase / n answer
  $r = EC $B $B.Admin @('restore', "$WORK\nonexistent.etb") -Extra @{ ENVPIN_BACKUP_PASSPHRASE = $PASS }; Check 'cli restore missing file -> error' ($r.Code -ne 0 -and $r.Err -match 'cannot read') $r.Err
  [IO.File]::WriteAllText("$WORK\junk.etb", 'plain junk'); $r = EC $B $B.Admin @('restore', "$WORK\junk.etb", '--yes') -Extra @{ ENVPIN_BACKUP_PASSPHRASE = $PASS }; Check 'cli restore random file -> error' ($r.Code -ne 0 -and $r.Err -match 'not an ep backup') $r.Err
  $r = EC $B $B.Admin @('restore', $f, '--yes') -Extra @{ ENVPIN_BACKUP_PASSPHRASE = 'nope-wrong-pass' }; Check 'cli restore wrong passphrase -> error' ($r.Code -ne 0) ($r.Out + $r.Err); "wrong pass msg: $($r.Err.Trim())"
  $r = EC $B $B.Admin @('restore', $f, '--yes') -Extra @{ ENVPIN_BACKUP_PASSPHRASE = $null } -In "`n"; "empty passphrase via stdin: code=$($r.Code) err=$($r.Err.Trim())"
  Check 'cli restore empty passphrase -> error' ($r.Code -ne 0)
  $r = EC $B $B.Admin @('restore', $f) -Extra @{ ENVPIN_BACKUP_PASSPHRASE = $PASS } -In "n`n"; "answer n: code=$($r.Code) out=$($r.Out.Trim()) err=$($r.Err.Trim())"
  Check 'restore answering n -> nonzero, "nothing changed"' ($r.Code -ne 0 -and $r.Err -match 'nothing was changed')
  Check 'state unchanged after n' ((BState) -eq $s0)
  $r = EC $B $B.Admin @('restore', $f) -Extra @{ ENVPIN_BACKUP_PASSPHRASE = $PASS } -In "`n"; Check 'restore empty answer (default N) -> nothing changes' ($r.Code -ne 0 -and (BState) -eq $s0) ($r.Err)
  $r = EC $B $B.Admin @('restore', $f) -Extra @{ ENVPIN_BACKUP_PASSPHRASE = $PASS } -In ""; Check 'restore EOF on prompt -> nothing changes' ($r.Code -ne 0 -and (BState) -eq $s0) ($r.Err)
  # non-admin / narrowed via CLI on restore
  $r = EC $B $bobTok @('restore', $f, '--yes') -Extra @{ ENVPIN_BACKUP_PASSPHRASE = $PASS }; Check 'cli restore as non-admin -> friendly 403, unchanged' ($r.Code -ne 0 -and $r.Err -match 'administrator' -and (BState) -eq $s0) $r.Err

  # ---- real restore on B (y answer)
  $r = EC $B $B.Admin @('restore', $f) -Extra @{ ENVPIN_BACKUP_PASSPHRASE = $PASS } -In "y`n"
  "restore y: code=$($r.Code) out=$($r.Out.Trim()) err=$($r.Err.Trim())"
  Check 'restore y succeeds' ($r.Code -eq 0) $r.Err
  Check 'restore output has no passphrase' (($r.Out + $r.Err) -notmatch [regex]::Escape($PASS))
  # B's own admin token is not in the backup (different server) -> expect 401 now ; A's admin token works on B
  $r1 = Api $B GET /api/v1/ping $B.Admin; "B's old admin token after restore: $($r1.Status)"
  $r2 = Api $B GET /api/v1/ping $A.Admin; Check "A's admin token works on B after restore" ($r2.Status -eq 200) $r2.Status
  Check 'B old token (bob) no longer works' ((Api $B GET /api/v1/ping $bobTok).Status -eq 401)
  Check 'B old web session logged out' ((Api $B GET /api/v1/auth/session $null $null @{} $bcookie).Status -eq 401)
  Check "A's web cookie is not valid on B (sessions are not restored)" ((Api $B GET /api/v1/auth/session $null $null @{} $cookie).Status -eq 401)
  # read back everything on B
  $it = Json (Api $B GET /api/v1/workspaces/default/items $A.Admin)
  Check 'B has A items only' ((($it.items | % key | sort) -join ',') -notmatch 'B_ONLY')
  foreach ($k in $V.Keys) { $g = Json (Api $B GET "/api/v1/workspaces/default/items/$k" $A.Admin); Check "B value $k roundtrips" ($g.value -ceq $V[$k]) $g.value; Check "B desc $k" ($g.description -eq "descr-of-$k-QAMARK") }
  $g = Json (Api $B GET /api/v1/workspaces/default/items/MY_NOTE $A.Admin); Check 'B note body' ($g.value -ceq $noteBody -and $g.type -eq 'note') ($g | ConvertTo-Json -Compress)
  $g = Json (Api $B GET /api/v1/workspaces/default/items/PLAIN_CFG $A.Admin); Check 'B non-sensitive flag kept' ($g.sensitive -eq $false -and $g.value -eq 'plainConfigQA')
  $g = Json (Api $B GET /api/v1/workspaces/proj/items/PROJ_SECRET $A.Admin); Check 'B proj ws item' ($g.value -eq 'projSecretValue222')
  $hv = Json (Api $B GET /api/v1/workspaces/default/items/HIST_KEY/versions $A.Admin); Check 'B history 3 versions' ($hv.versions.Count -eq 3) ($hv | ConvertTo-Json -Compress)
  $rb = Api $B POST /api/v1/workspaces/default/items/HIST_KEY/rollback $A.Admin @{ version = 1 }; Check 'B rollback works' ($rb.Status -eq 200) $rb.Text
  $g = Json (Api $B GET /api/v1/workspaces/default/items/HIST_KEY $A.Admin); Check 'B rollback value v1' ($g.value -eq 'history-v1-QAHIST') $g.value
  $us = (Json (Api $B GET /api/v1/users $A.Admin)).users; Check 'B users = admin+alice' ((($us | % name | sort) -join ',') -eq 'admin,alice') (($us | % name) -join ',')
  Check 'B bob gone' (-not ($us | ? name -eq 'bob'))
  Check 'B workspace onlyB gone' (-not ((Json (Api $B GET /api/v1/workspaces $A.Admin)).workspaces | ? name -eq 'onlyB'))
  $r = Api $B GET /api/v1/ping $aliceTok; Check 'B alice token works' ($r.Status -eq 200) $r.Status
  $r = Api $B GET /api/v1/workspaces/proj/items/PROJ_SECRET $aliceTok; Check 'B alice reads proj' ($r.Status -eq 200 -and (Json $r).value -eq 'projSecretValue222') $r.Text
  $r = Api $B GET /api/v1/workspaces/default/items/SEC_PLAIN $aliceTok; Check 'B alice denied default (grants kept)' ($r.Status -in 403, 404) $r.Status
  $r = Api $B PUT /api/v1/workspaces/proj/items/X $roTok @{ value = 'x' }; Check 'B read-only token stays read-only' ($r.Status -eq 403) $r.Status
  $r = Api $B GET /api/v1/workspaces/default/items/SEC_PLAIN $roTok; Check 'B ro token reads' ($r.Status -eq 200) $r.Status
  $r = Api $B GET /api/v1/workspaces/default/items/SEC_PLAIN $runTok; Check 'B run-only token cannot read value' ($r.Status -in 403) "$($r.Status) $($r.Text)"
  $r = Api $B GET /api/v1/workspaces/default/items $narrowTok; Check 'B narrowed token denied default' ($r.Status -in 403, 404) $r.Status
  # web login with A's admin password on B
  $lr = Api $B POST /api/v1/auth/login $null @{ username = 'admin'; password = $A.WebPw }; Check "B web login with A's admin password" ($lr.Status -eq 200) $lr.Text
  $lr = Api $B POST /api/v1/auth/login $null @{ username = 'alice'; password = 'AlicePassw0rd-QA!' }; Check 'B web login alice with her password' ($lr.Status -eq 200) $lr.Text
  $lr = Api $B POST /api/v1/auth/login $null @{ username = 'admin'; password = $B.WebPw }; Check "B old admin password no longer works" ($lr.Status -eq 401) $lr.Status
  # Audit log
  $au = Api $B GET '/api/v1/audit?limit=500' $A.Admin; $aj = Json $au
  "audit sample: " + $au.Text.Substring(0, [Math]::Min(300, $au.Text.Length))
  Check 'B audit contains restore event' ($au.Text -match '"action":"restore","result":"ok"') 
  Check 'B audit contains A history (backup event)' ($au.Text -match 'backup')
  foreach ($bad in @($PASS, 'zzAlphaSecretValue111', 'QANOTEBODY', 'projSecretValue222', 'wrong-passphrase-1', 'nope-wrong-pass')) { Check "B audit has no '$bad'" ($au.Text -notmatch [regex]::Escape($bad)) }
  $aa = (Api $A GET '/api/v1/audit?limit=500' $A.Admin).Text
  Check 'A audit has backup events' ($aa -match 'backup')
  foreach ($bad in @($PASS, 'abcdefgh1234', 'zzAlphaSecretValue111', 'QANOTEBODY')) { Check "A audit has no '$bad'" ($aa -notmatch [regex]::Escape($bad)) }
  # Logs
  foreach ($s in @($A, $B)) {
    $log = (Get-Content "$($s.Dir)\server.out", "$($s.Dir)\server.err" -Raw) -join "`n"
    foreach ($bad in @($PASS, 'abcdefgh1234', 'wrong-passphrase-1', 'nope-wrong-pass', 'zzAlphaSecretValue111', 'QANOTEBODY', 'projSecretValue222', 'QAMARK')) { Check "server $($s.Name) log has no '$bad'" ($log -notmatch [regex]::Escape($bad)) }
  }
  # B on-disk store: no clear text (data dir)
  Start-Sleep 1
  foreach ($s in @($B)) {
    $hit = $false; Get-ChildItem "$($s.Dir)\data" -Recurse -File | ? { $_.Name -notmatch 'admin-token' } | % { $fs = [IO.File]::Open($_.FullName, 'Open', 'Read', 'ReadWrite'); $bb = New-Object byte[] $fs.Length; $null = $fs.Read($bb, 0, $bb.Length); $fs.Close(); foreach ($n in 'zzAlphaSecretValue111', 'QANOTEBODY', 'projSecretValue222', 'QAHIST', 'QAMARK') { if ((IndexOfBytes $bb ([Text.Encoding]::UTF8.GetBytes($n))) -ge 0) { $hit = $true; "CLEAR TEXT $n in $($_.FullName)" } } }
    Check 'B data dir has no clear text of restored values' (-not $hit)
  }
  # B data persists across restart after restore? (restart B on same dirs)
  Stop-Process -Id $B.Proc.Id -Force; Start-Sleep 1
  $old = @{}; foreach ($k in $B.Env.Keys) { $old[$k] = [Environment]::GetEnvironmentVariable($k); [Environment]::SetEnvironmentVariable($k, $B.Env[$k]) }
  $B.Proc = Start-Process -FilePath $EXE -ArgumentList 'server' -PassThru -WindowStyle Hidden -RedirectStandardOutput "$($B.Dir)\server2.out" -RedirectStandardError "$($B.Dir)\server2.err"
  foreach ($k in $B.Env.Keys) { [Environment]::SetEnvironmentVariable($k, $old[$k]) }
  for ($i = 0; $i -lt 50; $i++) { try { $null = Invoke-WebRequest "$($B.Url)/api/v1/health" -UseBasicParsing -TimeoutSec 2; break } catch { Start-Sleep -Milliseconds 300 } }
  $g = Json (Api $B GET /api/v1/workspaces/default/items/SEC_PLAIN $A.Admin); Check 'B restored data survives a server restart' ($g.value -eq 'zzAlphaSecretValue111') ($g | ConvertTo-Json -Compress)
  Check 'B after restart: server log mentions no new admin token' ((Get-Content "$($B.Dir)\server2.out" -Raw) -notmatch 'Admin token \(shown once\)')

  # ---- restore --yes + JSON + same-server restore (caller token kept)
  $r = EC $A $A.Admin @('restore', $f, '--yes', '--json') -Extra @{ ENVPIN_BACKUP_PASSPHRASE = $PASS }; Check 'restore --yes --json on same server' ($r.Code -eq 0 -and (($r.Out | ConvertFrom-Json).restored -eq $true)) ($r.Out + $r.Err)
  Check 'A: old web cookie dead after same-server restore' ((Api $A GET /api/v1/auth/session $null $null @{} $cookie).Status -eq 401)
  Check 'A: admin token still works (it is in the backup)' ((Api $A GET /api/v1/ping $A.Admin).Status -eq 200)
  $r = EC $A $A.Admin @('backup', '-o', "$WORK\json.etb", '--json') -Extra @{ ENVPIN_BACKUP_PASSPHRASE = $PASS }; Check 'backup --json' ($r.Code -eq 0 -and ($r.Out | ConvertFrom-Json).file) $r.Out

  # ---- argv check: passphrase never on the command line (inspect child process command line during a slow-ish run)
  $cmdlineLeak = $false
  $procs = Get-CimInstance Win32_Process -Filter "Name like 'qa16_envpin%'" | % CommandLine
  foreach ($c in $procs) { if ($c -match [regex]::Escape($PASS) -or $c -match 'X-Backup') { $cmdlineLeak = $true } }
  Check 'no envpin process has passphrase in its command line' (-not $cmdlineLeak)
} finally {
  Clean-Srvs
  Remove-Item -Recurse -Force $WORK -ErrorAction SilentlyContinue
}
"FAILS: $global:Fails"




