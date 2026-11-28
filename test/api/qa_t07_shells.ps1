param([string]$Dir)
# Evaluate /env output (env.bash / env.zsh / env.powershell written by qa_t07_c.ps1) in real bash, zsh (WSL),
# Windows PowerShell 5.1 and pwsh 7, and compare every value with expected.json.  Run with pwsh 7.
$exp = Get-Content "$Dir\expected.json" -Raw -Encoding UTF8 | ConvertFrom-Json -AsHashtable
$w = "/mnt/" + $Dir.Substring(0,1).ToLower() + $Dir.Substring(2).Replace('\','/')
$keys = ($exp.Keys | sort) -join ' '
$u8 = New-Object Text.UTF8Encoding($false)
function B64($s) { [Convert]::ToBase64String([Text.Encoding]::UTF8.GetBytes($s)) }
function Cmp($name, $lines) {
  $got = @{}
  foreach ($l in $lines) { if ("$l" -match '^(\w+)=(.*)$') { $got[$Matches[1]] = $Matches[2] } else { Write-Host "   other output: $l" } }
  $bad = 0
  foreach ($k in $exp.Keys) { if ($got[$k] -ne (B64 $exp[$k])) { $bad++; Write-Host "FAIL  $name $k" } }
  Write-Host "$name : $($exp.Count - $bad)/$($exp.Count) values round-trip"
}
$loop = 'for k in ' + $keys + '; do printf "%s=%s\n" "$k" "$(printf %s "${!k}" | base64 -w0)"; done'
$zloop = 'for k in ' + $keys + '; do printf "%s=%s\n" "$k" "$(printf %s "${(P)k}" | base64 -w0)"; done'
$sc = @{
  'chk_bash.sh' = "cd `"`$(dirname `"`$0`")`"`nsource ./env.bash`n$loop`n"
  'chk_eval.sh' = "cd `"`$(dirname `"`$0`")`"`neval `"`$(cat ./env.bash)`"`n$loop`n"
  'chk_zsh.sh'  = "cd `"`$(dirname `"`$0`")`"`nsource ./env.zsh`n$zloop`n"
  'chk_zsh_eval.sh' = "cd `"`$(dirname `"`$0`")`"`neval `"`$(cat ./env.zsh)`"`n$zloop`n"
}
foreach ($n in $sc.Keys) { [IO.File]::WriteAllText("$Dir\$n", $sc[$n].Replace("`r`n","`n"), $u8) }
Cmp 'bash(source)' (wsl -d Ubuntu -- bash "$w/chk_bash.sh" 2>&1)
Cmp 'bash(eval)'   (wsl -d Ubuntu -- bash "$w/chk_eval.sh" 2>&1)
Cmp 'zsh(source)'  (wsl -d Ubuntu -- zsh "$w/chk_zsh.sh" 2>&1)
Cmp 'zsh(eval)'    (wsl -d Ubuntu -- zsh "$w/chk_zsh_eval.sh" 2>&1)
foreach ($ps in 'powershell','pwsh') {
  $tmp = "$Dir\ps_check_$ps.ps1"
  $kl = ($exp.Keys | sort | % { "'$_'" }) -join ','
  $body = @"
`$ErrorActionPreference='Stop'
Invoke-Expression ([IO.File]::ReadAllText('$Dir\env.powershell', (New-Object Text.UTF8Encoding(`$false))))
foreach (`$k in $kl) { `$v = (Get-Item "env:`$k").Value; "`$k=" + [Convert]::ToBase64String([Text.Encoding]::UTF8.GetBytes(`$v)) }
"@
  [IO.File]::WriteAllText($tmp, $body, (New-Object Text.UTF8Encoding($true)))
  Cmp $ps (& $ps -NoProfile -ExecutionPolicy Bypass -File $tmp 2>&1)
}
