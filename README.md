# Taksha

**Take a service from code to cloud, with your approval at every gate.**

Taksha is an open-source agent for the full service lifecycle. It scaffolds a new service or changes an existing one, opens the pull request, loops on your review, runs the pipeline, and deploys to AWS, Azure or GCP. Before every step that matters, it stops and waits for you to run **`tak approve`**.

It ships as a [Claude Code](https://docs.claude.com/en/docs/claude-code) plugin on top of a plain Go CLI, `tak`, so it also works on its own and in CI.

> Named after **Taksha**, founder of Takshashila, one of the world's first great universities. The root *taksh* means to shape and build.

## Status

Phase 3 of 4. Working today: `tak new`, `tak change start | pr | merge`, `tak pipeline` and `tak pipeline status`, `tak deploy` and `tak destroy` (AWS, Azure and GCP), `tak test`, `tak doctor`, `tak approve | reject`, `tak serve` (web console), `tak status`, the approval gates, the audit log, and the guardrail hook. Next: phase 4, the MCP server and launch. See the [roadmap](#roadmap).

## How it works

```
 1 · Code       new or existing ─▶ branch ─▶ change + test ─▶ PR ─▶ [merge gate]
 2 · Pipeline   generate or detect ─▶ run ─▶ report ─▶ [pipeline gate]
 3 · Deploy     pick a cloud ─▶ terraform plan + cost ─▶ [apply gate] ─▶ live URL
```

Gated commands never act on the first run. They show what they will do and wait:

```
$ tak change merge 7
== Gate: merge ==
Squash-merge PR 7
  - All required checks passed
Nothing has changed yet. Run `tak approve` to go ahead, or `tak reject` to cancel.

$ tak approve        # merges PR 7
```

| Gate | What you see before you approve |
| --- | --- |
| branch | repo, base branch, new branch name |
| code | your prompt, and the folder and branch the AI agent may edit |
| repo | the GitHub repository to create |
| pr | branch into main, test result and coverage; then Taksha posts its review on the PR |
| merge | PR, diff summary, green checks |
| pipeline | the generated workflow YAML |
| apply | Terraform plan summary and monthly cost |
| destroy | every resource to delete; `tak approve` asks you to type the service name |

Every decision is appended to `.taksha/log.jsonl` (step, who, when, approved or not). A waiting request expires after 30 minutes and can be approved once.

## Quick start

```bash
# 1. Install the CLI
# macOS or Linux:
curl -fsSL https://raw.githubusercontent.com/satyapanigrahy/taksha/main/install.sh | sh
# Windows (PowerShell):
irm https://raw.githubusercontent.com/satyapanigrahy/taksha/main/install.ps1 | iex
# or, once the winget listing is approved:  winget install taksha
# Go developers, any OS:
go install github.com/satyapanigrahy/taksha/cmd/tak@latest

# Later, to update: downloads the latest release from GitHub, checks its
# checksum and replaces tak. No Go, no proxy settings. `tak` tells you
# (once a day) when a newer version is out; TAKSHA_NO_UPDATE_CHECK=1 turns that off.
tak update

tak doctor                  # checks git, gh sign-in, build tools and cloud CLIs; says how to fix gaps
                            # full list with install commands: docs/prerequisites.md

# Describe it in plain English. An AI coding agent writes the code on a
# feature branch, after you approve. Pick the agent with --agent:
#   claude (Claude Code, default) | gemini (Gemini CLI) | codex (OpenAI Codex CLI) | copilot (GitHub Copilot CLI)
# or any other CLI agent as a command line, e.g. --agent "aider --yes --message {prompt}".
# TAKSHA_AGENT sets your default. `tak doctor` shows which agents you have.
tak new orders-api --prompt "Orders API with create, list and get, validation and tests" --github you
tak new orders-api --prompt "Orders API with create and list" --agent gemini
# Leave out the name and Taksha picks one from the prompt (here: employee-service).
# For existing repos the branch name comes from the prompt the same way.
tak new --prompt "Build an employee service that stores leave requests"

# Not sure which command? Just run tak. It asks "new or existing service?",
# asks a few questions, shows the plan, and stops at the gate as usual.
# Every answer is saved as you type it. If you stop part-way (closed window,
# AI agent not signed in), run tak again in the same folder: y continues from
# the same spot, e lets you change answers (say, a clearer prompt), n starts over.
tak

# 2. Scaffold a Spring Boot 3 / Java 21 service
tak new orders-api --group com.example    # code goes on feature/scaffold-orders-api, never straight on main
cd orders-api && mvn verify

# 3. Change an existing service on a new branch
tak change start --repo https://github.com/you/orders-api --base main --ticket PAY-42 --desc "add retry"   # stops at the branch gate
tak approve                 # clones and creates the branch
# or work in a folder already on this computer (base defaults to its current branch):
#   tak change start --path ~/code/orders-api --ticket PAY-42 --desc "add retry"
# In the guided `tak`, option 2 also takes just the service's name and searches this
# computer for it (your home folder first, then every drive after asking; folder names only).
# For a folder, it then asks: 1) work on a feature or fix, or 2) push my branch to GitHub.
#   1) Give a Jira ticket (PAY-42 or its link) and tak reads its summary and description as
#      the agent's prompt (set JIRA_URL, JIRA_EMAIL and JIRA_API_TOKEN, or JIRA_PAT; tak never
#      stores them), or just describe the requirement.
#   2) Same as `tak publish` below.
tak publish --path ~/code/orders-api   # push a feature branch and open a PR, after checking: not on main,
                                       # nothing uncommitted, git identity, gh installed and signed in
                                       # (starts `gh auth login` if not; tak never sees your password),
                                       # remote reachable. No remote: creates a private repo (repo gate).
tak test                    # detects Maven, Gradle, npm, Go, Python, Rust or Make and runs the tests
tak change pr --base main --title "Add retry to payment client"   # runs the tests first; refuses if they fail
tak change merge 7          # checks must be green; stops at the merge gate
tak approve                 # you approve, Taksha merges

# 4. Add a CI/CD pipeline to any repo (Java, Go, Node, Python, Rust or Make)
cd orders-api
tak pipeline                # plans taksha-ci, taksha-security and taksha-release; stops at the pipeline gate
tak approve                 # commits them on feature/taksha-pipeline (never on main), nothing pushed
tak change pr --base main --title "Add CI/CD pipeline"
tak pipeline status         # latest runs; for a failure, the end of its log and a hint
```

| Workflow | What it does |
| --- | --- |
| `taksha-ci.yml` | build and test on every PR and push to main |
| `taksha-security.yml` | dependency review on PRs and CodeQL code scanning (public repos; private ones need GitHub Advanced Security) |
| `taksha-release.yml` | build the Docker image and push it to `ghcr.io/<owner>/<repo>` on main and `v*` tags |

Workflows the repo already has are respected: if `ci.yml` already runs the tests, Taksha skips its own CI (`--force` adds it anyway, `--only ci,release` picks parts).

```
# 5. Deploy to AWS (ECS Fargate, default VPC, no load balancer or NAT: about $13 a month)
aws configure               # once; tak doctor checks terraform and the AWS sign-in
tak deploy --budget-email you@example.com   # terraform plan; stops at the apply gate with the plan and the cost
tak approve                 # applies exactly that plan, then checks the service answers on its public IP
tak destroy                 # stops at the destroy gate; tak approve asks you to type the service name

# ...or to Azure Container Apps or GCP Cloud Run (scale to zero: about $0-5 a month for light use)
az login                    # Azure; tak deploy --cloud azure
gcloud auth application-default login && gcloud config set project <id>   # GCP; tak deploy --cloud gcp
```

| Cloud | Runs on | Address | Default region |
| --- | --- | --- | --- |
| `aws` | ECS Fargate, one task with a public IP | `http://<ip>:<port>` (changes on restart) | us-east-1 |
| `azure` | Container Apps, 0-1 replicas | `https://<name>.<env>.azurecontainerapps.io` | eastus |
| `gcp` | Cloud Run, 0-1 instances; ghcr.io images go through an Artifact Registry remote repository | `https://<name>-<hash>.run.app` | us-central1 |

The Terraform goes to `deploy/<cloud>/` in your repo the first time, so you can review and commit it like any code; Taksha keeps your edits. State stays local and git-ignored.

```
# 6. Approve from a web page instead of the terminal
cd ~/work                   # a service folder, or the folder that holds your services
tak serve                   # prints a private link and opens it: waiting gates with Approve / Reject, and every decision
```

`tak serve` listens on this computer only (127.0.0.1) and needs the secret link it prints in your own terminal, so another machine, another website or an AI agent cannot press its buttons. Approve runs the same `tak approve`, with the same one-time, 30-minute and type-the-name rules; the decision log marks it "(web)".

Other ways to install: download a binary for macOS, Linux or Windows from [Releases](https://github.com/satyapanigrahy/taksha/releases), or, with Go installed, `go install github.com/satyapanigrahy/taksha/cmd/tak@latest`. The script checks the download's SHA-256 checksum before installing.

### As a Claude Code plugin

```
/plugin marketplace add satyapanigrahy/taksha
/plugin install taksha@taksha
```

Then use `/tak-new`, `/tak-change`, `/tak-pipeline`, `/tak-deploy` and `/tak-status`. The plugin's skills teach Claude the gate rules, and its hook blocks force pushes, direct pushes to `main`/`develop`, `gh pr merge`, and `terraform apply`/`destroy`, so a gate cannot be skipped by a prompt.

## Design decisions

- **Plugin first, MCP server later.** All real work lives in the `tak` CLI. The plugin (now) and an MCP server (phase 4) are thin front doors to it.
- **Go** for a single static binary, the same ecosystem as Terraform, `gh` and `kubectl`.
- **No long-lived cloud keys.** CI uses GitHub OIDC; locally Taksha uses your own `aws`, `az` and `gcloud` logins and never stores credentials.
- **Approval is a command, not a prompt:** `tak approve` is a separate step only you take. In Claude Code, type `! tak approve`; if Claude runs it, the hook forces Claude Code to ask you first. The hook also blocks bypass commands.

More in [docs/adr](docs/adr).

## Repository layout

```
.claude-plugin/   plugin.json + marketplace.json
commands/         slash commands (/tak-*)
skills/           approval-gates, lifecycle
hooks/            guardrail hook + tests
cmd/tak/          CLI entry point
internal/         gate, audit, console (tak serve), deploy, pipeline, gitflow, scaffold, run
templates/        service templates (spring-boot)
docs/adr/         architecture decision records
```

## Roadmap

| Phase | Weeks | Done when |
| --- | --- | --- |
| 1 · Core + code | 1-3 | a real PR merged through the gate |
| 2 · Pipeline | 4-5 | a scaffolded service is green in GitHub Actions |
| 3 · Deploy | 6-8 | the same service is live on AWS, Azure and GCP |
| 4 · Launch + MCP | 9-12 | v1.0 tagged, MCP server, demo video |

## Development

```bash
bash test/run-all.sh           # every test suite, with a pass/fail summary
bash test/run-all.sh --quick   # skip the slow Maven template build
go build ./cmd/tak
```

See [test/README.md](test/README.md) for what each suite covers.

## License

[Apache 2.0](LICENSE). The code is open; the name "Taksha" is not covered by the licence, see [TRADEMARKS.md](TRADEMARKS.md).
