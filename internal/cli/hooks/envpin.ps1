# ep shell hook (PowerShell) - defines the `ep` function.
# Add to $PROFILE:   Invoke-Expression (& ep shell init powershell | Out-String)
#
# `ep load`, `unload`, `security` and `secret load|unload` run the real program with
# $env:ENVPIN_HOOK set for that one call. The program prints PowerShell code on stdout; it is
# captured in memory (never a temp file) and evaluated only when the program exits 0.
# Every other command goes straight to the program.
# Works in Windows PowerShell 5.1 and PowerShell 7+.
#
# Known limit: $? is True after every call through this function, also when the program failed,
# so `ep load && next` does not stop in PowerShell 7. Test $LASTEXITCODE instead (it holds
# the program's exit code): `ep load; if ($LASTEXITCODE -eq 0) { ... }`.
# Why: PowerShell only sets $? to False for a function through $PSCmdlet.WriteError, and that needs
# an advanced function. Its parameter binder cannot pass envpin's own arguments through
# unchanged (-w is ambiguous with -WarningAction, and "--" is swallowed, which would break
# `ep run -- <command>`). A simple function that must pass every argument through can only
# report failure through $LASTEXITCODE.

function ep {
    $exe = Get-Command -Name ep -CommandType Application -ErrorAction SilentlyContinue | Select-Object -First 1
    if (-not $exe) {
        [Console]::Error.WriteLine('envpin: the envpin program was not found on PATH')
        $global:LASTEXITCODE = 127
        return
    }

    # Find the command word, skipping the global flags (--json, --verbose, -w X, --workspace X).
    $cmd = ''
    $sub = ''
    $n = 0
    $skip = $false
    foreach ($a in $args) {
        $s = [string]$a
        if ($skip) { $skip = $false; continue }
        if ($s -ceq '--') { break }
        if ($s -ceq '-h' -or $s -ceq '--help') { $cmd = ''; $sub = ''; break }
        if ($s -ceq '-w' -or $s -ceq '--workspace') { $skip = $true; continue }
        if ($s.StartsWith('-')) { continue }
        $n++
        if ($n -eq 1) { $cmd = $s } elseif ($n -eq 2) { $sub = $s }
    }

    $hooked = $false
    if ($cmd -ceq 'load' -or $cmd -ceq 'unload' -or $cmd -ceq 'security') { $hooked = $true }
    elseif (($cmd -ceq 'secret' -or $cmd -ceq 'secrets') -and ($sub -ceq 'load' -or $sub -ceq 'unload')) { $hooked = $true }

    if (-not $hooked) {
        if ($MyInvocation.ExpectingInput) { $input | & $exe.Source @args } else { & $exe.Source @args }
        return
    }

    $prev = $env:ENVPIN_HOOK
    $env:ENVPIN_HOOK = 'powershell'
    $out = $null
    $rc = 1
    try {
        if ($MyInvocation.ExpectingInput) { $out = $input | & $exe.Source @args } else { $out = & $exe.Source @args }
        $rc = $LASTEXITCODE
    }
    finally {
        if ($null -eq $prev) { Remove-Item -LiteralPath Env:ENVPIN_HOOK -ErrorAction SilentlyContinue } else { $env:ENVPIN_HOOK = $prev }
    }
    if ($rc -eq 0 -and $out) {
        Invoke-Expression ($out | Out-String)
    }
    $global:LASTEXITCODE = $rc
}
