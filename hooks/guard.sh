#!/usr/bin/env bash
# Taksha guardrail hook (Claude Code PreToolUse, Bash tool).
# Reads the hook JSON on stdin. Exit 2 blocks the command and tells Claude why.
# Gated steps must go through `tak`, which waits until the human runs `tak approve`.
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

if printf '%s' "$c" | grep -Eq 'git push( [^;&|]*)? (origin )?(HEAD:)?(main|master|develop|dev|development)( |$|;|&|\|)'; then
  block "direct push to a protected branch (main/master/dev). Push a feature branch and open a PR: tak change pr."
fi

if printf '%s' "$c" | grep -Eq '(^|[;&| ])gh pr merge'; then
  block "merging must pass the merge gate: tak change merge <pr>."
fi

if printf '%s' "$c" | grep -Eq '(^|[;&| ])terraform (apply|destroy)'; then
  block "terraform apply/destroy must pass the apply gate: tak deploy."
fi

# The guided `tak` answers gates inline only on a real terminal, for a person.
# An agent must not fake a terminal around tak to answer them itself.
if printf '%s' "$c" | grep -Eq '(^|[;&| ])(script|expect|unbuffer|socat|ptyexec|winpty)( [^;&|]*)? [^;&|]*\btak\b'; then
  block "running tak inside a fake terminal would let the agent answer its own gates. Run the gated tak command plainly; the human approves with tak approve."
fi

# tak serve prints a link that can approve gates; only a person starts it.
if printf '%s' "$c" | grep -Eq '(^|[;&| ])tak serve'; then
  block "tak serve is the person's own approval console. Ask the user to run it in their own terminal; do not start it or call its pages."
fi

# `tak approve` carries out a gated step. Claude Code must always ask the
# human first, even in auto-accept mode. Humans can also run it themselves.
if printf '%s' "$c" | grep -Eq '(^|[;&| ])tak approve'; then
  printf '%s\n' '{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"ask","permissionDecisionReason":"Taksha gate: tak approve carries out the step waiting at a gate (branch, repo, pr, merge or deploy). Allow it only if you asked to approve this step."}}'
  exit 0
fi

exit 0
