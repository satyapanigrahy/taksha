# ADR 0002: Human approval gates enforced in two places

Date: 2026-11-29 · Status: accepted

## Context
An AI agent can be prompted, or can misread a comment, into merging or applying infrastructure. Instructions alone are not a control.

## Decision
1. `tak` asks for the word `approve` (configurable with `TAKSHA_APPROVE_WORD`; reflex answers such as `y`, `yes`, `ok` are refused) before every gated step and appends the decision to `.taksha/log.jsonl`. `--yes` works only with `TAKSHA_ENV=dev` and never for destroy.
2. In Claude Code, a `PreToolUse` hook blocks bypass commands (force push, push to `main`/`develop`, `gh pr merge`, `terraform apply`/`destroy`) and returns an `ask` decision for gated `tak` commands, so the human must confirm in the UI even in auto-accept mode.
3. GitHub branch protection on `main` (PR + required checks) is the last line of defence.

## Consequences
- An agent cannot approve its own gate silently: the human confirms in chat and in the tool prompt.
- Gated commands piped with `printf 'approve\n' |` are allowed only after the human's own reply; the skill states this and the hook forces the prompt.
