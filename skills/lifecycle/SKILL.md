---
name: lifecycle
description: The Taksha service lifecycle (code, pipeline, deploy). Use when the user wants to build a new service, change an existing one, set up CI/CD, or deploy to AWS, Azure or GCP.
---

# Taksha lifecycle

Taksha takes one service through three stages. Each ends at a human gate (see the `approval-gates` skill).

1. **Code** (`/tak-new`, `/tak-change`): scaffold a new service from a template, or clone an existing repo at a base branch, cut a feature branch, change it, open a PR, loop on review, merge on approval.
2. **Pipeline** (`/tak-pipeline`): `tak pipeline` adds CI, security and image-release workflows on a feature branch (pipeline gate), then `tak change pr`; `tak pipeline status` reports runs and failure logs.
3. **Deploy** (`/tak-deploy`): `tak deploy --cloud aws|azure|gcp` to ECS Fargate, Azure Container Apps or GCP Cloud Run; Terraform plan, apply gate with cost, live check, `tak destroy` when done.

Always start by checking `tak version`. If `tak` is missing, tell the user to install it:

```bash
curl -fsSL https://raw.githubusercontent.com/satyapanigrahy/taksha/main/install.sh | sh
```

On Windows (PowerShell):

```powershell
irm https://raw.githubusercontent.com/satyapanigrahy/taksha/main/install.ps1 | iex
```

Then run `tak doctor` and fix any FAIL line it reports before starting; optional cloud CLIs only matter for deploy.

Use `tak status` to find where a service is. Keep the user informed in short, plain updates and name the next step after each stage.
