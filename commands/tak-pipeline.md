---
description: Add a CI/CD pipeline (GitHub Actions) to the current repo, or report on its runs
---

Work in the root of the service's git repository.

1. Run `tak pipeline` (add `--base <branch>` if releases come from a branch other than main). It detects the build (Maven, Gradle, Go, npm/yarn/pnpm, Python, Rust or Make) and lists what it will add:
   - `taksha-ci.yml`: build and test on PRs and pushes,
   - `taksha-security.yml`: dependency review and CodeQL (public repos),
   - `taksha-release.yml`: Docker image to ghcr.io (only if there is a Dockerfile).
   Workflows that already do the same job are skipped. It stops at the **pipeline** gate.
2. Show the user the list and ask them to approve by typing `! tak approve`. Never run `tak approve` yourself. Taksha then commits the files on a feature branch (`feature/taksha-pipeline` when they were on main). Nothing is pushed.
3. Open the PR with `tak change pr --base main --title "Add CI/CD pipeline"` (pr gate).
4. After the PR is open, run `tak pipeline status` and explain the result in plain words. For a failure, read the log lines and the hint it prints, fix the cause on the feature branch, and run `tak test` before pushing again.

`tak pipeline status` only reads; it needs no approval.
