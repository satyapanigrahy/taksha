# Handoff: where Taksha stands (2026-12-01)

For a fresh session to pick up without re-reading the history. Rules are in `CLAUDE.md`.

## Current version
- Latest release: **v0.3.12**. PR #36 (stop a PR with no changes before the gate) is merged but untagged. **v0.3.13** is next; Satya pushes tags.
- Windows retest of `employee-service` (option 2 → 2) on the latest release is still due from Satya.

## Integration catalog in the guided flow (2026-12-10)
`clarify` (cmd/tak/clarify.go) now uses `internal/catalog`: `Detect` matches the prompt to integrations (keywords in `catalog/match.go`), tak confirms ("This looks like ... Right?"), asks that integration's questions (`?` shows where to find the answer), and adds the answers plus Spring dependencies/properties/env/permissions to the agent prompt. A technology or cloud not in the catalog (oracle, rabbitmq...) prints a message and ends before anything is created. `tak integrations [cloud]` lists them. Matching is keyword based; an LLM classifier is a later fallback.

## Release steps
1. Work on a feature branch; `bash test/run-all.sh --quick` must pass; open the PR with `gh api repos/satyapanigrahy/taksha/pulls` (GraphQL is blocked in cloud sessions). Satya merges.
2. Satya tags: `git switch main && git pull origin main && git tag vX.Y.Z && git push origin vX.Y.Z`. The release workflow runs GoReleaser and warms the Go module mirror.
3. Users run `tak update` (or `go install ...@vX.Y.Z`).
4. winget is **opt-in**: the release only pushes manifests to the fork branch `taksha-<version>`. To send a version to Microsoft, run Actions → winget → Run workflow with the version. Only microsoft/winget-pkgs#492315 (0.1.2) is open; a weekly scheduled task reports on it.

## Open issues (private tester repo ritvijlabs/tak-tester, see FINDINGS.md)
- **T-03**: the 5th wrong answer to one question ends the run. By design for scripts; consider no limit at a terminal.
- **T-08**: `taksha-security.yml` is added to private repos, where its jobs always skip. Skip it for private repos or say so at the pipeline gate.
- Not yet verified for real: generated workflows on real GitHub Actions; `tak deploy`/`destroy` on real AWS, Azure and GCP.
- After each release run `go run ./cmd/taktest -tak ../taksha` in tak-tester and log anything new.

## Prompt start (2026-12-06, PR pending)
`tak` first asks "Choose 1 or 2, or describe what you want". A description goes to the agent read-only (`agent.Query`), which returns the footprint JSON (`internal/footprint`). **Connect-only (Satya, 2026-12-13): tak never creates cloud resources.** The agent lists only the existing resources to connect to (asked as name or ARN) plus `needs` (access the cloud team must grant, shown as one line and added to the plan). No create options. A rules classifier is planned later as an offline fallback.

## Cloud resources plan
Plan: https://claude.ai/artifact/BF7FWzixMce68be6yvSvyo. One `taksha.yaml` spec, `tak add/remove/resources`, a Terraform module per kind and cloud, created under the existing apply gate, plus a new `data` gate for deletes and replaces. Four phases: foundation, postgres + bucket + secret, queue/topic/cache/nosql + guided flow, polish.

Open questions for Satya (he has not answered; recommendations in brackets):
1. Spec format: YAML subset or JSON [YAML subset].
2. First kinds [postgres, bucket, secret].
3. Remote state [tak creates the state bucket behind its own gate].
4. Default regions [US default, India regions as an option].
5. Should the coding agent add resources [suggest only].
6. Test accounts on AWS, Azure and GCP (needed by phase 2).

If Satya says "go with your recommendations", start phase 1: remote state, the `taksha.yaml` parser, `tak add/remove/resources`, the module framework, the `data` gate.

## Agentic tak
Step 1 (read-only loop) is `tak agent`, see docs/AGENT.md. Next: write tools behind gates, then `tak mcp`.

## Next steps
1. Tag v0.3.13 and retest on Windows.
2. Fix T-08.
3. Cloud resources phase 1 once Satya answers.
4. Phase 4 (MCP server) and launch.
