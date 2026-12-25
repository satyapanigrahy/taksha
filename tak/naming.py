"""Names for services and branches from plain text (port of internal/naming)."""
import re

_FILLER = set(("a an the to for of and or with that which who in on at by as from into onto this these those "
               "it its is are be been should must can could would will shall please i we you me my our your us "
               "so all any some each every also just only very new simple basic small little quick "
               "rest restful crud http json spring boot java go golang python node js typescript "
               "using use uses via based where when then than").split())
_VERBS = set(("build create make write add implement develop generate scaffold set setup "
              "want need like give provide expose return returns manage manages managing handle handles "
              "store stores storing support supports change update fix refactor improve").split())
_KINDS = {"service": "service", "microservice": "service", "api": "api", "app": "app",
          "backend": "service", "server": "service", "worker": "worker", "gateway": "gateway"}


def words(s: str) -> list:
    return re.findall(r"[a-z0-9]+", s.lower())


def _meaningful(w: str) -> bool:
    return w not in _FILLER and w not in _VERBS and w not in _KINDS


def _clip(s: str, n: int) -> str:
    if len(s) <= n:
        return s
    s = s[:n]
    i = s.rfind("-")
    if i > 0:
        s = s[:i]
    return s.strip("-")


def _first(ws, n):
    return [w for w in ws if _meaningful(w)][:n]


def service(prompt: str) -> str:
    ws = words(prompt)
    for i, w in enumerate(ws):
        kind = _KINDS.get(w)
        if not kind:
            continue
        before, j = [], i - 1
        while j >= 0 and len(before) < 2 and _meaningful(ws[j]):
            before.insert(0, ws[j])
            j -= 1
        before = before or _first(ws, 2)
        return _clip("-".join(before + [kind]), 30) if before else ""
    m = _first(ws, 2)
    return _clip("-".join(m + ["service"]), 30) if m else ""


def branch(ticket: str, prompt: str) -> str:
    keep = [w for w in words(prompt) if w not in _FILLER][:5]
    slug = _clip("-".join(keep), 40)
    t = "-".join(words(ticket))
    if t and slug:
        return f"feature/{t}-{slug}"
    return "feature/" + (t or slug) if (t or slug) else ""
