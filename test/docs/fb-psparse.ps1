# fb: parse-only (nothing executed) of every ```powershell fence in the docs, with the PowerShell language parser, plus scripts/install.ps1.
# usage: pwsh -NoProfile -File fb-psparse.ps1 -Repo <repo root>     (also run with powershell.exe for 5.1)
param([Parameter(Mandatory)][string]$Repo)
$n = 0; $bad = 0
foreach ($f in 'docs/install.md', 'docs/cli.md', 'docs/ai-agents.md', 'docs/api.md', 'docs/security.md', 'README.md', 'CONTRIBUTING.md') {
    $txt = Get-Content -Raw -LiteralPath (Join-Path $Repo $f) -Encoding UTF8
    foreach ($m in [regex]::Matches($txt, '(?ms)^([ \t]*)```(powershell|pwsh|ps1)\r?\n(.*?)^\1```')) {
        $n++
        $body = ($m.Groups[3].Value -split "\r?\n" | ForEach-Object { if ($_.StartsWith($m.Groups[1].Value)) { $_.Substring($m.Groups[1].Value.Length) } else { $_ } }) -join "`n"
        $errs = $null; $tok = $null
        [void][System.Management.Automation.Language.Parser]::ParseInput($body, [ref]$tok, [ref]$errs)
        $line = ($txt.Substring(0, $m.Index) -split "`n").Count
        if ($errs.Count) { $bad++; "FAIL ${f}:$line parse error: $($errs[0].Message)" } else { "ok   ${f}:$line" }
    }
}
foreach ($s in 'scripts/install.ps1', 'install-windows.ps1') {
    $p = Join-Path $Repo $s
    if (Test-Path $p) {
        $errs = $null; $tok = $null
        [void][System.Management.Automation.Language.Parser]::ParseFile($p, [ref]$tok, [ref]$errs)
        if ($errs.Count) { $bad++; "FAIL ${s}: $($errs[0].Message)" } else { "ok   $s parses" }
    } else { "INFO $s not present" }
}
"PowerShell $($PSVersionTable.PSVersion): $n powershell fences parsed, $bad parse errors"
