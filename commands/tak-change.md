---
description: Change an existing service on a new branch, open a PR, loop on review, merge only on approval
argument-hint: <repo-url | folder> [base-branch] [what to change]
---

Make a change to an existing service with Taksha. Arguments: $ARGUMENTS

Follow the `approval-gates` skill for every gated step.

1. **Branch gate.** Confirm where the service is and the base branch. Suggest a branch name (`feature/<ticket>-<short-desc>`) and let the user change it. For a GitHub URL run `tak change start --repo <url> --base <base> --branch <name>` (it clones). For a folder already on this computer run `tak change start --path <folder> --branch <name>` (base defaults to the folder's current branch; uncommitted changes stop it). If the user gives only the service's name, ask which folder or drive to look in; search folder names only, and ask before searching beyond their home folder. It stops at the gate. Ask the user to approve (`! tak approve`). If the user only wants to push an existing branch, run `tak publish --path <folder>` instead (it checks the branch, uncommitted work, git identity, gh sign-in and the remote, and creates a private repo at the repo gate when there is no remote). If they give a Jira ticket, `tak` reads it as the prompt when JIRA_URL, JIRA_EMAIL and JIRA_API_TOKEN are set. A folder with no GitHub remote has no PR step: tak prints `tak publish --path <folder>`; the guided `tak` asks whether to publish now, runs `gh auth login` first if the user is not signed in (tak never sees the password), and asks which account or organization to use. Repo and PR gates still apply.
2. **Understand the repo** before editing: build tool, tests, existing pipeline, CLAUDE.md, CONTRIBUTING.md.
3. **Make the change.** Keep it focused. Run `tak test` (it detects Maven, Gradle, npm/yarn/pnpm, Go, Python, Rust or a Makefile). Show a short diff summary and the test result.
4. **Open the PR** with `tak change pr --base <base> --title "<title>" --body "<what and why>"` (pushing a feature branch is not gated). It runs the tests first and refuses to push if they fail; use `--skip-tests` only if the user agrees, and say so in the PR. Fill the repo's PR template if there is one.
5. **Review loop.** Ask the user to review in GitHub or here. Read comments with `gh pr view <n> --comments`, reply, push fixes, and ask for review again. Repeat until the user is satisfied.
6. **Merge gate.** When the user is happy, run `tak change merge <n>`. It refuses unless all checks are green, then stops at the gate. The merge happens only when the user approves with `tak approve`.
