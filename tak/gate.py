"""Human approval gates (port of internal/gate).

Every step that changes something outside the working copy passes a gate. A
gated command does not act on the first run: it shows what it will do, saves
.taksha/pending.json and stops (exit code 3). The human runs `tak approve` to
carry it out once, or `tak reject`. A real terminal gets an inline y/n instead.
"""
from __future__ import annotations

import json
import os
import secrets
import time
from calendar import timegm
from dataclasses import asdict, dataclass, field
from pathlib import Path
from typing import Callable, Optional

from . import audit

TTL_SECONDS = 30 * 60


class Pending(Exception):
    """A step is waiting for `tak approve`."""


class Declined(Exception):
    """A person answered no at a gate in the terminal."""


class NoPending(Exception):
    """Nothing is waiting for approval."""


@dataclass
class Request:
    step: str
    title: str
    ref: str = ""
    details: list = field(default_factory=list)
    confirm: str = ""  # must be typed at `tak approve` (e.g. the service name before a destroy)


def _path(root) -> Path:
    return Path(root) / ".taksha" / "pending.json"


def _epoch(v) -> float:
    """`created` is an RFC 3339 UTC string; a plain number is also accepted."""
    if isinstance(v, (int, float)):
        return float(v)
    return float(timegm(time.strptime(v[:19], "%Y-%m-%dT%H:%M:%S")))


def load(root) -> dict:
    """The pending request under root: {id, request, args, dir, created}."""
    f = _path(root)
    try:
        p = json.loads(f.read_text(encoding="utf-8"))
    except FileNotFoundError:
        raise NoPending("nothing is waiting for approval")
    except ValueError as e:
        raise ValueError(f"reading pending approval: {e}")
    if time.time() - _epoch(p["created"]) > TTL_SECONDS:
        f.unlink(missing_ok=True)
        raise NoPending(f"the pending {p['request']['step']} request expired after 30m0s; run the step again")
    return p


def approve(root, typed: str = "") -> dict:
    p = load(root)
    want = p["request"].get("confirm", "")
    if want and typed != want:
        raise ValueError(f"confirmation did not match \"{want}\"; nothing was changed")
    _path(root).unlink()
    r = p["request"]
    audit.write(root, r["step"], r["title"], True, ref=r.get("ref", ""))
    return p


def reject(root) -> dict:
    p = load(root)
    _path(root).unlink()
    r = p["request"]
    audit.write(root, r["step"], r["title"], False, ref=r.get("ref", ""))
    return p


class Gate:
    def __init__(self, root, out=print, args=None, auto_approve=False,
                 prompt: Optional[Callable[[Request], bool]] = None, approved: Optional[dict] = None):
        self.root = Path(root)
        self.out = out
        self.args = list(args or [])
        self.auto_approve = auto_approve  # only in dev environments
        self.prompt = prompt              # set only when stdin is a real terminal
        self._approved = approved         # set by `tak approve` for the re-run it starts

    def with_approval(self, p: dict) -> "Gate":
        return Gate(self.root, self.out, self.args, self.auto_approve, self.prompt, p)

    def approved_ref(self, step: str) -> str:
        a = self._approved
        return a["request"].get("ref", "") if a and a["request"]["step"] == step else ""

    def _show(self, r: Request) -> None:
        self.out(f"\n== Gate: {r.step} ==\n{r.title}")
        for d in r.details:
            self.out(f"  - {d}")

    def ask(self, r: Request) -> None:
        """Return if the step may go ahead now; otherwise raise Pending or Declined."""
        a = self._approved
        if a and a["request"]["step"] == r.step and a["request"].get("ref", "") == r.ref:
            self._approved = None  # one approval, one step
            return
        if self.auto_approve and not r.confirm:
            self.out(f"Gate {r.step} auto-approved (--yes, dev only): {r.title}")
            audit.write(self.root, r.step, r.title, True, "auto (--yes)", r.ref)
            return
        if self.prompt is not None:
            self._show(r)
            yes = self.prompt(r)
            audit.write(self.root, r.step, r.title, yes, audit.user() + " (terminal)", r.ref)
            if not yes:
                raise Declined("stopped at the gate; nothing was changed")
            return
        p = {"id": secrets.token_hex(4), "request": asdict(r), "args": self.args,
             "dir": os.getcwd(), "created": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime())}
        f = _path(self.root)
        f.parent.mkdir(parents=True, exist_ok=True)
        f.write_text(json.dumps(p, indent=2), encoding="utf-8")
        f.chmod(0o600)
        self._show(r)
        self.out("\nNothing has changed yet. Run `tak approve` to go ahead, or `tak reject` to cancel.")
        raise Pending("waiting for approval")
