# Install tak, the Taksha CLI (a Python 3.12+ program, standard library only).
#   irm https://raw.githubusercontent.com/satyapanigrahy/taksha/main/install.ps1 | iex
# Options (environment): TAK_VERSION=v0.4.0 to pin a release tag, TAK_SOURCE=<pip source>.
$ErrorActionPreference = 'Stop'
$repo = 'satyapanigrahy/taksha'
if ($env:TAK_SOURCE) { $src = $env:TAK_SOURCE }
elseif ($env:TAK_VERSION) { $src = "git+https://github.com/$repo@$($env:TAK_VERSION)" }
else { $src = "git+https://github.com/$repo" }

$py = if ($env:TAK_PYTHON) { $env:TAK_PYTHON } elseif (Get-Command py -ErrorAction SilentlyContinue) { 'py' } else { 'python' }
if (-not (Get-Command $py -ErrorAction SilentlyContinue)) {
    throw "tak: Python 3.12 or newer is needed. Install it from https://www.python.org/downloads/ and run this again."
}
& $py -c "import sys; sys.exit(0 if sys.version_info >= (3, 12) else 1)"
if ($LASTEXITCODE -ne 0) { throw "tak: Python 3.12 or newer is needed. Install a newer one from https://www.python.org/downloads/." }

if (Get-Command pipx -ErrorAction SilentlyContinue) {
    Write-Host 'Installing tak with pipx...'
    pipx install --force $src
} else {
    Write-Host 'Installing tak with pip (pipx is recommended: https://pipx.pypa.io)...'
    & $py -m pip install --user --upgrade $src
}
if ($LASTEXITCODE -ne 0) { throw 'tak: the install failed.' }
# An older (Go) tak.exe earlier on PATH would keep running instead of this one.
# Warn and show the command to remove it; never delete anything automatically.
$found = @(Get-Command tak -All -ErrorAction SilentlyContinue | Where-Object { $_.CommandType -eq 'Application' })
foreach ($t in $found) {
    $ver = (& $t.Source version 2>$null | Select-Object -First 1)
    if ($ver -match '^tak 0\.[0-3]\.') {
        Write-Warning "An old tak ($ver) is installed at $($t.Source) and may run instead of the new one."
        Write-Host "Remove it with:  Remove-Item `"$($t.Source)`""
        Write-Host "then open a new terminal and run:  tak version"
    }
}
if (Get-Command tak -ErrorAction SilentlyContinue) { tak version }
else { Write-Host "Installed. If 'tak' is not found, run 'pipx ensurepath' or add your Python Scripts folder to PATH." }
