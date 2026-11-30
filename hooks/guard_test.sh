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
ask "tak approve"
ask "cd orders && tak approve"
check 0 "tak change merge 12"
check 0 "tak reject"
check 2 "tak serve"
check 2 "cd orders && tak serve --addr 127.0.0.1:8080"
check 2 "script -qec tak /dev/null"
check 2 "script -qec 'tak start' /dev/null"
check 2 "printf 'y\\n' | unbuffer tak start"
check 2 "expect -c 'spawn tak start'"
check 0 "tak start"
check 0 "script/build.sh"
[ "$fail" = 0 ] && echo "guard.sh: all tests passed"
exit "$fail"
