"""Branch names that follow the repo's convention (port of cmd/tak/branchname.go)."""
import re

PREFIXES = {"feature", "bugfix", "fix", "hotfix", "release", "chore", "docs", "refactor", "test"}
ALIAS = {"feat": "feature", "features": "feature", "bug": "bugfix", "bugs": "bugfix", "patch": "hotfix",
         "doc": "docs", "tests": "test", "refactoring": "refactor"}
MAX_SLUG = 50


def repo_prefix(branches) -> str:
    n = {}
    for b in branches:
        p, sep, _ = b.partition("/")
        if sep and p:
            n[p.lower()] = n.get(p.lower(), 0) + 1
    return sorted(n, key=lambda p: (-n[p], p))[0] if n else ""


def repo_has(branches, prefix) -> bool:
    return any(b.partition("/")[1] and b.partition("/")[0].lower() == prefix.lower() for b in branches)


def _digits(s) -> bool:
    return s.isdigit() and s.isascii()


def suggest(v: str, existing) -> str:
    v = v.strip()
    prefix, rest = "", v
    p, sep, r = v.partition("/")
    if sep:
        lp = p.strip().lower()
        if lp in PREFIXES or repo_has(existing, lp):
            prefix, rest = lp, r
        elif lp in ALIAS:
            prefix, rest = ALIAS[lp], r
    if not prefix:
        prefix = repo_prefix(existing) or "feature"
    words = re.sub(r"[^A-Za-z0-9]+", " ", rest).split()
    for i, w in enumerate(words):
        if i + 1 < len(words) and len(w) >= 2 and w == w.upper() and _digits(words[i + 1]) and not _digits(w):
            continue
        if _digits(w) and i > 0 and words[i - 1] == words[i - 1].upper() and not _digits(words[i - 1]) and len(words[i - 1]) >= 2:
            continue
        words[i] = w.lower()
    slug = "-".join(words)
    if len(slug) > MAX_SLUG:
        slug = slug[:MAX_SLUG]
        i = slug.rfind("-")
        if i > 10:
            slug = slug[:i]
        slug = slug.strip("-")
    return f"{prefix}/{slug}" if slug else ""
