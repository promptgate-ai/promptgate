# Copyright © 2026 Akyros Labs LLC. All rights reserved.
# SPDX-License-Identifier: BUSL-1.1
#
# PromptGate installer for Windows (PowerShell 5.1+):
#
#   irm https://install.promptgate.dev/install.ps1 | iex
#
# Environment:
#   PROMPTGATE_VERSION      tag to install, e.g. v0.1.0 (default: latest)
#   PROMPTGATE_INSTALL_DIR  target directory (default: %LOCALAPPDATA%\Programs\promptgate)
#   PROMPTGATE_BASE_URL     download root, URL or local directory (default: https://install.promptgate.dev)
$ErrorActionPreference = 'Stop'

$base = if ($env:PROMPTGATE_BASE_URL) { $env:PROMPTGATE_BASE_URL } else { 'https://install.promptgate.dev' }
$version = if ($env:PROMPTGATE_VERSION) { $env:PROMPTGATE_VERSION } else { 'latest' }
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

$tmp = Join-Path ([IO.Path]::GetTempPath()) ("promptgate-" + [Guid]::NewGuid())
New-Item -ItemType Directory -Path $tmp | Out-Null
try {
    Write-Host "Downloading PromptGate ($version, windows/$arch)..."
    Get-ReleaseFile $name (Join-Path $tmp 'promptgate.exe')
    Get-ReleaseFile 'checksums.txt' (Join-Path $tmp 'checksums.txt')

    $line = Get-Content (Join-Path $tmp 'checksums.txt') | Where-Object { ($_ -split '\s+')[1] -eq $name }
    if (-not $line) { throw "promptgate install: $name is not listed in checksums.txt" }
    $want = ($line -split '\s+')[0].ToLower()
    $got = (Get-FileHash -Algorithm SHA256 (Join-Path $tmp 'promptgate.exe')).Hash.ToLower()
    if ($want -ne $got) { throw "promptgate install: checksum mismatch for $name - refusing to install" }

    New-Item -ItemType Directory -Force -Path $dir | Out-Null
    $exe = Join-Path $dir 'promptgate.exe'
    Move-Item -Force (Join-Path $tmp 'promptgate.exe') $exe
    Write-Host "Installed $(& $exe version) to $exe"

    $userPath = [Environment]::GetEnvironmentVariable('Path', 'User')
    if (-not (($userPath -split ';') -contains $dir)) {
        [Environment]::SetEnvironmentVariable('Path', "$userPath;$dir", 'User')
        Write-Host "Added $dir to your user PATH (open a new terminal to use it)."
    }
    Write-Host ''
    Write-Host 'Next steps:'
    Write-Host '  promptgate setup     # writes a config, creates your first pg_ key'
    Write-Host '  promptgate start'
} finally {
    Remove-Item -Recurse -Force $tmp -ErrorAction SilentlyContinue
}
