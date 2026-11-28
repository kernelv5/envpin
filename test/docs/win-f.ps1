param([string]$Root)
. "$PSScriptRoot\win-env.ps1" -Root $Root
# point the client at the current server
ep configure --host 127.0.0.1 --port $Port --yes | Out-Null
$env:ENVPIN_TOKEN = $AdminTok
$ed = "$Root\fake ed"; New-Item -ItemType Directory -Force $ed | Out-Null
@'
@echo off
echo ARGS: %* >> "%EDLOG%"
set "last=%~1"
:loop
shift
if "%~1"=="" goto done
set "last=%~1"
goto loop
:done
echo edited-by-fake>> "%last%"
'@ | Set-Content "$ed\ed.cmd" -Encoding ascii
Copy-Item "$ed\ed.cmd" "$Root\bin\fakeed.cmd"
$env:EDLOG = "$Root\edlog.txt"; Remove-Item $env:EDLOG -ErrorAction SilentlyContinue
Rn 'EDITOR="fakeed --wait" notes add (PATH, arg)' { $env:EDITOR='fakeed --wait'; ep notes add ideas }
Rn 'EDITOR quoted path with spaces + flag' { $env:EDITOR="`"$ed\ed.cmd`" --flag value"; ep notes add "spaced path note" --tag ops }
Rn 'EDITOR unquoted path with spaces (no args)' { $env:EDITOR="$ed\ed.cmd"; ep notes add "unquoted note" }
Rn 'EDITOR single-quoted path + arg' { $env:EDITOR="'$ed\ed.cmd' -x"; ep notes edit ideas }
Rn 'EDITOR unquoted path with spaces + arg (expected fail?)' { $env:EDITOR="$ed\ed.cmd --wait"; ep notes edit ideas }
Rn 'VISUAL beats EDITOR' { $env:VISUAL='fakeed --visual'; $env:EDITOR='nonexistent-ed'; ep notes edit ideas; Remove-Item Env:VISUAL }
Rn 'missing editor' { $env:EDITOR='no-such-editor-xyz'; ep notes add zzz }
Rn 'unterminated quote' { $env:EDITOR='"fakeed'; ep notes add zzz }
Rn 'bad title' { $env:EDITOR='fakeed'; ep notes add "a/b" }
Rn 'edlog' { Get-Content $env:EDLOG }
Rn 'show notes' { $env:EDITOR='fakeed'; ep show --type note }
Rn 'tags kept after edit' { ep notes edit "spaced path note"; ep show --type note --tag ops }
Rn 'note via api' { curl.exe -s -H "Authorization: Bearer $AdminTok" "$S/api/v1/workspaces/dev/items/spaced%20path%20note" }
Rn 'temp files left' { Get-ChildItem $env:TEMP -Filter 'envpin-note*' -ErrorAction SilentlyContinue | Select-Object -First 3 Name; Get-ChildItem $env:TEMP -Filter '*envpin*' -ErrorAction SilentlyContinue | Where-Object { $_.Name -like '*note*' } | Select Name }
Rn 'audit notes' { curl.exe -s -H "Authorization: Bearer $AdminTok" "$S/api/v1/audit?limit=12" | python -I -c "import sys,json;[print(e['action'],e['result'],e.get('key'),e.get('detail')) for e in json.load(sys.stdin)['events']]" }
Rn 'audit with value scan' { curl.exe -s -H "Authorization: Bearer $AdminTok" "$S/api/v1/audit?limit=1000" | Select-String -SimpleMatch 'edited-by-fake' | Measure-Object | % Count }
