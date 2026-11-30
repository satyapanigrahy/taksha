---
description: Deploy the service to AWS (ECS Fargate) with Terraform, behind the apply gate; or remove it with tak destroy
---

Work in the root of the service's repository. Today Taksha deploys to AWS; Azure Container Apps and GCP Cloud Run come next.

1. Check `tak doctor`: `terraform` and `aws` must be installed, and `aws sts get-caller-identity` must work (`aws configure` or `aws sso login`).
2. The image must exist in a registry. With `taksha-release.yml` (from `tak pipeline`) it is `ghcr.io/<owner>/<repo>:latest` after the first merge to main. For a private ghcr.io package, make it public or pass a Secrets Manager secret (see `deploy/aws/variables.tf`).
3. Run `tak deploy` (options: `--region`, `--image`, `--port`, `--cpu`, `--memory`, `--budget-email you@example.com` for a $10/month budget alert). It writes Terraform to `deploy/aws/` the first time, runs `terraform plan` and stops at the **apply** gate with the account, plan summary and monthly cost (about $13 for the default size).
4. Show the user the gate and ask them to approve by typing `! tak approve`. Never run `tak approve` yourself. Taksha applies exactly the approved plan, then finds the task's public IP and checks the health path (`/actuator/health` for Java, else `/`).
5. Suggest committing `deploy/aws/` with `tak change pr` so the infrastructure is reviewed like code. Terraform state stays local and git-ignored.
6. To stop paying: `tak destroy`. It plans the removal and stops at the **destroy** gate; `tak approve` asks the user to type the service name.

Never run `terraform apply` or `terraform destroy` directly; the guardrail hook blocks them.
