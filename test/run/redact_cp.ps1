# QA: random non-ASCII secrets x console code pages x UTF-16LE (Windows).
# Usage: set the env as test\run\setup.ps1 does ($QA, $QAEXE, ENVPIN_*; $Adm admin token, $RunTok run-only token), then dot-source.
$ErrorActionPreference = 'Stop'
$u = $env:ENVPIN_SERVER
$L1 = [Text.Encoding]::GetEncoding(28591)
function PutS($k, $v, $tags) {
  $b = [Text.Encoding]::UTF8.GetBytes((@{ value = $v; tags = @($tags) } | ConvertTo-Json -Compress))
  Invoke-RestMethod -Method PUT -Uri "$u/api/v1/workspaces/default/items/$k" -Headers @{ Authorization = "Bearer $Adm" } -ContentType 'application/json' -Body $b | Out-Null
}
# chars present in cp437, cp850 and cp1252
$pool = @(0xE4,0xF6,0xFC,0xE9,0xE8,0xEA,0xEB,0xE1,0xED,0xF3,0xFA,0xF1,0xE7,0xE0,0xE2,0xF9,0xFB,0xFF,0xDF,0xC4,0xD6,0xDC) | % { [string][char]$_ }
$rng = New-Object Random 12345
$secs = @{}
foreach ($i in 1..6) {
  $n = 8 + $rng.Next(8); $v = ''
  foreach ($j in 1..$n) { if ($rng.Next(3) -eq 0) { $v += $pool[$rng.Next($pool.Count)] } else { $v += [string][char](97 + $rng.Next(26)) } }
  if ($v -notmatch '[^\x00-\x7f]') { $v += [string][char]0xE4 }
  $secs["RND$i"] = $v
}
$secs['GREEK437'] = ([string][char]0x3B1) + ([string][char]0x3A9) + ([string][char]0x3C3) + ([string][char]0x3C0) + '-greekonly437'
$secs['EURO1252'] = 'euro' + [string][char]0x20AC + 'price-secret'
$secs['CJK'] = ([string][char]0x65E5) + ([string][char]0x672C) + ([string][char]0x8A9E) + '-cjk-secret'
foreach ($k in $secs.Keys) { PutS $k $secs[$k] @('cp') }
$fail = 0
function Check($name, $ok) { if ($ok) { "PASS $name" } else { "FAIL $name"; $script:fail++ } }
$env:ENVPIN_TOKEN = $RunTok
$names = @($secs.Keys | sort)
$echo = ($names | % { "%$_%" }) -join ' / '
foreach ($cp in 437, 850, 1252, 65001) {
  $out = "$QA\cp$cp.bin"
  cmd /c "chcp $cp >nul & `"$QAEXE`" run --tag cp -- cmd /c echo $echo > `"$out`" 2>nul"
  $txt = $L1.GetString([IO.File]::ReadAllBytes($out))
  $marked = @()
  foreach ($k in $names) {
    $v = $secs[$k]
    $encs = @(, [Text.Encoding]::UTF8.GetBytes($v))
    try { $ce = [Text.Encoding]::GetEncoding($cp, (New-Object Text.EncoderExceptionFallback), (New-Object Text.DecoderExceptionFallback)); $encs += , $ce.GetBytes($v) } catch { }
    $leak = $false
    foreach ($bytes in $encs) { if ($bytes.Length -ge 4 -and $txt.Contains($L1.GetString($bytes))) { $leak = $true } }
    if ($txt.Contains("[REDACTED:$k]")) { $marked += $k }
    Check "cp$cp $k not leaked" (-not $leak)
  }
  "cp$cp redacted: $($marked -join ',')"
}
# UTF-16LE child (whole value, plus byte-at-a-time)
$kid = @'
$v = $env:RND1
$b = [Text.Encoding]::Unicode.GetBytes("utf16 out: $v`r`n"); $o = [Console]::OpenStandardOutput(); $o.Write($b, 0, $b.Length); $o.Flush()
$b = [Text.Encoding]::Unicode.GetBytes($v); foreach ($i in 0..($b.Length - 1)) { $o.WriteByte($b[$i]); $o.Flush() }
'@
Set-Content "$QA\u16.ps1" $kid
$o = "$QA\u16.out"
cmd /c "`"$QAEXE`" run --tag cp -- powershell -NoProfile -ExecutionPolicy Bypass -File `"$QA\u16.ps1`" > `"$o`" 2>nul"
$bytes = [IO.File]::ReadAllBytes($o)
$hex = [BitConverter]::ToString($bytes); $needle = [BitConverter]::ToString([Text.Encoding]::Unicode.GetBytes($secs['RND1']))
Check 'utf16le child: value absent' (-not $hex.Contains($needle))
Check 'utf16le child: marker present' ($L1.GetString($bytes).Contains('[REDACTED:RND1]'))
# child using console encoding via PowerShell 5.1 pipeline
$o5 = (& $QAEXE run --tag cp -- powershell -NoProfile -Command '$env:RND1; $env:RND2; $env:GREEK437; $env:CJK' 2>$null | Out-String)
Check 'ps5 child (console encoding): none leaked' (-not ($names | ? { $o5.Contains($secs[$_]) }))
"failures=$fail"

