"""`tak update` and the daily "newer version" notice.

tak is a Python package now, so updating means installing the latest GitHub
release tag with pip (no binaries to replace)."""
import json
import os
import subprocess
import sys
import time
import urllib.error
import urllib.request
from pathlib import Path

REPO = "https://github.com/satyapanigrahy/taksha"


class _NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, *a, **k):
        return None


def latest(base: str = None, timeout: float = 10) -> str:
    """Latest release tag, read from the /releases/latest redirect."""
    base = (base or os.environ.get("TAK_DOWNLOAD_URL") or REPO + "/releases").rstrip("/")
    op = urllib.request.build_opener(_NoRedirect)
    try:
        op.open(base + "/latest", timeout=timeout)
    except urllib.error.HTTPError as e:
        loc = e.headers.get("Location", "")
        if e.code // 100 == 3 and loc.rsplit("/", 1)[-1].startswith("v"):
            return loc.rsplit("/", 1)[-1]
        raise RuntimeError(f"could not tell the latest release (HTTP {e.code} from {base}/latest)")
    except (urllib.error.URLError, OSError) as e:
        raise RuntimeError(f"could not reach GitHub: {e}")
    raise RuntimeError("could not tell the latest release")


def _parse(v: str):
    v = v.lstrip("v")
    for sep in "-+":
        v = v.split(sep)[0]
    p = v.split(".")
    if len(p) < 3:
        return None
    try:
        return tuple(int(x) for x in p[:3])
    except ValueError:
        return None


def newer(tag: str, current: str) -> bool:
    if current in ("", "dev"):
        return False
    a, b = _parse(tag), _parse(current)
    return bool(a and b and a > b)


def notice(current: str, cache_file=None, fetch=latest) -> str:
    if os.environ.get("TAKSHA_NO_UPDATE_CHECK") or current == "dev":
        return ""
    f = Path(cache_file) if cache_file else Path(os.environ.get("XDG_CACHE_HOME") or Path.home() / ".cache") / "taksha" / "latest.json"
    c = {}
    try:
        c = json.loads(f.read_text())
    except (OSError, ValueError):
        pass
    if time.time() - c.get("checked", 0) > 86400:
        try:
            c = {"tag": fetch(timeout=3), "checked": time.time()}
        except Exception:
            return ""
        try:
            f.parent.mkdir(parents=True, exist_ok=True)
            f.write_text(json.dumps(c))
        except OSError:
            pass
    if newer(c.get("tag", ""), current):
        return f"tak {c['tag'].lstrip('v')} is available (you have {current}). Run `tak update` to install it."
    return ""


def update(current: str, out=print, run=subprocess.run, fetch=latest) -> int:
    tag = fetch()
    if not newer(tag, current):
        out(f"tak {current} is the latest.")
        return 0
    out(f"Installing tak {tag.lstrip('v')} (you have {current})...")
    p = run([sys.executable, "-m", "pip", "install", "--upgrade", f"git+{REPO}@{tag}"])
    if p.returncode:
        out("The install did not finish. Try: pipx install --force git+" + REPO + "@" + tag)
        return 1
    out("Updated. Run `tak version` to check.")
    return 0
