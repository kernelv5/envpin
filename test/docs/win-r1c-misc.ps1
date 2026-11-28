# T24 QA 1c: key length boundary and the "default Notepad refused without a terminal" note. usage: pwsh -NoProfile -File win-r1c-misc.ps1 -Root <tempdir>
param([string]$Root)
. "$PSScriptRoot\win-env.ps1" -Root $Root 2>$null
ep configure --host 127.0.0.1 --port $Port --yes | Out-Null
$env:ENVPIN_TOKEN=$AdminTok
Rn 'key 256 chars (max)' { ep secrets set ('K'*256) abcdefghij }
Rn 'key 257 chars' { ep secrets set ('K'*257) abcdefghij }
Rn 'key 1 char' { ep secrets set Z abcdefghij }
Rn 'key starts with digit' { ep secrets set 1ABC abcdefghij }
Rn 'key with dash' { ep secrets set A-B abcdefghij }
Remove-Item Env:EDITOR,Env:VISUAL -ErrorAction SilentlyContinue
Rn 'notes add, no EDITOR/VISUAL, stdin piped (not a terminal)' { 'x' | ep notes add nopenote1 }
Rn 'notes add, no EDITOR/VISUAL, stdin = NUL' { cmd /c "ep notes add nopenote2 < NUL" }
Rn 'show notes (none expected)' { ep show --type note }
$env:EDITOR='cmd /c echo.>nul'
Rn 'EDITOR set, stdin piped: no refusal message expected' { 'x' | ep notes add nopenote3 }
Remove-Item Env:EDITOR -ErrorAction SilentlyContinue
