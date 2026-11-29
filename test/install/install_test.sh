#!/usr/bin/env bash
# Tests install.sh against a fake local release (no network).
# Exit 0 = pass, 1 = fail, 77 = skipped.
set -u
repo="$(cd "$(dirname "$0")/../.." && pwd)"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
fail=0

os="$(uname -s | tr '[:upper:]' '[:lower:]')"
case "$(uname -m)" in x86_64|amd64) arch=amd64 ;; arm64|aarch64) arch=arm64 ;; *) echo "skip: unknown CPU"; exit 77 ;; esac
case "$os" in linux|darwin) ;; *) echo "skip: install.sh supports macOS and Linux only"; exit 77 ;; esac
command -v go >/dev/null || { echo "skip: go not installed"; exit 77; }

rel="$work/release"
mkdir -p "$rel"
(cd "$repo" && CGO_ENABLED=0 go build -ldflags "-X main.version=9.9.9-test" -o "$rel/tak" ./cmd/tak) || exit 1
asset="tak_${os}_${arch}.tar.gz"
(cd "$rel" && tar -czf "$asset" tak && rm tak)
if command -v sha256sum >/dev/null; then (cd "$rel" && sha256sum "$asset" > checksums.txt); else (cd "$rel" && shasum -a 256 "$asset" > checksums.txt); fi

echo "case: installs and runs"
if ! out="$(TAK_DOWNLOAD_URL="file://$rel" TAK_INSTALL_DIR="$work/bin" sh "$repo/install.sh" 2>&1)" \
  || ! "$work/bin/tak" version | grep -q "9.9.9-test"; then
  echo "FAIL: install did not work"; echo "${out:-}"; fail=1
fi

echo "case: refuses a tampered download"
echo tampered >> "$rel/$asset"
if TAK_DOWNLOAD_URL="file://$rel" TAK_INSTALL_DIR="$work/bin2" sh "$repo/install.sh" >/dev/null 2>&1; then echo "FAIL: tampered file was installed"; fail=1; fi
[ -e "$work/bin2/tak" ] && { echo "FAIL: binary written despite checksum mismatch"; fail=1; }

echo "case: fails cleanly when the release is missing"
if TAK_DOWNLOAD_URL="file://$work/nowhere" TAK_INSTALL_DIR="$work/bin3" sh "$repo/install.sh" >/dev/null 2>&1; then echo "FAIL: missing release reported success"; fail=1; fi

[ "$fail" = 0 ] && echo "install.sh: all tests passed"
exit "$fail"
