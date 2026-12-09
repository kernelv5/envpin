param([string]$Root)
. "$PSScriptRoot\win-env.ps1" -Root $Root
ep configure --host 127.0.0.1 --port $Port --yes | Out-Null
$env:ENVPIN_TOKEN=$AdminTok
Rn 'ws 64 chars ok' { ep workspace new ('a'*64) }
Rn 'ws 65 chars' { ep workspace new ('a'*65) }
Rn 'ws uppercase' { ep workspace new Bad }
Rn 'ws underscore' { ep workspace new bad_name }
Rn 'key 1ABC' { ep secret set 1ABC abcdefghij }
Rn 'key with dash' { ep secret set A-B abcdefghij }
Rn 'desc 500' { ep secret set D500 abcdefghij --desc ('d'*500) }
Rn 'desc 501' { ep secret set D501 abcdefghij --desc ('d'*501) }
Rn 'expires date' { ep secret set EXP1 abcdefghij --expires 2027-01-31; ep secret set EXP2 abcdefghij --expires 2027-01-31T18:00:00Z; ep secret set EXP3 abcdefghij --expires 'bad' }
Rn 'expired secret skipped w/ warning on load' { ep secret set EXPD abcdefghij --expires 2020-01-01; Invoke-Expression (& ep shell init powershell | Out-String); ep load --tag zzz; ep run --tag zzz -- cmd /c echo hi }
Rn 'update keeps tags/desc/expiry; --tag replaces; --desc "" clears; --plain=false' {
  ep secret set UPD abcdefghij --tag a --tag b --desc "first" --expires 2027-05-05
  ep secret set UPD newvalue12345
  ep show --search upd
  ep secret set UPD newvalue12346 --tag c --desc "" --expires ""
  ep show --search upd --json | Select-String -Pattern '"tags"|description|expires_at' -Context 0,1 | Out-String
  ep secret set UPD plainvalue --plain
  ep secret set UPD newvalue99999 --plain=false
  ep show --search upd }
Rn 'history keeps last 10' { 1..13 | ForEach-Object { ep secret set HIST "value-number-$_" | Out-Null }; (ep secret history HIST | Measure-Object -Line).Lines }
Rn 'note title 200 / 201 / slash / empty' { $env:EDITOR='cmd /c echo.>nul'; ep notes add ('t'*201); ep notes add 'a/b'; ep notes add '' }
Rn 'import tag dup' { 'Z_ONE=zvalue12345' | Set-Content "$Root\z.env"; ep import "$Root\z.env" --tag x }
Rn 'user add --password hidden; backup passphrase 1025' { $env:ENVPIN_BACKUP_PASSPHRASE=('p'*1025); ep backup -o "$Root\big.etb"; Remove-Item Env:ENVPIN_BACKUP_PASSPHRASE }
Rn 'token ttl 0 and bad' { ep token create --label t0 --ttl 0; ep token create --label tbad --ttl abc }
Rn 'export env excludes notes' { ep export --yes | Select-String 'docnote' | Measure-Object | % Count; ep export --yes --format json | Select-String 'docnote' | Measure-Object | % Count }
Remove-Item Env:ENVPIN_TOKEN
