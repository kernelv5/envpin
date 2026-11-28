# fb: docs/install.md "Manual install" Windows block against a LOCAL fake release (Invoke-WebRequest replaced by Copy-Item: pwsh has no file:// support).
# LOCALAPPDATA points into the temp root. Real downloads NOT RUN. usage: pwsh -NoProfile -File fb-win-manual.ps1 -Exe <ep.exe> -Root <temp root>
param([Parameter(Mandatory)][string]$Exe, [Parameter(Mandatory)][string]$Root)
$Root = [IO.Path]::GetFullPath($Root)
if (-not $Root.StartsWith([IO.Path]::GetFullPath($env:TEMP) + '\fb-')) { throw 'bad root' }
$rel = Join-Path $Root 'win-rel'; $w = Join-Path $Root 'win-dl'; $pack = Join-Path $Root 'win-pack'
New-Item -ItemType Directory -Force $rel, $w, $pack | Out-Null
$env:LOCALAPPDATA = Join-Path $Root 'win-localappdata'; New-Item -ItemType Directory -Force $env:LOCALAPPDATA | Out-Null
Copy-Item $Exe (Join-Path $pack 'ep.exe'); 'lic' | Set-Content (Join-Path $pack 'LICENSE'); 'rd' | Set-Content (Join-Path $pack 'README.md')
$v = '1.0.0'
$zip = "envpin_${v}_windows_amd64.zip"
Compress-Archive -Path (Join-Path $pack '*') -DestinationPath (Join-Path $rel $zip) -Force
$h = (Get-FileHash -Algorithm SHA256 -LiteralPath (Join-Path $rel $zip)).Hash.ToLower()
"$h  $zip" | Set-Content (Join-Path $rel "envpin_${v}_checksums.txt") -Encoding ascii
Add-Content (Join-Path $rel "envpin_${v}_checksums.txt") ("0" * 64 + "  envpin_${v}_linux_amd64.tar.gz") -Encoding ascii
Set-Location $w
# --- doc block (download lines swapped for Copy-Item) ---
Copy-Item (Join-Path $rel $zip) $zip
Copy-Item (Join-Path $rel "envpin_${v}_checksums.txt") "envpin_${v}_checksums.txt"
$line = Select-String -Path "envpin_${v}_checksums.txt" -Pattern ([regex]::Escape($zip) + '$') | Select-Object -First 1
$want = ($line.Line -split '\s+')[0].ToLowerInvariant()
$got = (Get-FileHash -Algorithm SHA256 -LiteralPath $zip).Hash.ToLowerInvariant()
if ($got -ne $want) { throw "SHA-256 mismatch for $zip. Do not use this file." }
"Checksum OK"
$dir = Join-Path $env:LOCALAPPDATA 'Programs\envpin'
New-Item -ItemType Directory -Path $dir -Force | Out-Null
Expand-Archive -LiteralPath $zip -DestinationPath $dir -Force
# --- end doc block ---
"installed: " + ((Get-ChildItem $dir | ForEach-Object Name) -join ', ')
& (Join-Path $dir 'ep.exe') --help | Select-Object -First 2
"--- tamper: the doc block must throw"
Add-Content $zip 'x'
try {
    $got = (Get-FileHash -Algorithm SHA256 -LiteralPath $zip).Hash.ToLowerInvariant()
    if ($got -ne $want) { throw "SHA-256 mismatch for $zip. Do not use this file." }
    'NOT DETECTED'
} catch { "detected: $($_.Exception.Message)" }
