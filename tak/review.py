"""Taksha's review comment on a PR (port of internal/review). Informs a human
reviewer; never approves or merges."""
import re
from dataclasses import dataclass, field
from pathlib import Path

_SECRETS = [re.compile(p) for p in (
    r"-----BEGIN [A-Z ]*PRIVATE KEY-----", r"AKIA[0-9A-Z]{16}", r"gh[pousr]_[A-Za-z0-9]{36}",
    r"xox[baprs]-[A-Za-z0-9-]{10,}", r"(?i)(password|secret|api[_-]?key)\s*[:=]\s*[\"'][^\"'\s]{8,}[\"']")]


@dataclass
class Input:
    dir: str
    branch: str
    base: str
    files: list = field(default_factory=list)
    stat: str = ""
    tests: str = ""
    skipped: bool = False
    coverage: str = ""


def check(i: Input) -> list:
    big, secrets = [], []
    for f in i.files:
        p = Path(i.dir) / f
        if not p.is_file():
            continue
        if p.stat().st_size > 1 << 20:
            big.append(f)
            continue
        try:
            text = p.read_text(encoding="utf-8", errors="ignore")
        except OSError:
            continue
        if any(r.search(line) for line in text.splitlines() for r in _SECRETS):
            secrets.append(f)
    out = [(True, "No obvious secrets (private keys, AWS keys, GitHub or Slack tokens, hard-coded passwords)")
           if not secrets else (False, "Possible secrets in: " + ", ".join(secrets) + ". Remove them and rotate the keys before merging")]
    out.append((True, "No files over 1 MB") if not big else (False, "Large files: " + ", ".join(big)))
    out.append((True, "CI workflow present (.github/workflows)") if (Path(i.dir) / ".github/workflows").exists()
               else (False, "No CI workflow in .github/workflows; `tak pipeline` will add one"))
    return out


def comment(i: Input) -> str:
    b = ["### Taksha review\n"]
    if i.skipped:
        b.append("- ⚠️ **Tests:** skipped on purpose (`--skip-tests`)")
    elif i.tests:
        b.append(f"- ✅ **Tests:** passed locally (`{i.tests}`)")
    else:
        b.append("- ⚠️ **Tests:** no known build tool, so none were run")
    if i.coverage:
        b.append(f"- 📊 **Coverage:** {i.coverage}")
    elif not i.skipped and i.tests:
        b.append("- 📊 **Coverage:** not measured for this project type")
    if i.stat:
        b.append(f"- 📝 **Change:** `{i.branch}` into `{i.base}`: {i.stat}")
    b.append("\n**Checks**\n")
    b += [f"- {'✅' if ok else '⚠️'} {t}" for ok, t in check(i)]
    b.append("\n**Next:** a person reviews this PR. Taksha does not approve its own work. When you're happy, "
             "run `tak change merge <number>`: it checks CI and stops at the merge gate for your approval.")
    return "\n".join(b) + "\n"
