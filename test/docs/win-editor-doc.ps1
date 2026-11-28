# T24 r1b: docs/cli.md EDITOR examples on Windows. Needs a fake editor exe at $EditorDir\edit.exe (path with a space).
param([string]$Root,[string]$EditorDir)
. "$PSScriptRoot\win-env.ps1" -Root $Root
ep configure --host 127.0.0.1 --port $Port --yes | Out-Null
$env:ENVPIN_TOKEN = $AdminTok
$env:EDLOG = "$Root\edlog2.txt"; Remove-Item $env:EDLOG -ErrorAction SilentlyContinue
# literal doc example, path substituted: $env:EDITOR = '"C:\Program Files\My Editor\edit.exe" --wait'
Rn 'doc example (quoted path + --wait): notes add' { $env:EDITOR = '"' + $EditorDir + '\edit.exe" --wait'; ep notes add docnote1; "exit=$LASTEXITCODE" }
Rn 'doc example: notes edit' { ep notes edit docnote1; "exit=$LASTEXITCODE" }
Rn 'unquoted spaced path, no args: notes add' { $env:EDITOR = "$EditorDir\edit.exe"; ep notes add docnote2; "exit=$LASTEXITCODE" }
Rn 'unquoted spaced path, no args: notes edit' { ep notes edit docnote2; "exit=$LASTEXITCODE" }
Rn 'unquoted spaced path + arg (doc says must quote)' { $env:EDITOR = "$EditorDir\edit.exe --wait"; ep notes add docnote3; "exit=$LASTEXITCODE" }
Rn 'doc example EDITOR="code --wait" style (PATH exe)' { Copy-Item "$EditorDir\edit.exe" "$Root\bin\fakecode.exe"; $env:EDITOR = 'fakecode --wait'; ep notes add docnote4; "exit=$LASTEXITCODE" }
Rn 'edlog' { Get-Content $env:EDLOG }
Rn 'notes' { ep show --type note }
