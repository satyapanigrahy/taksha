# ADR 0002: Human approval gates enforced in two places

Date: 2026-11-29 · Status: accepted

## Context
An AI agent can be prompted, or can misread a comment, into merging or applying infrastructure. Instructions alone are not a control.

## Decision
1. A gated `tak` command never acts on its first run. It prints what it will do, saves one pending request in `.taksha/pending.json` and exits with code 3.
2. The human runs `tak approve` to carry it out, or `tak reject` to cancel. An approval covers exactly that step and reference (e.g. merge of PR 7), is used once, and expires after 30 minutes. Destroy also needs the service name typed at `tak approve`. Every decision is appended to `.taksha/log.jsonl`.
3. In Claude Code, a `PreToolUse` hook blocks bypass commands (force push, push to `main`/`develop`, `gh pr merge`, `terraform apply`/`destroy`) and forces an `ask` prompt for `tak approve`, even in auto-accept mode. The preferred path is the human typing `! tak approve` themselves.
4. `--yes` passes gates only with `TAKSHA_ENV=dev`, and never for destroy.
5. GitHub branch protection on `main` (PR + required checks) is the last line of defence.

## Consequences
- Approving is a distinct, explicit act by the human, the same shape as `tak new` and `tak deploy`, with no magic word to remember.
- Agents and scripts can run every gated command safely: on its own it only proposes.
- An earlier draft used a typed word (`tathastu`); a command is simpler and works the same in a terminal, in CI and inside Claude Code.
