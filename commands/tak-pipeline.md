---
description: Generate a CI/CD pipeline for a new service, or run and report on an existing one (phase 2)
---

Pipeline support arrives in phase 2 of the Taksha roadmap.

For now, tell the user:
- New services already include `.github/workflows/ci.yml` (build, test, Docker build).
- Phase 2 adds generated `ci.yml`, `security.yml`, `release.yml` and `deploy.yml` from reusable workflows, plus `tak pipeline run` to trigger and explain failures.

Offer to show the existing `ci.yml` or run `gh workflow run ci` on a feature branch if they want a run now (not gated, it changes nothing).
