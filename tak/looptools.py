"""Read-only tools for the agent loop (port of internal/loop/tools.go)."""
import os
import subprocess
from pathlib import Path

from .loop import Tool

AWS_ALLOWED = {
    "sts": ["get-caller-identity"],
    "rds": ["describe-db-instances", "describe-db-clusters"],
    "sqs": ["list-queues", "get-queue-url", "get-queue-attributes"],
    "sns": ["list-topics", "get-topic-attributes"],
    "elasticache": ["describe-cache-clusters", "describe-replication-groups"],
    "secretsmanager": ["list-secrets", "describe-secret"],
    "s3api": ["list-buckets"],
    "ecs": ["list-clusters", "list-services", "describe-services", "describe-task-definition"],
    "elasticbeanstalk": ["describe-environments", "describe-applications"],
    "ec2": ["describe-vpcs", "describe-subnets", "describe-security-groups"],
}


def aws_allowed_text() -> str:
    return "; ".join(f"{s} ({', '.join(c)})" for s, c in sorted(AWS_ALLOWED.items()))


def run_aws(args: list) -> str:
    """Replaceable in tests."""
    p = subprocess.run(["aws", *args], capture_output=True, text=True, timeout=30)
    if p.returncode:
        raise RuntimeError("aws failed: " + (p.stdout + p.stderr)[-300:])
    return p.stdout


def inside(root, p: str) -> Path:
    p = p or "."
    if os.path.isabs(p):
        raise ValueError("use a path inside the project")
    root_r = Path(root).resolve()
    full = (root_r / p).resolve()
    if full != root_r and root_r not in full.parents:
        raise ValueError("path is outside the project")
    for part in full.relative_to(root_r).parts:
        l = part.lower()
        if (part in (".git", ".taksha") or l.startswith(".env") or l.endswith((".pem", ".key"))
                or "secret" in l or "credential" in l or l == "id_rsa"):
            raise ValueError("that file may hold secrets and is off limits")
    return full


def ask_user(s, a):
    if not a.get("question"):
        raise ValueError("question is empty")
    return s.asker.ask(a["question"], None)


def choose_cloud(s, a):
    while True:
        c = s.asker.ask("Which cloud is this on?", ["AWS", "Azure", "GCP"]).strip().lower()
        if c not in ("aws", "azure", "gcp") or not s.asker.confirm(f"Use {c.upper()} for this run?"):
            continue
        s.cloud = c
        return (f"The person chose {c}." if c == "aws" else
                f"The person chose {c}. Only AWS is supported so far; say so and finish.")


def list_files(s, a):
    full = inside(s.root, a.get("path", ""))
    return "\n".join(sorted(e.name + ("/" if e.is_dir() else "") for e in full.iterdir()
                            if e.name not in (".git", ".taksha")))


def read_file(s, a):
    return inside(s.root, a.get("path", "")).read_bytes()[:20000].decode("utf-8", "replace")


def aws_read(s, a):
    svc, cmd = a.get("service", ""), a.get("command", "")
    if svc not in AWS_ALLOWED:
        raise ValueError(f"service \"{svc}\" is not allowed")
    if cmd not in AWS_ALLOWED[svc]:
        raise ValueError(f"{svc} {cmd} is not allowed (read-only calls only)")
    args = [svc, cmd]
    for f in a.get("args", "").split():
        l = f.lower()
        if l.startswith(("--endpoint-url", "--cli-input", "--profile")) or "://" in l:
            raise ValueError(f"argument \"{f}\" is not allowed")
        args.append(f)
    return run_aws(args + ["--output", "json", "--no-cli-pager"])[:20000]


def default_tools() -> list:
    return [
        Tool("ask_user", 'ask the person a question. args: {"question":"..."}', ask_user),
        Tool("choose_cloud", "ask the person which cloud to use (AWS, Azure or GCP). No args. Required before any cloud tool.", choose_cloud),
        Tool("list_files", 'list files in a folder of the project. args: {"path":"."}', list_files),
        Tool("read_file", 'read a project file (not secrets). args: {"path":"src/app.yaml"}', read_file),
        Tool("aws_read", 'run a read-only AWS CLI call. args: {"service":"rds","command":"describe-db-instances","args":"--region ap-south-1"}. Allowed: '
             + aws_allowed_text(), aws_read, cloud="aws"),
    ]
