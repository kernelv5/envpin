$q = "$env:TEMP\qa26"
$env:HOME="$q\h"; $env:USERPROFILE="$q\h"; $env:APPDATA="$q\h\a"; $env:LOCALAPPDATA="$q\h\l"
New-Item -ItemType Directory -Force "$q\h\a","$q\h\l" | Out-Null
$script:cmds = New-Object System.Collections.ArrayList
function Walk($bin, $path) {
  $out = (& $bin @path --help 2>&1 | Out-String)
  [void]$script:cmds.Add(($path -join ' '))
  $in=$false
  foreach ($l in $out -split "`r?`n") {
    if ($l -match '^Available Commands:') { $in=$true; continue }
    if ($in -and $l -match '^\S') { $in=$false }
    if ($in -and $l -match '^\s+(\S+)\s') { if ($Matches[1] -notin 'help','completion') { Walk $bin ($path + $Matches[1]) } }
  }
}
Walk "$q\envpin-t26-head.exe" @()
$all = $script:cmds | Sort-Object -Unique
"commands: $($all.Count)"
$diffs=0
foreach ($c in $all) {
  $p = @(); if ($c) { $p = $c -split ' ' }
  $a = (& "$q\envpin-t26-head.exe" @p --help 2>&1 | Out-String)
  $b = (& "$q\envpin-t26-new.exe" @p --help 2>&1 | Out-String)
  if ($a -ne $b) { $diffs++; "=== DIFF: envpin $c"; Compare-Object ($a -split "`r?`n") ($b -split "`r?`n") | ForEach-Object { "$($_.SideIndicator) $($_.InputObject)" } }
}
"commands differing: $diffs"
foreach ($c in 'configure','ping') { $p=@($c); $m = (& "$q\envpin-t26-new.exe" @p --help 2>&1 | Out-String) -split "`r?`n" | ForEach-Object { $_.Length } | Measure-Object -Maximum; "$c max line length: $($m.Maximum)" }
