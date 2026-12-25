# Taksha tests

Run everything with one command:

```bash
bash test/run-all.sh           # all suites
bash test/run-all.sh --quick   # skip the slow Maven template build
```

| Suite | What it proves | Where |
| --- | --- | --- |
| Compile check | Every Python file compiles | `tak/`, `test/` |
| Unit tests | Gates, approvals, branch rules, scaffolding work in isolation | `test/unit/` |
| End-to-end CLI | The real `tak` command (`python -m tak`) against real git repos and a fake `gh`: every gate stops, `tak approve` acts once, `tak reject` cancels, approvals expire, protected branches are refused, failing checks block a merge, the audit log records every decision; `tak test` detects the build tool and a PR is refused when tests fail | `test/e2e/` |
| Guardrail hook | Claude Code cannot force-push, push to `main`, merge or `terraform apply` directly; `tak approve` always asks the human | `hooks/guard_test.sh` |
| Install script | `install.sh` pins a version, installs with pipx and refuses a missing or old Python | `test/install/` |
| Plugin manifest | Plugin, marketplace and hook files are valid; every command and skill has front matter | `.claude-plugin/`, `commands/`, `skills/` |
| Shell lint | All shell scripts pass shellcheck | `*.sh` |
| Template build | A service made by `tak new` compiles, its tests pass and it packages | `test/template/` |

Nothing here calls GitHub or a cloud: the end-to-end tests use local bare git repositories and a fake `gh` that records what it was asked to do. A suite whose tool is missing (for example Maven) is reported as SKIP, not FAIL.

Needs: Python 3.12+ and git. Optional: Go (a few tests use a Go sample service). Optional: jq, shellcheck, Java 21 + Maven, the `claude` CLI.
