# Install tak, the Taksha CLI, on Windows.
#   irm https://raw.githubusercontent.com/satyapanigrahy/taksha/main/install.ps1 | iex
# Options (environment): TAK_VERSION=v0.1.0 to pin a version, TAK_INSTALL_DIR=C:\path.
$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'
# Windows PowerShell 5.1 may default to old TLS versions that GitHub refuses.
[Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12

$repo = 'satyapanigrahy/taksha'
$version = if ($env:TAK_VERSION) { $env:TAK_VERSION } else { 'latest' }
$base = if ($version -eq 'latest') { "https://github.com/$repo/releases/latest/download" } else { "https://github.com/$repo/releases/download/$version" }
if ($env:TAK_DOWNLOAD_URL) { $base = $env:TAK_DOWNLOAD_URL }

$arch = if ($env:PROCESSOR_ARCHITECTURE -eq 'ARM64') { 'arm64' } else { 'amd64' }
$asset = "tak_windows_$arch.zip"

$tmp = Join-Path ([IO.Path]::GetTempPath()) ("tak-" + [Guid]::NewGuid())
New-Item -ItemType Directory -Path $tmp | Out-Null
try {
    Write-Host "Downloading $asset ($version)..."
    Invoke-WebRequest -UseBasicParsing "$base/$asset" -OutFile (Join-Path $tmp $asset)
    Invoke-WebRequest -UseBasicParsing "$base/checksums.txt" -OutFile (Join-Path $tmp 'checksums.txt')

    $line = Get-Content (Join-Path $tmp 'checksums.txt') | Where-Object { $_ -match "\s$([regex]::Escape($asset))$" } | Select-Object -First 1
    $expected = if ($line) { ($line -split '\s+')[0].ToLower() } else { '' }
    $actual = (Get-FileHash (Join-Path $tmp $asset) -Algorithm SHA256).Hash.ToLower()
    if (-not $expected -or $expected -ne $actual) {
        throw "checksum mismatch for $asset; not installing."
    }

    Expand-Archive (Join-Path $tmp $asset) -DestinationPath (Join-Path $tmp 'x') -Force
    $dir = if ($env:TAK_INSTALL_DIR) { $env:TAK_INSTALL_DIR } else { Join-Path $env:LOCALAPPDATA 'Programs\tak' }
    # An older tak already on PATH (for example from go install) would keep
    # running instead of this one: replace it where it is.
    $existing = Get-Command tak.exe -ErrorAction SilentlyContinue | Select-Object -First 1
    if (-not $env:TAK_INSTALL_DIR -and $existing -and $existing.Source -notmatch '\\WinGet\\') {
        $dir = Split-Path $existing.Source
        Write-Host "Replacing the tak already on your PATH: $($existing.Source)"
    }
    New-Item -ItemType Directory -Force -Path $dir | Out-Null
    Copy-Item (Join-Path $tmp 'x\tak.exe') (Join-Path $dir 'tak.exe') -Force
    Write-Host "Installed tak to $dir\tak.exe"

    $userPath = [Environment]::GetEnvironmentVariable('Path', 'User')
    if (-not (($userPath -split ';') -contains $dir)) {
        $newPath = if ($userPath) { "$userPath;$dir" } else { $dir }
        [Environment]::SetEnvironmentVariable('Path', $newPath, 'User')
        Write-Host "Added $dir to your PATH. Open a new terminal to use tak."
    }
    $env:Path = "$env:Path;$dir"
    & (Join-Path $dir 'tak.exe') version
}
finally {
    Remove-Item -Recurse -Force $tmp -ErrorAction SilentlyContinue
}
