# What tak needs on your computer

Run `tak doctor` in any folder. It checks everything below and prints the fix for anything missing.

## Always needed

| What | Why | Windows | macOS | Linux |
| --- | --- | --- | --- | --- |
| **tak** | the CLI itself | `irm https://raw.githubusercontent.com/satyapanigrahy/taksha/main/install.ps1 \| iex` | `curl -fsSL https://raw.githubusercontent.com/satyapanigrahy/taksha/main/install.sh \| sh` | same as macOS |
| **Git** | branches, commits | `winget install Git.Git` | `xcode-select --install` or `brew install git` | `sudo apt install git` (or your distro's package) |
| **Your git name and email** | every commit needs an author | `git config --global user.name "Your Name"` then `git config --global user.email you@example.com` | same | same |

Update tak later with `tak update` (downloads from GitHub and checks the checksum).

## To push to GitHub and open PRs

| What | Why | Windows | macOS | Linux |
| --- | --- | --- | --- | --- |
| **GitHub CLI (`gh`)** | creates repositories, opens PRs, reads checks | `winget install GitHub.cli` | `brew install gh` | https://github.com/cli/cli/blob/trunk/docs/install_linux.md |
| **Signed in to GitHub** | gh acts as your own account | `gh auth login` (opens your browser; tak never sees your password) | same | same |

After installing on Windows, **open a new terminal window** so the new program is found.

Not needed to only work locally: `tak new <name> --local` and changes in a folder work without GitHub.

## To let an AI coding agent write the code (`--prompt`)

Any one of these, signed in once by running it in a terminal:

| Agent | Install | Sign in |
| --- | --- | --- |
| Claude Code (default) | `npm install -g @anthropic-ai/claude-code` | run `claude`, then `/login` |
| Gemini CLI | `npm install -g @google/gemini-cli` | run `gemini` |
| Codex CLI | `npm install -g @openai/codex` | run `codex` |
| GitHub Copilot CLI | `npm install -g @github/copilot` | run `copilot` |

These need **Node.js** (`winget install OpenJS.NodeJS.LTS`, `brew install node`).

## To build and test the service

The build tool of the project. For the services `tak new` creates (Spring Boot 3), that is:

| What | Windows | macOS | Linux |
| --- | --- | --- | --- |
| **Java 21 (JDK)** | `winget install Microsoft.OpenJDK.21` | `brew install openjdk@21` | `sudo apt install openjdk-21-jdk` |
| **Maven** | `winget install Apache.Maven` (or use `mvnw` if the project has it) | `brew install maven` | `sudo apt install maven` |

Other projects: Gradle, npm/yarn/pnpm, Go, Python, Rust or Make, whichever the repo uses.

## Optional: Jira tickets as the prompt

Set these in your environment (tak only reads tickets and never stores the token):

- Jira Cloud: `JIRA_URL` (e.g. `https://yourcompany.atlassian.net`), `JIRA_EMAIL`, `JIRA_API_TOKEN` (create one at https://id.atlassian.com/manage-profile/security/api-tokens)
- Jira Server / Data Center: `JIRA_URL` and `JIRA_PAT`

On Windows: `setx JIRA_URL https://yourcompany.atlassian.net` (and the others), then open a new terminal.

## Only for deploying (`tak deploy`)

| What | Needed for | Install |
| --- | --- | --- |
| **Docker** | building the container image | https://docs.docker.com/get-docker/ |
| **Terraform** | creating the cloud resources | `winget install Hashicorp.Terraform`, `brew install terraform` |
| **AWS CLI**, signed in (`aws configure` or `aws sso login`) | AWS | `winget install Amazon.AWSCLI`, `brew install awscli` |
| **Azure CLI**, signed in (`az login`) | Azure | `winget install Microsoft.AzureCLI`, `brew install azure-cli` |
| **Google Cloud CLI**, signed in (`gcloud auth login` and `gcloud auth application-default login`) | GCP | https://cloud.google.com/sdk/docs/install |
