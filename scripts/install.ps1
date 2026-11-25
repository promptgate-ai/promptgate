# Copyright © 2026 Akyros Labs LLC. All rights reserved.
# SPDX-License-Identifier: BUSL-1.1
#
# PromptGate installer for Windows (PowerShell 5.1+):
#
#   irm https://install.promptgate.dev/install.ps1 | iex
#
# Environment:
#   PROMPTGATE_VERSION      tag to install, e.g. v0.1.0 (default: the latest,
#                           read from version.json)
#   PROMPTGATE_INSTALL_DIR  target directory (default: %LOCALAPPDATA%\Programs\promptgate)
#   PROMPTGATE_BASE_URL     download root, URL or local directory (default: https://install.promptgate.dev)
$ErrorActionPreference = 'Stop'

$base = if ($env:PROMPTGATE_BASE_URL) { $env:PROMPTGATE_BASE_URL } else { 'https://install.promptgate.dev' }
$version = $env:PROMPTGATE_VERSION
$dir = if ($env:PROMPTGATE_INSTALL_DIR) { $env:PROMPTGATE_INSTALL_DIR } else { Join-Path $env:LOCALAPPDATA 'Programs\promptgate' }

$arch = switch ($env:PROCESSOR_ARCHITECTURE) {
    'AMD64' { 'amd64' }
    'ARM64' { 'arm64' }
    default { throw "promptgate install: unsupported architecture $($env:PROCESSOR_ARCHITECTURE)" }
}
$name = "promptgate-windows-$arch.exe"

function Get-ReleaseFile([string]$file, [string]$target) {
    $source = "$base/$version/$file"
    if (Test-Path -LiteralPath $base) {
        Copy-Item -LiteralPath (Join-Path $base "$version\$file") -Destination $target
    } else {
        Invoke-WebRequest -UseBasicParsing -Uri $source -OutFile $target
    }
}

function Write-Ok([string]$text) {
    Write-Host '  ' -NoNewline
    Write-Host ([char]0x2713) -ForegroundColor Green -NoNewline
    Write-Host " $text"
}

# version.json is uploaded last, so the version it names is complete.
if (-not $version) {
    try {
        $manifest = if (Test-Path -LiteralPath $base) { Get-Content -Raw (Join-Path $base 'version.json') | ConvertFrom-Json }
                    else { Invoke-RestMethod -UseBasicParsing -Uri "$base/version.json" }
        $version = $manifest.version
    } catch { }
    if (-not $version) { $version = 'latest' }
}

$logo = @'
  ____                            _    ____       _
 |  _ \ _ __ ___  _ __ ___  _ __ | |_ / ___| __ _| |_ ___
 | |_) | '__/ _ \| '_ ` _ \| '_ \| __| |  _ / _` | __/ _ \
 |  __/| | | (_) | | | | | | |_) | |_| |_| | (_| | ||  __/
 |_|   |_|  \___/|_| |_| |_| .__/ \__|\____|\__,_|\__\___|
                           |_|
'@
Write-Host $logo -ForegroundColor Cyan
Write-Host ('  ' + $version.TrimStart('v')) -NoNewline
# Non-ASCII characters by code point: Windows PowerShell 5.1 reads a
# script file without a BOM as ANSI.
$dot = [char]0x00B7
Write-Host " $dot the self-hosted AI gateway" -ForegroundColor DarkGray
Write-Host "  by Akyros Labs $dot promptgate.dev" -ForegroundColor DarkGray
Write-Host ''

$tmp = Join-Path ([IO.Path]::GetTempPath()) ("promptgate-" + [Guid]::NewGuid())
New-Item -ItemType Directory -Path $tmp | Out-Null
try {
    Get-ReleaseFile $name (Join-Path $tmp 'promptgate.exe')
    Get-ReleaseFile 'checksums.txt' (Join-Path $tmp 'checksums.txt')
    $size = '{0:N1} MB' -f ((Get-Item (Join-Path $tmp 'promptgate.exe')).Length / 1MB)
    Write-Ok "Downloaded $name ($size)"

    $line = Get-Content (Join-Path $tmp 'checksums.txt') | Where-Object { ($_ -split '\s+')[1] -eq $name }
    if (-not $line) { throw "promptgate install: $name is not listed in checksums.txt" }
    $want = ($line -split '\s+')[0].ToLower()
    $got = (Get-FileHash -Algorithm SHA256 (Join-Path $tmp 'promptgate.exe')).Hash.ToLower()
    if ($want -ne $got) { throw "promptgate install: checksum mismatch for $name - refusing to install" }
    Write-Ok 'Checksum verified (SHA-256)'

    New-Item -ItemType Directory -Force -Path $dir | Out-Null
    $exe = Join-Path $dir 'promptgate.exe'
    Move-Item -Force (Join-Path $tmp 'promptgate.exe') $exe
    & $exe version | Out-Null
    Write-Ok "Installed to $exe"

    $userPath = [Environment]::GetEnvironmentVariable('Path', 'User')
    if (-not (($userPath -split ';') -contains $dir)) {
        [Environment]::SetEnvironmentVariable('Path', "$userPath;$dir", 'User')
        Write-Ok "Added $dir to your user PATH"
    }
    # irm | iex runs in the caller's session: make promptgate usable now.
    if (-not (($env:Path -split ';') -contains $dir)) { $env:Path = "$env:Path;$dir" }
    Write-Host ''
    Write-Host '  Next: ' -NoNewline
    Write-Host 'promptgate start' -ForegroundColor White
    Write-Host '  The first start sets everything up: six questions, then it runs.' -ForegroundColor DarkGray
    Write-Host ''
} finally {
    Remove-Item -Recurse -Force $tmp -ErrorAction SilentlyContinue
}
