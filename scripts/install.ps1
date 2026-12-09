# envpin installer for Windows (Windows PowerShell 5.1 or PowerShell 7).
#
#   irm https://raw.githubusercontent.com/kernelv5/envpin/main/scripts/install.ps1 | iex
#
# Environment variables (all optional):
#   ENVPIN_VERSION        release to install, e.g. 1.0.0 or v1.0.0 (default: latest)
#   ENVPIN_INSTALL_DIR    install folder (default: %LOCALAPPDATA%\Programs\envpin)
#   ENVPIN_NO_PATH_UPDATE set to 1 to leave the user PATH unchanged
#   ENVPIN_NO_SERVER_RESTART  set to 1 to leave an installed, running server alone
#                          (by default it is stopped for the upgrade and started again)
#
# Test-only overrides (used by scripts/test-install.ps1 and test/install):
#   ENVPIN_DOWNLOAD_BASE  download base URL; files are fetched from <base>/<tag>/<file>
#                          (default: https://github.com/kernelv5/envpin/releases/download)
#   ENVPIN_API_URL        URL that returns the latest release JSON (default: GitHub API)
#
# The zip is checked against the release SHA-256 checksums before anything is
# extracted. If cosign is on PATH, the checksums file is verified with cosign first.
# Extraction goes to a fresh temp folder; only ep.exe is copied into the install
# folder. Any failure throws, nothing is installed, and the temp folder is removed.

function Install-EnvPin {
    $ErrorActionPreference = 'Stop'
    $ProgressPreference = 'SilentlyContinue'
    [Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12

    function Get-Remote([string]$Uri, [string]$Dest) {
        try {
            Invoke-WebRequest -UseBasicParsing -Uri $Uri -OutFile $Dest | Out-Null
        }
        catch {
            throw "Download failed: $Uri ($($_.Exception.Message))"
        }
    }

    # True when $PathValue (a ;-separated PATH string, possibly with %VARS%) already has $Dir.
    function Test-PathEntry([string]$PathValue, [string]$Dir) {
        $want = $Dir.TrimEnd('\')
        foreach ($entry in @($PathValue -split ';')) {
            if (-not $entry) { continue }
            $expanded = [Environment]::ExpandEnvironmentVariables($entry).TrimEnd('\')
            if ($expanded -ieq $want) { return $true }
        }
        return $false
    }

    # ---- platform
    $arch = $env:PROCESSOR_ARCHITECTURE
    if ($env:PROCESSOR_ARCHITEW6432) { $arch = $env:PROCESSOR_ARCHITEW6432 }
    switch ($arch) {
        'AMD64' { $goArch = 'amd64' }
        'ARM64' { throw 'Windows ARM64 is not yet supported. envpin publishes windows/amd64 builds only.' }
        default { throw "Unsupported Windows architecture: $arch. envpin publishes windows/amd64 builds only." }
    }

    # ---- install folder, always absolute
    $dir = $env:ENVPIN_INSTALL_DIR
    if (-not $dir) { $dir = Join-Path $env:LOCALAPPDATA 'Programs\envpin' }
    $dir = $ExecutionContext.SessionState.Path.GetUnresolvedProviderPathFromPSPath($dir)
    $dir = [IO.Path]::GetFullPath($dir).TrimEnd('\')

    # ---- version
    $apiUrl = 'https://api.github.com/repos/kernelv5/envpin/releases/latest'
    if ($env:ENVPIN_API_URL) { $apiUrl = $env:ENVPIN_API_URL }
    if ($env:ENVPIN_VERSION) {
        $requested = $env:ENVPIN_VERSION.Trim()
    }
    else {
        Write-Host 'Looking up the latest envpin release...'
        $release = Invoke-RestMethod -UseBasicParsing -Uri $apiUrl -Headers @{ 'User-Agent' = 'envpin-install' }
        $requested = [string]$release.tag_name
        if (-not $requested) { throw "Could not read tag_name from $apiUrl" }
    }
    if ($requested.StartsWith('v')) { $tag = $requested } else { $tag = 'v' + $requested }
    $version = $tag.Substring(1)
    if ($version -notmatch '^[0-9A-Za-z.+-]+$') { throw "Invalid version: $requested" }

    # ---- download locations
    $base = 'https://github.com/kernelv5/envpin/releases/download'
    if ($env:ENVPIN_DOWNLOAD_BASE) { $base = $env:ENVPIN_DOWNLOAD_BASE }
    $base = $base.TrimEnd('/') + '/' + $tag
    $archiveName = "envpin_${version}_windows_${goArch}.zip"
    $checksumsName = "envpin_${version}_checksums.txt"

    $tmp = $null
    try {
        $tmp = Join-Path ([IO.Path]::GetTempPath()) ('envpin-install-' + [Guid]::NewGuid().ToString('N'))
        New-Item -ItemType Directory -Path $tmp -Force | Out-Null
        $archive = Join-Path $tmp $archiveName
        $checksums = Join-Path $tmp $checksumsName

        Write-Host "Downloading envpin $tag for windows/$goArch..."
        Get-Remote "$base/$archiveName" $archive
        Get-Remote "$base/$checksumsName" $checksums

        # ---- optional cosign check of the checksums file
        $cosign = Get-Command cosign -ErrorAction SilentlyContinue
        if ($cosign) {
            Write-Host 'Verifying the checksums file signature with cosign...'
            $sig = Join-Path $tmp "$checksumsName.sig"
            $pem = Join-Path $tmp "$checksumsName.pem"
            Get-Remote "$base/$checksumsName.sig" $sig
            Get-Remote "$base/$checksumsName.pem" $pem
            # cosign's own output (including deprecation notes from newer versions) is shown
            # only when the check fails. 'Continue' keeps Windows PowerShell 5.1 from turning
            # cosign's stderr lines into a terminating error.
            $prevEap = $ErrorActionPreference; $ErrorActionPreference = 'Continue'
            $cosignOut = & $cosign.Source verify-blob `
                --certificate $pem `
                --signature $sig `
                --certificate-identity-regexp '^https://github.com/kernelv5/envpin/\.github/workflows/.+@refs/tags/v.+$' `
                --certificate-oidc-issuer 'https://token.actions.githubusercontent.com' `
                $checksums 2>&1
            $cosignRc = $LASTEXITCODE; $ErrorActionPreference = $prevEap
            if ($cosignRc -ne 0) {
                $cosignOut | ForEach-Object { Write-Host "$_" }
                throw "cosign signature check failed for $checksumsName; nothing was installed."
            }
            Write-Host 'Signature OK (cosign).'
        }
        else {
            Write-Host 'Note: cosign not found, skipping the signature check. The SHA-256 check still runs.'
        }

        # ---- SHA-256 check (always, before extraction)
        $expected = $null
        foreach ($line in Get-Content -LiteralPath $checksums) {
            if ($line -match '^\s*(\S+)\s+\*?(\S+)\s*$' -and $Matches[2] -eq $archiveName) {
                $expected = $Matches[1].ToLowerInvariant()
                break
            }
        }
        if (-not $expected) { throw "No checksum for $archiveName in $checksumsName; nothing was installed." }
        if ($expected -notmatch '^[0-9a-f]{64}$') { throw "Malformed checksum for $archiveName in $checksumsName; nothing was installed." }
        $actual = (Get-FileHash -LiteralPath $archive -Algorithm SHA256).Hash.ToLowerInvariant()
        if ($actual -ne $expected) {
            throw "SHA-256 mismatch for $archiveName (expected $expected, got $actual). The download may be corrupt or tampered with. Nothing was installed."
        }
        Write-Host 'SHA-256 checksum OK.'

        # ---- extract into a fresh folder; any archive error stops the install
        $extract = Join-Path $tmp 'extract'
        New-Item -ItemType Directory -Path $extract | Out-Null
        try {
            Expand-Archive -LiteralPath $archive -DestinationPath $extract -Force -ErrorAction Stop | Out-Null
        }
        catch {
            throw "could not extract ${archiveName}: $($_.Exception.Message); nothing was installed."
        }
        $exe = Join-Path $extract 'ep.exe'
        if (-not (Test-Path -LiteralPath $exe -PathType Leaf)) {
            throw "$archiveName does not contain ep.exe; nothing was installed."
        }

        # ---- install (only ep.exe is copied)
        New-Item -ItemType Directory -Path $dir -Force | Out-Null
        $dest = Join-Path $dir 'ep.exe'
        # An installed server runs from this ep.exe and keeps it in use: stop it for the
        # replace and start it again afterwards.
        $restart = $false
        if ((Test-Path -LiteralPath $dest -PathType Leaf) -and $env:ENVPIN_NO_SERVER_RESTART -ne '1') {
            try {
                $state = ($null | & $dest server status 2>$null | Out-String)
                if ($state -match 'Server:\s+running' -and $state -match 'Auto-start:\s+yes') {
                    Write-Host 'Stopping the envpin server for the upgrade...'
                    $null | & $dest server stop *> $null
                    if ($LASTEXITCODE -eq 0) { $restart = $true }
                }
            }
            catch { $restart = $false }
        }
        try {
            Copy-Item -LiteralPath $exe -Destination $dest -Force -ErrorAction Stop
        }
        catch {
            throw "Could not replace $dest. Stop the envpin server (ep server stop, or Ctrl+C in its window) and run the installer again. ($($_.Exception.Message))"
        }
        if ($restart) {
            Write-Host 'Starting the envpin server again...'
            $null | & $dest server start
            if ($LASTEXITCODE -ne 0) { Write-Warning 'Could not start the server again. Run: ep server start' }
        }
        Write-Host ''
        Write-Host "envpin $tag installed to $dest"

        # ---- PATH (user scope, no admin needed)
        if ($env:ENVPIN_NO_PATH_UPDATE -eq '1') {
            Write-Host 'PATH not changed (ENVPIN_NO_PATH_UPDATE=1).'
        }
        else {
            $key = [Microsoft.Win32.Registry]::CurrentUser.OpenSubKey('Environment', $true)
            try {
                $current = [string]$key.GetValue('Path', '', [Microsoft.Win32.RegistryValueOptions]::DoNotExpandEnvironmentNames)
                if (Test-PathEntry $current $dir) {
                    Write-Host "$dir is already on your user PATH."
                }
                else {
                    if ($current) { $updated = $current.TrimEnd(';') + ';' + $dir } else { $updated = $dir }
                    $key.SetValue('Path', $updated, [Microsoft.Win32.RegistryValueKind]::ExpandString)
                    Write-Host "Added $dir to your user PATH. Open a new PowerShell window to use it."
                }
            }
            finally {
                $key.Close()
            }
            # Make it work in this session too.
            if (-not (Test-PathEntry $env:Path $dir)) { $env:Path = $env:Path.TrimEnd(';') + ';' + $dir }
        }

        # ---- Other copies of ep that a new window would find (machine PATH, user PATH, this session)
        $searchPath = @([Environment]::GetEnvironmentVariable('Path', 'Machine'), [Environment]::GetEnvironmentVariable('Path', 'User'), $env:Path) -join ';'
        $others = @()
        foreach ($p in ($searchPath -split ';')) {
            if (-not $p) { continue }
            $p = [Environment]::ExpandEnvironmentVariables($p.Trim().Trim('"'))
            foreach ($name in 'ep.exe', 'ep.cmd', 'ep.bat') {
                $f = Join-Path $p $name
                $isNew = $false
                try { $isNew = [IO.Path]::GetFullPath($f) -ieq [IO.Path]::GetFullPath($dest) } catch {}
                if (-not $isNew -and (Test-Path -LiteralPath $f -PathType Leaf) -and ($others -notcontains $f)) { $others += $f }
            }
        }
        if ($others.Count -gt 0) {
            Write-Host ''
            Write-Host 'IMPORTANT: another copy of ep is on your PATH:' -ForegroundColor Yellow
            foreach ($o in $others) { Write-Host "  $o" }
            Write-Host 'It can run instead of the copy just installed. Delete it, for example:'
            foreach ($o in $others) { Write-Host "  Remove-Item -LiteralPath '$o'" }
            Write-Host "Check afterwards in a new window: Get-Command ep -All   (should list only $dest)"
        }

        Write-Host @"

Get started
===========
Open a NEW PowerShell window first, so that "ep" is found.

Step 1. Install and start the server

    ep server install

  It starts the server in the background and sets it to start when you sign in.
  It prints your admin token (epk_...) and the web UI password: copy the token.

Step 2. Connect and log in

    ep configure      # press Enter for host and port, then paste the admin token
    ep ping           # prints "status: ok" when everything works

Step 3. Store your first secret

    ep secret set DB_PASSWORD my-value --tag backend
    ep show

  Already have a .env file (lines like API_KEY=value)? Import it all at once:
    ep import .env --tag backend

Step 4. Turn on "ep load" for PowerShell  (once)

  Paste these two lines. They create your PowerShell profile if it is missing
  and add the ep line only if it is not there yet:

    if (-not (Test-Path `$PROFILE)) { New-Item -ItemType File -Path `$PROFILE -Force | Out-Null }
    if (-not (Select-String -Path `$PROFILE -Pattern 'ep shell init' -Quiet)) { Add-Content -Path `$PROFILE -Value 'Invoke-Expression (& ep shell init powershell | Out-String)' }

  Close the window and open a new one. If the new window shows
  "running scripts is disabled on this system", run this once, answer Y,
  and open a new window again:
    Set-ExecutionPolicy -Scope CurrentUser RemoteSigned

  Then this puts the secret into your current shell:
    ep load --tag backend      # prints: Loaded 1 secret from workspace "default".

  Windows PowerShell 5.1 and PowerShell 7 each have their own profile.
  If you use both, do step 4 in each.

Good to know
  - Web UI:  http://127.0.0.1:7700  (user "admin" and the web password from step 1)
  - Check the server:            ep server status
  - Upgrade later:               ep upgrade
  - Lost the token or password:  ep server reset-admin
  - Guide:   https://github.com/kernelv5/envpin/blob/main/docs/install.md
"@
    }
    finally {
        if ($tmp -and (Test-Path -LiteralPath $tmp)) {
            try {
                Remove-Item -LiteralPath $tmp -Recurse -Force -ErrorAction Stop
            }
            catch {
                Write-Warning "Could not remove the temp folder $tmp ($($_.Exception.Message)). You can delete it by hand."
            }
        }
    }
}

Install-EnvPin
