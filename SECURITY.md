# Security

Please report vulnerabilities privately through GitHub's "Report a vulnerability" (Security tab) rather than a public issue.

Taksha's own rules:
- It never stores credentials. It uses your `gh`, `aws`, `az` and `gcloud` logins, and GitHub OIDC in CI.
- It never pushes to protected branches, force-pushes, merges or applies infrastructure without a human gate.
- Secrets belong in the cloud's secret store, never in code, Terraform state, prompts or commit messages.
