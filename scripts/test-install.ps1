# End-to-end tests for scripts/install.ps1 against a fake local release.
#
# It builds envpin for windows/amd64, packs the zip with the real release name,
# writes the checksums file, serves it over HTTP on 127.0.0.1 (python -m http.server)
# and runs install.ps1 in fresh powershell.exe processes, the way `irm | iex` would.
# Installs go to temp folders and the user PATH is not touched, unless you pass
# -IncludePathTest. That test backs up the user PATH value and restores it afterwards.
#
# Needs: go, python (3), Windows PowerShell 5.1 (powershell.exe).
# Usage: powershell -NoProfile -ExecutionPolicy Bypass -File scripts\test-install.ps1

param(
    [switch]$IncludePathTest
)

$ErrorActionPreference = 'Stop'
$here = Split-Path -Parent $MyInvocation.MyCommand.Path
$repo = Split-Path -Parent $here
$installPs1 = Join-Path $here 'install.ps1'
$version = '9.9.9-test'
$tag = 'v' + $version
$port = 18778
$work = Join-Path ([IO.Path]::GetTempPath()) ('envpin-ps-test-' + [Guid]::NewGuid().ToString('N'))
$www = Join-Path $work 'www'
$rel = Join-Path $www ('download\' + $tag)
$archiveName = "envpin_${version}_windows_amd64.zip"
$checksumsName = "envpin_${version}_checksums.txt"
$script:pass = 0
$script:fail = 0
$server = $null

function Check([string]$name, [bool]$cond, [string]$detail = '') {
    if ($cond) {
        $script:pass++
        Write-Host "ok   - $name"
    }
    else {
        $script:fail++
        Write-Host "FAIL - $name"
        if ($detail) { Write-Host "       $detail" }
    }
}

# Run install.ps1 in a fresh powershell.exe, with the given environment variables.
function Invoke-Installer([hashtable]$EnvVars) {
    $saved = @{}
    foreach ($k in $EnvVars.Keys) {
        $saved[$k] = [Environment]::GetEnvironmentVariable($k)
        [Environment]::SetEnvironmentVariable($k, [string]$EnvVars[$k])
    }
    try {
        $cmd = "Get-Content -Raw -LiteralPath '$installPs1' | Invoke-Expression"
        # Native stderr must not become a terminating error here; the exit code is what counts.
        $ErrorActionPreference = 'Continue'
        $out = & powershell.exe -NoProfile -ExecutionPolicy Bypass -Command $cmd 2>&1 | Out-String
        return @{ Code = $LASTEXITCODE; Output = $out }
    }
    finally {
        foreach ($k in $EnvVars.Keys) {
            [Environment]::SetEnvironmentVariable($k, $saved[$k])
        }
    }
}

# Environment for a normal run: local release, no PATH change.
function Base-Env([string]$installDir) {
    return @{
        ENVPIN_DOWNLOAD_BASE  = "http://127.0.0.1:$port/download"
        ENVPIN_API_URL        = "http://127.0.0.1:$port/api/latest.json"
        ENVPIN_INSTALL_DIR    = $installDir
        ENVPIN_NO_PATH_UPDATE = '1'
        ENVPIN_NO_SERVER_RESTART = '1'
        ENVPIN_VERSION        = $tag
    }
}

function Write-Latest([string]$tagValue) {
    $json = '{ "url": "http://127.0.0.1/x", "tag_name": "' + $tagValue + '", "name": "fake" }'
    Set-Content -LiteralPath (Join-Path $www 'api\latest.json') -Value $json -Encoding ASCII
}

function Write-Checksums([string[]]$lines) {
    Set-Content -LiteralPath (Join-Path $rel $checksumsName) -Value $lines -Encoding ASCII
}

try {
    New-Item -ItemType Directory -Path $rel, (Join-Path $www 'api'), $work -Force | Out-Null

    # ---- build the fake release
    Write-Host "Building fake release $tag..."
    $stage = Join-Path $work 'stage'
    New-Item -ItemType Directory -Path $stage -Force | Out-Null
    $exe = Join-Path $stage 'ep.exe'
    $savedEnv = @{ CGO_ENABLED = $env:CGO_ENABLED; GOOS = $env:GOOS; GOARCH = $env:GOARCH; GOFLAGS = $env:GOFLAGS }
    try {
        $env:CGO_ENABLED = '0'; $env:GOOS = 'windows'; $env:GOARCH = 'amd64'; $env:GOFLAGS = '-buildvcs=false'
        Push-Location $repo
        try {
            & go build -trimpath -ldflags '-s -w' -o $exe ./cmd/ep
            if ($LASTEXITCODE -ne 0) { throw 'go build failed' }
        }
        finally { Pop-Location }
    }
    finally {
        foreach ($k in $savedEnv.Keys) { [Environment]::SetEnvironmentVariable($k, $savedEnv[$k]) }
    }
    Set-Content -LiteralPath (Join-Path $stage 'LICENSE') -Value 'test license (fake release)' -Encoding ASCII
    Set-Content -LiteralPath (Join-Path $stage 'README.md') -Value '# envpin fake release' -Encoding ASCII

    $archive = Join-Path $rel $archiveName
    Compress-Archive -LiteralPath $exe, (Join-Path $stage 'LICENSE'), (Join-Path $stage 'README.md') -DestinationPath $archive
    $hash = (Get-FileHash -LiteralPath $archive -Algorithm SHA256).Hash.ToLowerInvariant()
    Write-Checksums @("$hash  $archiveName")

    $origArchive = Join-Path $work 'archive.orig'
    $origChecksums = Join-Path $work 'checksums.orig'
    Copy-Item -LiteralPath $archive -Destination $origArchive
    Copy-Item -LiteralPath (Join-Path $rel $checksumsName) -Destination $origChecksums
    Write-Latest $tag

    # ---- start the HTTP server
    $server = Start-Process -FilePath 'python' -ArgumentList @('-m', 'http.server', "$port", '--bind', '127.0.0.1', '--directory', $www) -WindowStyle Hidden -PassThru
    $ready = $false
    for ($i = 0; $i -lt 30 -and -not $ready; $i++) {
        try {
            Invoke-WebRequest -UseBasicParsing -Uri "http://127.0.0.1:$port/download/$tag/$checksumsName" -OutFile (Join-Path $work 'probe') | Out-Null
            $ready = $true
        }
        catch { Start-Sleep -Seconds 1 }
    }
    if (-not $ready) { throw "test HTTP server did not start on port $port" }

    Write-Host 'Running tests...'

    # 1. Happy path with an explicit version; the installed exe runs.
    $d1 = Join-Path $work 'with space\bin'
    $r = Invoke-Installer (Base-Env $d1)
    Check 'install with ENVPIN_VERSION (dir with a space)' ($r.Code -eq 0) $r.Output
    $dest1 = Join-Path $d1 'ep.exe'
    Check 'ep.exe installed' (Test-Path -LiteralPath $dest1) $r.Output
    Check 'output reports SHA-256 OK' ($r.Output -match 'SHA-256 checksum OK')
    if (Test-Path -LiteralPath $dest1) {
        $help = & $dest1 --help 2>&1 | Out-String
        Check 'installed ep.exe runs' ($LASTEXITCODE -eq 0 -and $help -match 'ep') $help
        $h1 = (Get-FileHash -LiteralPath $dest1 -Algorithm SHA256).Hash
        $h0 = (Get-FileHash -LiteralPath $exe -Algorithm SHA256).Hash
        Check 'installed binary is the release binary' ($h1 -eq $h0)
    }
    Check 'no temp leftovers in the install dir' (@(Get-ChildItem -LiteralPath $d1 -Force).Count -eq 1)

    # 2. Version without the v prefix.
    $d2 = Join-Path $work 't2\bin'
    $env2 = Base-Env $d2
    $env2['ENVPIN_VERSION'] = $version
    $r = Invoke-Installer $env2
    Check 'ENVPIN_VERSION without v prefix' ($r.Code -eq 0 -and (Test-Path -LiteralPath (Join-Path $d2 'ep.exe'))) $r.Output

    # 3. Latest release from the API.
    $d3 = Join-Path $work 't3\bin'
    $env3 = Base-Env $d3
    $env3.Remove('ENVPIN_VERSION')
    $r = Invoke-Installer $env3
    Check 'latest release from the API (tag_name parsed)' ($r.Code -eq 0 -and $r.Output -match "installed to") $r.Output

    Write-Latest ''
    $d4 = Join-Path $work 't4\bin'
    $env4 = Base-Env $d4
    $env4.Remove('ENVPIN_VERSION')
    $r = Invoke-Installer $env4
    Check 'API without tag_name fails loudly' ($r.Code -ne 0 -and $r.Output -match 'Could not read tag_name') $r.Output
    Write-Latest $tag

    # 4. Errors before any download.
    $r = Invoke-Installer (@{ ENVPIN_VERSION = '../evil'; ENVPIN_INSTALL_DIR = (Join-Path $work 't5') })
    Check 'bad version string rejected' ($r.Code -ne 0 -and $r.Output -match 'Invalid version') $r.Output

    $r = Invoke-Installer (@{ PROCESSOR_ARCHITECTURE = 'ARM64'; ENVPIN_VERSION = $tag; ENVPIN_INSTALL_DIR = (Join-Path $work 't6') })
    Check 'ARM64 gives a clear not-yet-supported error' ($r.Code -ne 0 -and $r.Output -match 'not yet supported') $r.Output

    $r = Invoke-Installer (@{ ENVPIN_VERSION = '9.9.0-none'; ENVPIN_DOWNLOAD_BASE = "http://127.0.0.1:$port/download"; ENVPIN_INSTALL_DIR = (Join-Path $work 't7') })
    Check 'unknown version fails (404)' ($r.Code -ne 0 -and $r.Output -match 'Download failed') $r.Output

    # 5. Corrupted archive: checksum fails, nothing installed.
    $d8 = Join-Path $work 't8\bin'
    $t8 = Join-Path $work 't8\tmp'
    New-Item -ItemType Directory -Path $t8 -Force | Out-Null
    Add-Content -LiteralPath $archive -Value 'X' -Encoding ASCII
    $env8 = Base-Env $d8
    $env8['TEMP'] = $t8
    $env8['TMP'] = $t8
    $r = Invoke-Installer $env8
    Check 'corrupted archive fails the SHA-256 check' ($r.Code -ne 0 -and $r.Output -match 'SHA-256 mismatch') $r.Output
    Check 'corrupted archive: nothing installed' (-not (Test-Path -LiteralPath (Join-Path $d8 'ep.exe')))
    Check 'corrupted archive: temp folder removed' (@(Get-ChildItem -LiteralPath $t8 -Force).Count -eq 0)
    Copy-Item -LiteralPath $origArchive -Destination $archive -Force

    # 5b. Relative install dir is resolved to an absolute path.
    $cwd = Join-Path $work 'cwd'
    New-Item -ItemType Directory -Path $cwd -Force | Out-Null
    $envRel = Base-Env 'relbin\x'
    Push-Location $cwd
    try { $r = Invoke-Installer $envRel } finally { Pop-Location }
    Check 'relative ENVPIN_INSTALL_DIR installs under the working dir' ($r.Code -eq 0 -and (Test-Path -LiteralPath (Join-Path $cwd 'relbin\x\ep.exe'))) $r.Output

    # 6. Checksums file without an entry, and a malformed one.
    Write-Checksums @("$('0' * 64)  envpin_${version}_linux_amd64.tar.gz")
    $d9 = Join-Path $work 't9\bin'
    $r = Invoke-Installer (Base-Env $d9)
    Check 'missing checksum entry fails' ($r.Code -ne 0 -and $r.Output -match 'No checksum for') $r.Output
    Check 'missing checksum: nothing installed' (-not (Test-Path -LiteralPath (Join-Path $d9 'ep.exe')))

    Write-Checksums @("zzz  $archiveName")
    $r = Invoke-Installer (Base-Env (Join-Path $work 't10\bin'))
    Check 'malformed checksum fails' ($r.Code -ne 0 -and $r.Output -match 'Malformed checksum') $r.Output
    Copy-Item -LiteralPath $origChecksums -Destination (Join-Path $rel $checksumsName) -Force

    # 7. cosign (optional): a cosign.cmd on PATH records its arguments.
    $shim = Join-Path $work 'shim-cosign'
    New-Item -ItemType Directory -Path $shim -Force | Out-Null
    $log = Join-Path $work 'cosign.log'
    Set-Content -LiteralPath (Join-Path $shim 'cosign.cmd') -Encoding ASCII -Value @(
        '@echo off',
        'echo %* >> "%FAKE_COSIGN_LOG%"',
        'if "%FAKE_COSIGN_FAIL%"=="1" exit /b 1',
        'exit /b 0'
    )
    Set-Content -LiteralPath (Join-Path $rel "$checksumsName.sig") -Value 'sig' -Encoding ASCII
    Set-Content -LiteralPath (Join-Path $rel "$checksumsName.pem") -Value 'pem' -Encoding ASCII
    $savedPath = $env:Path
    try {
        $env:Path = "$shim;$env:Path"
        $dc1 = Join-Path $work 't11\bin'
        $envC = Base-Env $dc1
        $envC['FAKE_COSIGN_LOG'] = $log
        $r = Invoke-Installer $envC
        Check 'cosign present and passing: install succeeds' ($r.Code -eq 0 -and (Test-Path -LiteralPath (Join-Path $dc1 'ep.exe'))) $r.Output
        $logText = ''
        if (Test-Path -LiteralPath $log) { $logText = Get-Content -Raw -LiteralPath $log }
        Check 'cosign called with verify-blob and the repo identity regexp' ($logText -match 'verify-blob' -and $logText -match 'kernelv5/envpin/\\\.github/workflows') $logText

        $dc2 = Join-Path $work 't12\bin'
        $envF = Base-Env $dc2
        $envF['FAKE_COSIGN_LOG'] = $log
        $envF['FAKE_COSIGN_FAIL'] = '1'
        $r = Invoke-Installer $envF
        Check 'cosign failing: fails loudly, nothing installed' ($r.Code -ne 0 -and $r.Output -match 'cosign signature check failed' -and -not (Test-Path -LiteralPath (Join-Path $dc2 'ep.exe'))) $r.Output
    }
    finally {
        $env:Path = $savedPath
    }
    Remove-Item -LiteralPath (Join-Path $rel "$checksumsName.sig"), (Join-Path $rel "$checksumsName.pem") -Force

    # 8. Reinstall replaces an existing exe.
    $d13 = Join-Path $work 't13\bin'
    New-Item -ItemType Directory -Path $d13 -Force | Out-Null
    Set-Content -LiteralPath (Join-Path $d13 'ep.exe') -Value 'old' -Encoding ASCII
    $r = Invoke-Installer (Base-Env $d13)
    $exeHash = (Get-FileHash -LiteralPath $exe -Algorithm SHA256).Hash
    Check 'reinstall replaces the existing exe' ($r.Code -eq 0 -and (Get-FileHash -LiteralPath (Join-Path $d13 'ep.exe') -Algorithm SHA256).Hash -eq $exeHash) $r.Output

    # 9. Optional: the real user PATH change, with a backup and restore.
    if ($IncludePathTest) {
        Write-Host 'PATH test: changing the user PATH temporarily (restored afterwards)...'
        $envKey = [Microsoft.Win32.Registry]::CurrentUser.OpenSubKey('Environment', $true)
        $origValue = $envKey.GetValue('Path', $null, [Microsoft.Win32.RegistryValueOptions]::DoNotExpandEnvironmentNames)
        $origKind = $null
        if ($null -ne $origValue) { $origKind = $envKey.GetValueKind('Path') }
        try {
            $dp = Join-Path $work 'pathtest\bin'
            $pathEnv = Base-Env $dp
            $pathEnv['ENVPIN_NO_PATH_UPDATE'] = $null
            $r = Invoke-Installer $pathEnv
            $after = [string]$envKey.GetValue('Path', '', [Microsoft.Win32.RegistryValueOptions]::DoNotExpandEnvironmentNames)
            $count = @($after -split ';' | Where-Object { $_.TrimEnd('\') -ieq $dp.TrimEnd('\') }).Count
            Check 'user PATH gets the install dir' ($r.Code -eq 0 -and $count -eq 1) $r.Output
            $r = Invoke-Installer $pathEnv
            $after2 = [string]$envKey.GetValue('Path', '', [Microsoft.Win32.RegistryValueOptions]::DoNotExpandEnvironmentNames)
            $count2 = @($after2 -split ';' | Where-Object { $_.TrimEnd('\') -ieq $dp.TrimEnd('\') }).Count
            Check 'second install does not duplicate the PATH entry' ($r.Code -eq 0 -and $count2 -eq 1) $r.Output

            # The install dir is already on PATH as "%ENVPIN_TEST_ROOT%\dedupe\bin\" (variable
            # form, trailing slash). The install uses the same folder in upper case: no duplicate.
            $pathMixed = ([string]$origValue).TrimEnd(';')
            if ($pathMixed) { $pathMixed += ';' }
            $pathMixed += '%ENVPIN_TEST_ROOT%\dedupe\bin\'
            $envKey.SetValue('Path', $pathMixed, [Microsoft.Win32.RegistryValueKind]::ExpandString)
            $dedupeDir = (Join-Path $work 'dedupe\bin').ToUpperInvariant() + '\'
            $envDedupe = Base-Env $dedupeDir
            $envDedupe['ENVPIN_NO_PATH_UPDATE'] = ''
            $envDedupe['ENVPIN_TEST_ROOT'] = $work
            $before3 = [string]$envKey.GetValue('Path', '', [Microsoft.Win32.RegistryValueOptions]::DoNotExpandEnvironmentNames)
            $r = Invoke-Installer $envDedupe
            $after3 = [string]$envKey.GetValue('Path', '', [Microsoft.Win32.RegistryValueOptions]::DoNotExpandEnvironmentNames)
            Check 'PATH: variable-form entry matched case-insensitively, no duplicate' ($r.Code -eq 0 -and $after3 -ceq $before3 -and $r.Output -match 'already on your user PATH') $r.Output
        }
        finally {
            if ($null -eq $origValue) {
                $envKey.DeleteValue('Path', $false)
            }
            else {
                $envKey.SetValue('Path', $origValue, $origKind)
            }
            $envKey.Close()
            Write-Host 'User PATH restored.'
        }
    }

    Write-Host ''
    Write-Host "$($script:pass) passed, $($script:fail) failed"
}
finally {
    if ($server) { Stop-Process -Id $server.Id -Force -ErrorAction SilentlyContinue }
    Remove-Item -LiteralPath $work -Recurse -Force -ErrorAction SilentlyContinue
}

if ($script:fail -gt 0) { exit 1 }
