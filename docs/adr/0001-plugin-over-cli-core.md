# ADR 0001: Claude Code plugin over a plain CLI core

Date: 2026-11-29 · Status: accepted

## Context
Taksha must be usable from Claude Code now, from other AI tools later, and without AI at all (by hand and in CI).

## Decision
All behaviour lives in a Go CLI, `tak`. The Claude Code plugin (slash commands, skills, guardrail hook) is a thin layer that calls `tak`. An MCP server in phase 4 will wrap the same CLI.

## Consequences
- One implementation to test; two front doors.
- The CLI must stay scriptable: flags for every prompt, `--dry-run`, clear exit codes (3 = gate declined).
