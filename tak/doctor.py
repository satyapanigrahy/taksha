"""`tak doctor`: what is missing before tak can work (port of internal/doctor)."""
import os
import shutil
import subprocess
from dataclasses import dataclass
from pathlib import Path

from . import agent, project

REQUIRED, OPTIONAL = "required", "optional"


@dataclass
class Check:
    name: str
    level: str
    ok: bool = False
    info: str = ""
    fix: str = ""


def _out(cmd, cwd):
    try:
        p = subprocess.run(cmd, cwd=cwd, capture_output=True, text=True, timeout=30)
        return p.returncode == 0, (p.stdout + p.stderr).strip()
    except (OSError, subprocess.TimeoutExpired):
        return False, ""


def run(directory, which=shutil.which, output=None) -> list:
    output = output or (lambda cmd: _out(cmd, directory))
    cs = []

    def tool(name, level, fix, *ver):
        c = Check(name, level)
        if not which(name):
            c.fix = fix
            cs.append(c)
            return False
        c.ok = True
        if ver:
            ok, v = output([name, *ver])
            if ok and v:
                c.info = v.splitlines()[0]
        cs.append(c)
        return True

    if tool("git", REQUIRED, "install git: https://git-scm.com/downloads (Windows: winget install Git.Git; macOS: brew install git), then open a new terminal", "--version"):
        _, n = output(["git", "config", "user.name"])
        _, e = output(["git", "config", "user.email"])
        c = Check("git identity", REQUIRED, bool(n and e))
        if c.ok:
            c.info = f"{n} <{e}>"
        else:
            c.fix = 'run: git config --global user.name "Your Name" && git config --global user.email you@example.com'
        cs.append(c)
    if tool("gh", REQUIRED, "install the GitHub CLI: https://cli.github.com (Windows: winget install GitHub.cli; macOS: brew install gh), then open a new terminal", "--version"):
        ok, _ = output(["gh", "auth", "status"])
        c = Check("gh sign-in", REQUIRED, ok)
        if ok:
            c.info = "signed in"
        else:
            c.fix = "run: gh auth login (it opens your browser; tak never sees your password)"
        cs.append(c)
    p = project.detect(directory)
    if p:
        b = p[1][0]
        ok = (Path(directory) / b).exists() if b.startswith("./") else bool(which(b))
        c = Check(f"build tool ({p[0]})", REQUIRED, ok)
        if ok:
            c.info = " ".join(p[1])
        else:
            c.fix = f"install {b} so `tak test` can run {' '.join(p[1])}"
        cs.append(c)
    if (Path(directory) / ".git").exists():
        ok, _ = output(["git", "check-ignore", "-q", ".taksha/pending.json"])
        c = Check(".taksha ignored by git", REQUIRED, ok)
        if ok:
            c.info = "pending approvals and the audit log stay out of commits"
        else:
            c.fix = "add `.taksha/` to .gitignore so approval files are never committed"
        cs.append(c)
    cs.append(_agent_check(which))
    tool("docker", OPTIONAL, "needed for deploy: https://docs.docker.com/get-docker/", "--version")
    tool("terraform", OPTIONAL, "needed for deploy: https://developer.hashicorp.com/terraform/install", "version")
    tool("aws", OPTIONAL, "needed to deploy to AWS: https://aws.amazon.com/cli/", "--version")
    tool("az", OPTIONAL, "needed to deploy to Azure: https://aka.ms/installazurecli")
    tool("gcloud", OPTIONAL, "needed to deploy to GCP: https://cloud.google.com/sdk/docs/install")
    return cs


def _agent_check(which) -> Check:
    c = Check("AI coding agent (for --prompt)", OPTIONAL)
    found = agent.installed(which)
    v = os.environ.get(agent.ENV, "").split()
    if v and which(v[0]) and v[0] not in " ".join(found):
        found.append(f"{v[0]} (from {agent.ENV})")
    if found:
        c.ok, c.info = True, ", ".join(found) + "; pick one with --agent"
        return c
    c.fix = "install any one of these:\n          " + "\n          ".join(f"{p.label}: {p.install}" for p in agent.PRESETS)
    return c


def report(out, cs) -> int:
    failed = 0
    for c in cs:
        if c.ok:
            out(f"  ok    {c.name}" + (f": {c.info}" if c.info else ""))
        elif c.level == REQUIRED:
            failed += 1
            out(f"  FAIL  {c.name}: {c.fix}")
        else:
            out(f"  skip  {c.name} (optional): {c.fix}")
    out("\nReady. Everything tak needs is here." if not failed else
        f"\n{failed} required check(s) failed. Fix them and run `tak doctor` again.")
    return failed
