---
description: Deploy the service to AWS (ECS Fargate), Azure (Container Apps) or GCP (Cloud Run) with Terraform, behind the apply gate; or remove it with tak destroy
---

Work in the root of the service's repository. Ask the user which cloud if they have not said: `aws` (the default), `azure` or `gcp`.

1. Check `tak doctor`: `terraform` must be installed, plus the cloud's CLI, signed in:
   - aws: `aws sts get-caller-identity` works (`aws configure` or `aws sso login`).
   - azure: `az account show` works (`az login`); Taksha uses that subscription.
   - gcp: `gcloud config get-value project` is set and `gcloud auth application-default login` has been run (Terraform uses those credentials).
2. The image must exist in a registry. With `taksha-release.yml` (from `tak pipeline`) it is `ghcr.io/<owner>/<repo>:latest` after the first merge to main. Make the ghcr.io package public, or pass a public `--image`. On AWS a private package can use a Secrets Manager secret (see `deploy/aws/variables.tf`).
3. Run `tak deploy --cloud <cloud>` (options: `--region`, `--image`, `--port`, `--cpu`, `--memory`, and on AWS `--budget-email you@example.com` for a $10/month budget alert). It writes Terraform to `deploy/<cloud>/` the first time, runs `terraform plan` and stops at the **apply** gate with the account, plan summary and cost: about $13 a month on AWS for the default size; Azure and GCP scale to zero, about $0-5 a month for light use.
4. Show the user the gate and ask them to approve by typing `! tak approve`. Never run `tak approve` yourself. Taksha applies exactly the approved plan, then checks the health path (`/actuator/health` for Java, else `/`): on AWS at the task's public IP, on Azure and GCP at the HTTPS address the cloud gives it.
5. Suggest committing `deploy/<cloud>/` with `tak change pr` so the infrastructure is reviewed like code. Terraform state stays local and git-ignored.
6. To stop paying: `tak destroy --cloud <cloud>`. It plans the removal and stops at the **destroy** gate; `tak approve` asks the user to type the service name.

Never run `terraform apply` or `terraform destroy` directly; the guardrail hook blocks them.
