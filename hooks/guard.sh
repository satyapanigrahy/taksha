#!/usr/bin/env bash
# Taksha guardrail hook (Claude Code PreToolUse, Bash tool).
# Reads the hook JSON on stdin. Exit 2 blocks the command and tells Claude why.
# Gated steps must go through `tak`, which asks the human for the approval word.
set -euo pipefail

input="$(cat)"
if command -v jq >/dev/null 2>&1; then
  cmd="$(printf '%s' "$input" | jq -r '.tool_input.command // empty')"
else
  cmd="$(printf '%s' "$input" | python3 -c 'import json,sys; print(json.load(sys.stdin).get("tool_input",{}).get("command",""))')"
fi
[ -z "$cmd" ] && exit 0

block() {
  echo "Taksha guardrail: $1" >&2
  echo "Use the matching tak command so the human approves it at a gate." >&2
  exit 2
}

# Collapse whitespace so spacing tricks do not slip through.
c="$(printf '%s' "$cmd" | tr -s '[:space:]' ' ')"

case "$c" in
  *"git push"*"--force"* | *"git push"*" -f"* | *"git push"*"+"*)
    block "force push is not allowed." ;;
esac

if printf '%s' "$c" | grep -Eq 'git push( [^;&|]*)? (origin )?(HEAD:)?(main|master|develop)( |$|;|&|\|)'; then
  block "direct push to a protected branch (main/master/develop). Push a feature branch and open a PR: tak change pr."
fi

if printf '%s' "$c" | grep -Eq '(^|[;&| ])gh pr merge'; then
  block "merging must pass the merge gate: tak change merge <pr>."
fi

if printf '%s' "$c" | grep -Eq '(^|[;&| ])terraform (apply|destroy)'; then
  block "terraform apply/destroy must pass the apply gate: tak deploy."
fi

# Gated tak steps: force Claude Code to ask the human, even in auto-accept mode.
# This is the in-chat gate; tak also records the decision in .taksha/log.jsonl.
if printf '%s' "$c" | grep -Eq '(^|[;&| ])tak (change (start|merge)|new [^;&|]*--github|deploy|pipeline)'; then
  printf '%s\n' '{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"ask","permissionDecisionReason":"Taksha gate: this step changes a repository or cloud resources. Approve only if you replied with the approval word."}}'
  exit 0
fi

exit 0
