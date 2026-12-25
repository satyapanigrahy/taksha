#!/usr/bin/env bash
# Tests install.sh without touching the network or the real Python setup:
# a fake pipx records what it was asked to install, and old/missing Python is refused.
# Exit 0 = pass, 1 = fail.
set -u
repo="$(cd "$(dirname "$0")/../.." && pwd)"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
mkdir -p "$work/bin"
printf '#!/bin/sh\necho "$*" >> "%s/pipx.log"\n' "$work" > "$work/bin/pipx"
chmod +x "$work/bin/pipx"
fail() { echo "FAIL: $1"; exit 1; }

# 1. pins a version and uses pipx
PATH="$work/bin:$PATH" TAK_VERSION=v9.9.9 sh "$repo/install.sh" > "$work/out.txt" 2>&1 || fail "install failed: $(cat "$work/out.txt")"
grep -q "install --force git+https://github.com/satyapanigrahy/taksha@v9.9.9" "$work/pipx.log" || fail "wrong pipx call: $(cat "$work/pipx.log")"

# 2. a custom source is used as is
: > "$work/pipx.log"
PATH="$work/bin:$PATH" TAK_SOURCE="$repo" sh "$repo/install.sh" > /dev/null 2>&1 || fail "install from source failed"
grep -q "install --force $repo" "$work/pipx.log" || fail "source not used: $(cat "$work/pipx.log")"

# 3. no Python: refuse with a clear message
out="$(TAK_PYTHON=no-such-python sh "$repo/install.sh" 2>&1)" && fail "should fail without Python"
echo "$out" | grep -q "Python 3.12 or newer is needed" || fail "unclear message: $out"

# 4. Python that is too old: refuse
printf '#!/bin/sh\nexit 1\n' > "$work/bin/oldpy"; chmod +x "$work/bin/oldpy"
out="$(PATH="$work/bin:$PATH" TAK_PYTHON=oldpy sh "$repo/install.sh" 2>&1)" && fail "should refuse old Python"
echo "$out" | grep -q "Python 3.12 or newer is needed" || fail "unclear message: $out"
echo "install: ok"
