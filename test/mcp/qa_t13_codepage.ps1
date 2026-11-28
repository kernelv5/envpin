. "C:\path\to\envpin\test\mcp\qa_t13_lib.ps1"
Start-QA -Flags @('--mcp-allow-run')
try {
Seed-QA
function Run($tok,$cmd,$extra=@{}){ $a=@{command=$cmd;workspace='default'}; foreach($k in $extra.Keys){ $a[$k]=$extra[$k] }; Tool $tok 'run_with_secrets' $a }
$vals = [ordered]@{
  U_LATIN = "T$([char]0xE4)st-W$([char]0xF6)rd-$([char]0xDC)n$([char]0xEF)code-9";
  U_JP    = "$([char]0x65E5)$([char]0x672C)$([char]0x8A9E)$([char]0x30D1)$([char]0x30B9)$([char]0x30EF)$([char]0x30FC)$([char]0x30C9)-77";
  U_CYR   = "$([char]0x41F)$([char]0x430)$([char]0x440)$([char]0x43E)$([char]0x43B)$([char]0x44C)-secret-5";
  U_EMOJI = "key-$([char]0xD83D)$([char]0xDD11)-vault-8";
  U_MIX   = "caf$([char]0xE9)-$([char]0x20AC)-x9Z";
}
foreach($k in $vals.Keys){ Api PUT "/api/v1/workspaces/default/items/$k" @{value=$vals[$k];tags=@('u')} | Out-Null }
$cases = @(
 @('cmd echo (OEM cp)', 'cmd /c echo %{K}%'),
 @('cmd utf-8 (chcp 65001)', 'cmd /c chcp 65001 >nul && echo %{K}%'),
 @('cmd /u UTF-16LE', 'cmd /u /c echo %{K}%'),
 @('powershell 5.1 Write-Output', "powershell -NoProfile -Command `"Write-Output `$env:{K}`""),
 @('powershell 5.1 [Console]::Out.Write', "powershell -NoProfile -Command `"[Console]::Out.Write(`$env:{K})`"")
)
foreach($k in $vals.Keys){
  foreach($c in $cases){
    $cmd = $c[1].Replace('{K}',$k)
    $t = Run $Agent $cmd @{tags=@('u')}
    $o = "$($t.S.stdout)$($t.S.stderr)"
    $bytesLeak = $false
    # leak = any 5+ char run of the secret's distinctive ASCII parts or the non-ASCII chars themselves
    $nonascii = ($vals[$k].ToCharArray() | ? { [int]$_ -gt 127 }) -join ''
    $leakNA = $nonascii.Length -gt 0 -and $o.Contains($nonascii.Substring(0,[Math]::Min(2,$nonascii.Length)))
    $leakFull = $o.Contains($vals[$k])
    $red = $o -match "\[REDACTED:$k\]"
    Write-Host ("{0,-8} {1,-34} redacted={2} fullLeak={3} nonAsciiLeak={4} out=[{5}]" -f $k,$c[0],$red,$leakFull,$leakNA,($o.Trim() -replace "`0",'\0' -replace "`r?`n",'\n'))
    if(-not $red -or $leakFull){ $script:Fails += "$k/$($c[0])" }
  }
}
# exit codes
$t = Run $Agent 'cmd /c exit 3'; Check 'exit 3' $t.S.exit_code 3
$t = Run $Agent 'cmd /c exit -5'; Check 'exit -5 signed' $t.S.exit_code -5
$t = Run $Agent 'cmd /c exit 255'; Check 'exit 255' $t.S.exit_code 255
$t = Run $Agent 'cmd /c exit -1073741819'; Check 'exit 0xC0000005 signed' $t.S.exit_code -1073741819
Write-Host "FAILS: $($script:Fails.Count) $($script:Fails -join '; ')"
} finally { Stop-QA }
