#!/usr/bin/env bash
# Tests for hooks/guard.sh. Run: bash hooks/guard_test.sh
set -u
here="$(cd "$(dirname "$0")" && pwd)"
fail=0
check() { # expected-exit command
  local want="$1" cmd="$2" got
  printf '{"tool_name":"Bash","tool_input":{"command":%s}}' "$(printf '%s' "$cmd" | jq -Rs .)" \
    | "$here/guard.sh" >/dev/null 2>&1
  got=$?
  if [ "$got" != "$want" ]; then echo "FAIL ($got, want $want): $cmd"; fail=1; fi
}
check 0 "git status"
check 0 "git push -u origin feature/add-retry"
check 0 "tak status"
check 0 "terraform plan -out=tfplan"
check 2 "git push --force origin feature/x"
check 2 "git push -f"
check 2 "git push origin main"
check 2 "git push origin HEAD:main"
check 2 "cd svc && git push origin develop"
check 2 "gh pr merge 12 --squash"
check 2 "terraform apply -auto-approve"
check 2 "terraform destroy"
ask() { # command that must produce an "ask" decision
  local cmd="$1" out
  out="$(printf '{"tool_name":"Bash","tool_input":{"command":%s}}' "$(printf '%s' "$cmd" | jq -Rs .)" | "$here/guard.sh" 2>/dev/null)"
  if ! printf '%s' "$out" | grep -q '"permissionDecision":"ask"'; then echo "FAIL (no ask): $cmd"; fail=1; fi
}
ask "printf 'tathastu\\n' | tak change merge 12"
ask "tak change start --repo x --base develop --branch feature/a"
ask "tak new orders-api --github satyapanigrahy"
ask "tak deploy"
[ "$fail" = 0 ] && echo "guard.sh: all tests passed"
exit "$fail"
