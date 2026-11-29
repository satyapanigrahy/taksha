#!/usr/bin/env bash
# Runs every kind of Taksha test and prints a summary.
#
#   bash test/run-all.sh           # everything
#   bash test/run-all.sh --quick   # skip the slow Maven template build
#
# Exit code is non-zero if any suite fails. Skipped suites (a tool is
# missing) do not fail the run.
set -u
cd "$(dirname "$0")/.." || exit 1
quick=0
[ "${1:-}" = "--quick" ] && quick=1

names=() results=() times=()
logdir="$(mktemp -d)"

suite() { # name, command...
  local name="$1"; shift
  local log="$logdir/${#names[@]}.log" start end code
  printf '%-32s ' "$name"
  start=$(date +%s)
  "$@" > "$log" 2>&1
  code=$?
  end=$(date +%s)
  case "$code" in
    0) r=PASS ;;
    77) r=SKIP ;;
    *) r=FAIL ;;
  esac
  names+=("$name") results+=("$r") times+=("$((end - start))s")
  echo "$r ($((end - start))s)"
  if [ "$r" = FAIL ]; then sed 's/^/    | /' "$log" | tail -30; fi
  if [ "$r" = SKIP ]; then sed 's/^/    | /' "$log" | tail -2; fi
}

fmt_check() { local f; f="$(gofmt -l .)"; [ -z "$f" ] || { echo "not formatted: $f"; return 1; }; }
shell_check() { command -v shellcheck >/dev/null || { echo "skip: shellcheck not installed"; return 77; }; shellcheck hooks/*.sh install.sh test/*.sh test/*/*.sh; }
plugin_check() {
  command -v jq >/dev/null || { echo "skip: jq not installed"; return 77; }
  jq -e .name .claude-plugin/plugin.json >/dev/null &&
    jq -e '.plugins | length > 0' .claude-plugin/marketplace.json >/dev/null &&
    jq -e .hooks hooks/hooks.json >/dev/null || return 1
  for f in commands/*.md skills/*/SKILL.md; do head -1 "$f" | grep -q '^---$' || { echo "$f: missing front matter"; return 1; }; done
  if command -v claude >/dev/null; then claude plugin validate . ; fi
}

echo "Taksha test run"
echo "==============="
suite "Format (gofmt)"                fmt_check
suite "Static checks (go vet)"        go vet ./...
suite "Unit tests"                    go test -count=1 ./cmd/... ./internal/...
suite "End-to-end CLI tests"          go test -count=1 ./test/e2e/
suite "Guardrail hook tests"          bash hooks/guard_test.sh
suite "Install script tests"          bash test/install/install_test.sh
suite "Plugin manifest checks"        plugin_check
suite "Shell lint (shellcheck)"       shell_check
if [ "$quick" = 1 ]; then
  names+=("Template build (Maven)") results+=(SKIP) times+=("-")
  printf '%-32s SKIP (--quick)\n' "Template build (Maven)"
else
  suite "Template build (Maven)"      bash test/template/build_test.sh
fi

pass=0 fail=0 skip=0
for r in "${results[@]}"; do case "$r" in PASS) pass=$((pass+1)) ;; FAIL) fail=$((fail+1)) ;; SKIP) skip=$((skip+1)) ;; esac; done
echo
echo "Summary: $pass passed, $fail failed, $skip skipped"
rm -rf "$logdir"
[ "$fail" = 0 ]
