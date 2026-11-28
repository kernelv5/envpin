param([string]$Base, [string]$Admin, [string]$State, [string]$OutDir)
. "$PSScriptRoot\qa_t07_lib.ps1"
$script:Base = $Base
$s = Get-Content $State | ConvertFrom-Json
$W = '/api/v1/workspaces'
$r = Call POST /api/v1/workspaces -Token $Admin -Body @{name='envws'}; Check envws $r.Status 201
$vals = [ordered]@{
  PLAIN_V   = 'simple'
  SPACES    = 'a b  c'
  SQUOTE    = "it's a 'test'"
  DQUOTE    = 'say "hi"'
  DOLLAR    = 'cost $HOME ${PATH} $(whoami) $env:USERNAME'
  BACKTICK  = 'a`b `whoami` ``'
  BACKSLASH = 'C:\path\to\file\ and \n \$'
  NEWLINE   = "line1`nline2`nline3"
  CRLF      = "a`r`nb"
  UNICODE   = ("caf" + [char]0xe9 + " " + [char]0x4e2d + [char]0x6587 + " " + [char]::ConvertFromUtf32(0x1F600))
  SEMI      = 'a; echo PWNED; b && c | d > e'
  GLOB      = '*.txt ? [a-z] ~ # comment'
  PCT       = '100% %PATH% !history!'
  EQUALS    = 'k=v=w'
  LEADDASH  = '-n -e'
  TRAILSP   = 'trail   '
  EMPTYISH  = ' '
}
foreach ($k in $vals.Keys) { $r = Call PUT "$W/envws/items/$k" -Token $Admin -Body @{value=$vals[$k]; tags=@('t1','t2')}; Check "put-$k" $r.Status 201 }
$r = Call PUT "$W/envws/items/ONLY_T1" -Token $Admin -Body @{value='only1'; tags=@('t1')}; Check put-only $r.Status 201
$r = Call PUT "$W/envws/items/NOTE_ONE" -Token $Admin -Body @{value='# note'; type='note'; tags=@('t1','t2')}; Check put-note $r.Status 201
$r = Call PUT "$W/envws/items/CFG" -Token $Admin -Body @{value='debug'; sensitive=$false}; Check put-cfg $r.Status 201
$r = Call PUT "$W/envws/items/OLD_EXPIRED" -Token $Admin -Body @{value='oldval'; expires_at=(Get-Date).ToUniversalTime().AddMinutes(-5).ToString('o')}; Check put-expired $r.Status 201
$r = Call PUT "$W/envws/items/FUTURE" -Token $Admin -Body @{value='fut'; expires_at=(Get-Date).ToUniversalTime().AddDays(5).ToString('o')}; Check put-future $r.Status 201

$r = Call POST /api/v1/env -Token $Admin -Body @{workspace='envws'; shell='json'}; Check env-json $r.Status 200
Check env-json-notes-excluded (($r.Json.keys -contains 'NOTE_ONE')) False
Check env-json-expired-skipped ($r.Json.skipped -join ',') OLD_EXPIRED
Check env-json-expired-not-in-keys ($r.Json.keys -contains 'OLD_EXPIRED') False
Check env-json-count $r.Json.count ($r.Json.keys.Count)
Check env-json-future-included ($r.Json.keys -contains 'FUTURE') True
Write-Host "info keys: $($r.Json.keys -join ',')"
foreach ($v in $r.Json.vars) { if ($vals.Contains($v.Key)) { Check "json-val-$($v.Key)" $v.Value $vals[$v.Key] } }
Check env-json-sensitive-flag (($r.Json.vars | ? key -eq 'CFG').sensitive) False
$r = Call POST /api/v1/env -Token $Admin -Body @{workspace='envws'; shell='json'; tags=@('t1')}; Check env-tag-t1 ($r.Json.keys -contains 'ONLY_T1') True; Check env-tag-t1-no-cfg ($r.Json.keys -contains 'CFG') False
$r = Call POST /api/v1/env -Token $Admin -Body @{workspace='envws'; shell='json'; tags=@('t1','t2')}; Check env-tags-and ($r.Json.keys -contains 'ONLY_T1') False; Check env-tags-and-has ($r.Json.keys -contains 'PLAIN_V') True
$r = Call POST /api/v1/env -Token $Admin -Body @{workspace='envws'; shell='json'; tags=@('nope')}; Check env-tags-none $r.Json.count 0; Check env-tags-none-keys-array ($r.Raw -match '"keys":\[\]') True
$r = Call POST /api/v1/env -Token $Admin -Body @{workspace='envws'; shell='fish'}; CheckErr env-bad-shell $r 400 bad_request
$r = Call POST /api/v1/env -Token $Admin -Body @{workspace='envws'; shell='bash'; purpose='steal'}; CheckErr env-bad-purpose $r 400 bad_request
$r = Call POST /api/v1/env -Token $Admin -Body @{workspace='nows'; shell='bash'}; CheckErr env-no-ws $r 404 not_found
$r = Call POST /api/v1/env -Token $Admin -RawBody '{"workspace":"envws","shell":"bash","x":1}'; CheckErr env-unknown-field $r 400 bad_request
$r = Call POST /api/v1/env -Token $Admin -Body @{shell='json'}; Check env-default-ws $r.Json.workspace default
$r = Call POST /api/v1/env -Token $Admin -Body @{workspace='envws'; shell='BASH'}; Check env-shell-case $r.Status 200

# write scripts per shell
foreach ($sh in 'bash','zsh','powershell') {
  $r = Call POST /api/v1/env -Token $Admin -Body @{workspace='envws'; shell=$sh}; Check "env-$sh" $r.Status 200
  Check "env-$sh-count" $r.Json.count $r.Json.keys.Count
  [IO.File]::WriteAllText("$OutDir\env.$sh", $r.Json.script, (New-Object Text.UTF8Encoding($false)))
}
# expected values as JSON for comparison
$exp = @{}; foreach ($k in $vals.Keys) { $exp[$k] = $vals[$k] }; $exp['CFG']='debug'; $exp['ONLY_T1']='only1'; $exp['FUTURE']='fut'
[IO.File]::WriteAllText("$OutDir\expected.json", ($exp | ConvertTo-Json), (New-Object Text.UTF8Encoding($false)))
Write-Host "FAILS: $($script:Fails.Count) $($script:Fails -join '; ')"
