"""Append-only audit log (port of internal/audit)."""
import json
import os
import time
from pathlib import Path


def user() -> str:
    u = next((os.environ[k] for k in ("TAKSHA_USER", "USER", "USERNAME") if os.environ.get(k)), "unknown")
    via = os.environ.get("TAKSHA_VIA")
    return f"{u} ({via})" if via else u


def write(root, step: str, summary: str, approved: bool, by: str = "", ref: str = "") -> None:
    d = Path(root) / ".taksha"
    d.mkdir(parents=True, exist_ok=True)
    e = {"time": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime()), "step": step, "summary": summary,
         "approved": approved, "by": by or user()}
    if ref:
        e["ref"] = ref
    with open(d / "log.jsonl", "a", encoding="utf-8") as f:
        f.write(json.dumps(e, separators=(",", ":")) + "\n")
