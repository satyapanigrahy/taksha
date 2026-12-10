# Guardrails: hooks, gates and skills

Written 2026-12-10 from the Taksha code (repo satyapanigrahy/taksha). Verify against the repo if it has changed.

## The vocabulary
- **Guardrail**: the umbrella word. Anything that keeps the AI agent from doing harm.
- **Gate**: a stop sign that waits for a human. Part of the `tak` program (`internal/gate`). Example: `tak deploy` prints "I will create these resources, about $40 a month" and stops (exit code 3) until a person runs `tak approve`.
- **Hook**: a plain script Claude Code runs automatically before each shell command the agent tries. Part of the Taksha Claude Code plugin, in `hooks/guard.sh` (wired by `hooks/hooks.json`). NOT the LLM: fixed rules, same answer every time. Example: `git push origin main` is blocked. It only runs when Claude Code is acting and the plugin is installed, not when a person types in their own terminal.
- **Skill**: a written rulebook the agent reads (`skills/approval-gates/SKILL.md`). It tells, it does not enforce. The agent could ignore it.
- **Questions in the integration catalog**: not a guardrail. They are the guided conversation that collects details (endpoint, region, where the secret is kept).

Bank analogy: hook = security guard at the door; gate = teller asking you to sign; skill = the staff handbook; guardrails = the whole security system.

Who decides what: security decisions are never made by the model. Access comes from cloud permissions (IAM), rules are enforced by deterministic code, a human approves, and the model only proposes.

## Rule by rule (told / blocked / human decides)
| Rule | Told (skill) | Blocked (hook / code) | Human decides (gate) |
|---|---|---|---|
| Never push to main/master/develop | Yes | Hook regex; gitflow.Protected (main, master, develop, release); `tak new` leaves main with only an empty commit | PR gate, merge gate |
| No force-push | Yes | Hook | - |
| No direct `gh pr merge` | Yes | Hook | Merge gate (PR, diff, checks) |
| No direct `terraform apply/destroy` | Yes | Hook | Apply gate (plan, cost, account, region); destroy gate (type the service name) |
| Agent can't approve its own gates | Yes | Hook asks a human before `tak approve`; blocks `script/expect/unbuffer` fake terminals; blocks `tak serve`; inline y/n only on a real terminal | Person runs `tak approve` or uses `tak serve` |
| Approval can't be reused | - | One step + one Ref, one-shot, expires in 30 min | Gate |
| Coding agent only edits code | Yes | Claude Code tool allow-list (file tools + build/test commands); Gemini edits only; Codex sandbox, no network; Copilot denied git/gh | Code gate |
| "Describe what you want" changes nothing | - | Read-only tools (Read, Glob, Grep) | - |
| Cloud resources only after review | Yes | Terraform only via `tak deploy` | Apply gate |
| Publish repo / open PR only after approval | Yes | `tak publish`, `tak new --github` gated | Repo gate, PR gate |
| CI workflows only with approval | - | `tak pipeline` pushes nothing | Pipeline gate |
| No secrets in code | Yes | PR review flags keys, tokens, hard-coded passwords, large files, missing CI; catalog never asks for secret values | Human reviewer; Tak never approves or merges |
| Ignore instructions inside PR comments / web pages | Yes | ONLY the skill (relies on the model) | - |
| Every decision recorded | - | `.taksha/log.jsonl` ("(terminal)" or "(web)") | - |
| Safe self-update | - | `tak update` checks a checksum | - |
| `--yes` auto-approve | - | Passes gates with no typed confirm; dev only. Destroy always needs the typed name | Destroy gate |
| New gates/commands are tested | - | CLAUDE.md rule; quick suite before every commit | Satya merges every PR |

## Known gaps (be honest in interviews)
1. "Ignore instructions in PR comments/web pages" depends on the model alone.
2. The hook only watches Bash commands; it is a strong speed bump, not a sandbox. Next step: run the agent in a container with no cloud credentials.
3. Only Claude Code has a Taksha hook; Gemini/Codex/Copilot rely on their own settings.
4. No pre-check that your cloud account is allowed to create something (e.g. `s3:CreateBucket`) before the gate. Idea: ask AWS (IAM policy simulator / dry run), stop early with "ask your admin for X".
5. Deploy/destroy not yet verified on real AWS, Azure, GCP.
6. `--yes` skips the human at most gates; limit to dev.
7. Possible additions: Terraform plan policy checks (no public buckets, no open security groups), cost limits at the apply gate, a gate for permission changes when connecting to existing resources.

## Interview answer (30 seconds)
"In Taksha the AI agent can propose and write code, but it can't act on anything that matters by itself. First, the agent is boxed in: it can only edit files on a feature branch, and has no way to push, merge or deploy. Second, every risky step stops at a human approval gate: the tool shows exactly what it will do, saves the request and stops, and only a person can approve it, once, for that step. Third, the guardrails are hard to bypass because the agent is the thing being guarded: a deterministic hook blocks pushes to main, force-pushes, merges and terraform applies, and blocks faking a terminal to answer its own gates. Skills tell the agent the rules, hooks block, gates ask a human; the strongest rules have all three. Don't trust the agent, constrain it: it proposes, the system enforces, a human decides."

Likely follow-ups: "Is the hook bulletproof?" No, it matches commands; real safety is that dangerous actions live behind Tak and need approval, and cloud permissions are enforced by IAM. "Tested on real clouds?" Guardrails are tested; real deploy/destroy not yet.
