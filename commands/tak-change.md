---
description: Change an existing service on a new branch, open a PR, loop on review, merge only on approval
argument-hint: <repo-url> <base-branch> [what to change]
---

Make a change to an existing service with Taksha. Arguments: $ARGUMENTS

Follow the `approval-gates` skill for every gated step.

1. **Branch gate.** Confirm the repository URL and base branch. Suggest a branch name (`feature/<ticket>-<short-desc>`) and let the user change it. Run `tak change start --repo <url> --base <base> --branch <name>`; it stops at the gate. Ask the user to approve (`! tak approve`).
2. **Understand the repo** before editing: build tool, tests, existing pipeline, CLAUDE.md, CONTRIBUTING.md.
3. **Make the change.** Keep it focused. Run `tak test` (it detects Maven, Gradle, npm/yarn/pnpm, Go, Python, Rust or a Makefile). Show a short diff summary and the test result.
4. **Open the PR** with `tak change pr --base <base> --title "<title>" --body "<what and why>"` (pushing a feature branch is not gated). It runs the tests first and refuses to push if they fail; use `--skip-tests` only if the user agrees, and say so in the PR. Fill the repo's PR template if there is one.
5. **Review loop.** Ask the user to review in GitHub or here. Read comments with `gh pr view <n> --comments`, reply, push fixes, and ask for review again. Repeat until the user is satisfied.
6. **Merge gate.** When the user is happy, run `tak change merge <n>`. It refuses unless all checks are green, then stops at the gate. The merge happens only when the user approves with `tak approve`.
