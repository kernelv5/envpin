param([string]$Root)
. "$PSScriptRoot\win-env.ps1" -Root $Root
Invoke-Expression (& ep shell init powershell | Out-String)
Rn 'load (no tag)' { ep load; $LASTEXITCODE }
Rn 'env after load' { "DB_PASSWORD set: $([bool]$env:DB_PASSWORD) LOG_LEVEL=$env:LOG_LEVEL LOADED=$env:ENVPIN_LOADED" }
Rn 'unload' { ep unload }
Rn 'env after unload' { "DB_PASSWORD set: $([bool]$env:DB_PASSWORD) LOADED=[$env:ENVPIN_LOADED]" }
Rn 'load tag backend tag postgres' { ep secrets set PG_HOST db.internal --tag backend --tag postgres --plain; ep load --tag backend --tag postgres }
Rn 'unload' { ep unload }
Rn 'load -w dev --verbose' { ep -w dev load --verbose }
Rn 'unload' { ep unload }
Rn 'security off --yes' { ep security off --yes; "ENVPIN_SECURITY=$env:ENVPIN_SECURITY" }
Rn 'get cleartext' { ep secrets get DB_PASSWORD }
Rn 'security' { ep security }
Rn 'security on' { ep security on; "ENVPIN_SECURITY=[$env:ENVPIN_SECURITY]" }
Rn 'security off prompt via pipe? (ps)' { "y" | ep security off; "ENVPIN_SECURITY=[$env:ENVPIN_SECURITY]"; ep security on }
Rn 'run (cmd echo)' { ep run -- cmd /c "echo %DB_PASSWORD% %LOG_LEVEL%" }
Rn 'run no dashes' { ep run --tag backend cmd /c "echo %LOG_LEVEL%" }
Rn 'run exit code' { ep run -- cmd /c "exit 7"; "code=$LASTEXITCODE" }
Rn 'run notfound' { ep run -- nonexistent-cmd-xyz; "code=$LASTEXITCODE" }
Rn 'run -w ... example' { ep run -w dev --tag backend -- cmd /c "echo %PG_HOST%" }
Rn 'run pwsh redact' { ep run -- pwsh -NoProfile -Command '$env:DB_PASSWORD' }
# import / export
$d = "$Root\files"; New-Item -ItemType Directory -Force $d | Out-Null
Set-Content "$d\.env" "# c`nexport A_ONE=one-value`nB_TWO=`"two value`"`nC_EMPTY=" -Encoding utf8
Set-Content "$d\prod.env" "P_ONE=1abcdefgh`nP_TWO=2abcdefgh"
Set-Content "$d\secrets.json" '{"J_ONE":"jvalue1234"}'
Push-Location $d
Rn 'import .env' { ep import .env }
Rn 'import prod --tag' { ep import prod.env --tag prod --tag imported }
Rn 'import json overwrite -w staging' { ep import secrets.json --overwrite -w staging }
Rn 'import json again no overwrite' { ep import secrets.json -w staging }
Rn 'show staging' { ep -w staging show }
Rn 'export -o backup.env (no tty, no yes)' { ep export -o backup.env }
Rn 'export -o backup.env --yes' { ep export --yes -o backup.env; Get-Content backup.env }
Rn 'export again no force' { ep export --yes -o backup.env }
Rn 'export json tag' { ep export --format json --tag prod -o prod.json --yes; Get-Content prod.json -Raw }
Rn 'export --yes -o .env (exists)' { ep export --yes -o .env }
Rn 'export stdout' { ep export --yes }
Rn 'export type' { ep export --yes --type note }
Pop-Location
# backup/restore
Rn 'backup' { $env:ENVPIN_BACKUP_PASSPHRASE='backup-pass-1'; ep backup -o "$d\nightly.etb"; ep backup -o "$d\nightly.etb" ; ep backup -o "$d\nightly.etb" --force; "pass8: "; $env:ENVPIN_BACKUP_PASSPHRASE='short'; ep backup -o "$d\n2.etb" }
Rn 'restore --yes' { $env:ENVPIN_BACKUP_PASSPHRASE='backup-pass-1'; ep restore "$d\nightly.etb" --yes; ep ping }
Rn 'restore wrong pass' { $env:ENVPIN_BACKUP_PASSPHRASE='nope-nope-nope'; ep restore "$d\nightly.etb" --yes }
Remove-Item Env:ENVPIN_BACKUP_PASSPHRASE
