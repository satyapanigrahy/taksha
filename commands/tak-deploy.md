---
description: Deploy a service to AWS (ECS Fargate), Azure (Container Apps) or GCP (Cloud Run) with Terraform (phase 3)
---

Multi-cloud deploy arrives in phase 3 of the Taksha roadmap.

For now, explain the planned flow: pick a cloud, region and environment; Taksha checks prerequisites, runs `terraform plan`, shows a summary and a cost estimate, and applies only after the **apply** gate (`tathastu`). `tak destroy` will need the service name typed in full.

Never run `terraform apply` or `terraform destroy` directly; the guardrail hook blocks them.
