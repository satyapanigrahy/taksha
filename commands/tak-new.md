---
description: Scaffold a new service (Spring Boot 3, Java 21) and optionally publish it to GitHub
argument-hint: <service-name> [--group com.example] [--github <owner>]
---

Create a new service with Taksha. Arguments: $ARGUMENTS

Follow the `approval-gates` skill for every gated step.

1. If no service name was given, ask for one (lowercase, hyphens, 3-40 characters). Ask for the Java group if the user cares; default `com.example`.
2. Run `tak new <name> [--group ...] [--dir ...]` without `--github`. This only writes local files: main gets an empty first commit and the code is committed on `feature/scaffold-<name>` (or `--branch`), so no gate is needed.
3. Summarise what was created (files, endpoints `/health` and `/hello`) and run `mvn -q verify` in the new folder if Maven is installed. Report the result honestly.
4. Ask whether to publish it to GitHub and under which owner. If yes, run `tak new <name> ... --github <owner>` again from the same folder; it stops at the **repo** gate until the user runs `tak approve`, then creates the private repo and opens a PR from the feature branch into main. Merge it with `tak change merge <number>`.
5. Suggest the next step: `/tak-change` for the first feature, or `/tak-pipeline`.
