#!/bin/sh
# Install tak, the Taksha CLI (a Python 3.12+ program, standard library only).
#   curl -fsSL https://raw.githubusercontent.com/satyapanigrahy/taksha/main/install.sh | sh
# Options (environment): TAK_VERSION=v0.4.0 to pin a release tag,
# TAK_SOURCE=<pip source> to install from somewhere else (a folder or git URL).
set -eu

repo="satyapanigrahy/taksha"
version="${TAK_VERSION:-}"
if [ -n "${TAK_SOURCE:-}" ]; then
  src="$TAK_SOURCE"
elif [ -n "$version" ]; then
  src="git+https://github.com/$repo@$version"
else
  src="git+https://github.com/$repo"
fi

py="${TAK_PYTHON:-python3}"
if ! command -v "$py" >/dev/null 2>&1; then
  echo "tak: Python 3.12 or newer is needed and '$py' was not found. Install it from https://www.python.org/downloads/ and run this again." >&2
  exit 1
fi
if ! "$py" -c 'import sys; sys.exit(0 if sys.version_info >= (3, 12) else 1)'; then
  echo "tak: Python 3.12 or newer is needed; found $("$py" -V 2>&1). Install a newer one from https://www.python.org/downloads/." >&2
  exit 1
fi

if command -v pipx >/dev/null 2>&1; then
  echo "Installing tak with pipx..."
  pipx install --force "$src"
else
  echo "Installing tak with pip (pipx is recommended: https://pipx.pypa.io)..."
  "$py" -m pip install --user --upgrade "$src"
fi

if command -v tak >/dev/null 2>&1; then
  tak version
else
  echo "Installed. If 'tak' is not found, add your Python scripts folder to PATH (pipx ensurepath, or ~/.local/bin)."
fi
