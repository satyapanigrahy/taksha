"""Find a repository folder by name (port of internal/locate)."""
import os
import time
from pathlib import Path

_SKIP = {"node_modules", "vendor", "target", "build", "dist", "appdata", "windows", "program files",
         "program files (x86)", "programdata", "$recycle.bin", "system volume information",
         "library", "venv", "__pycache__"}
_SYSTEM_TOP = {"proc", "sys", "dev", "run", "snap", "boot", "usr", "lib", "bin", "sbin", "etc", "var"}


def find(name: str, roots, max_depth: int = 6, timeout: float = 60.0):
    """Return (paths, timed_out): git folders called `name` under roots."""
    end = time.monotonic() + timeout
    found = []
    for root in roots:
        root = os.path.normpath(root)
        base = root.count(os.sep)
        for cur, dirs, _ in os.walk(root):
            if time.monotonic() > end:
                return sorted(set(found)), True
            keep = []
            for d in dirs:
                low = d.lower()
                if d.startswith(".") or low in _SKIP:
                    continue
                if cur == root and low in _SYSTEM_TOP:
                    continue
                keep.append(d)
            if os.path.basename(cur).lower() == name.lower() and (Path(cur) / ".git").exists():
                found.append(cur)
                dirs[:] = []
                continue
            dirs[:] = [] if cur.count(os.sep) - base >= max_depth else keep
    return sorted(set(found)), False


def drives() -> list:
    if os.name != "nt":
        return [os.sep]
    return [f"{c}:\\" for c in map(chr, range(65, 91)) if os.path.exists(f"{c}:\\")]
