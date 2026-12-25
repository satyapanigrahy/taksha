"""`tak serve`: a local web page to approve or reject pending gates (port of
internal/console). Loopback only, behind a secret link; the coding agent
cannot reach it (the guard hook blocks it)."""
import hmac
import html
import http.cookies
import json
import secrets
import threading
import time
import urllib.parse
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from importlib import resources
from pathlib import Path

from . import gate as gatemod

COOKIE = "taksha_console"


def new_token() -> str:
    return secrets.token_hex(16)


def loopback(addr: str) -> bool:
    host = addr.rsplit(":", 1)[0].strip("[]")
    return host in ("localhost", "127.0.0.1", "::1")


def ago(secs: float) -> str:
    if secs < 60:
        return "just now"
    if secs < 3600:
        return f"{int(secs // 60)} min ago"
    if secs < 48 * 3600:
        return f"{int(secs // 3600)} h ago"
    return f"{int(secs // 86400)} days ago"


class Job:
    def __init__(self, folder, action, title):
        self.id, self.folder, self.action, self.title = new_token()[:12], folder, action, title
        self.started, self.done, self.err, self.out = time.time(), False, "", []


class Console:
    """State and actions; `Handler` is the HTTP face."""

    def __init__(self, root, token, addr, run):
        self.root, self.token, self.addr, self.run = Path(root), token, addr, run
        self.jobs, self.busy, self.lock = {}, False, threading.Lock()

    # -- helpers -----------------------------------------------------
    def secret(self, v: str) -> bool:
        return bool(self.token) and hmac.compare_digest(v.encode(), self.token.encode())

    def host_ok(self, host: str) -> bool:
        if host == self.addr:
            return True
        port = self.addr.rsplit(":", 1)[-1]
        return host in (f"localhost:{port}", f"127.0.0.1:{port}", f"[::1]:{port}")

    def folders(self) -> list:
        names = ["."]
        for e in sorted(self.root.iterdir()) if self.root.is_dir() else []:
            if e.is_dir() and not e.name.startswith(".") and (e / ".taksha").is_dir():
                names.append(e.name)
        return names

    def state(self) -> dict:
        folders, decisions = [], []
        for name in self.folders():
            d = self.root / name
            if name == "." and not (d / ".taksha").exists():
                continue
            f = {"name": name, "branch": _branch(d), "pending": None, "problem": ""}
            try:
                f["pending"] = gatemod.load(d)
            except gatemod.NoPending:
                pass
            except Exception as e:
                f["problem"] = str(e)
            folders.append(f)
            try:
                for line in (d / ".taksha" / "log.jsonl").read_text(encoding="utf-8").splitlines():
                    try:
                        e = json.loads(line)
                        e["folder"] = name
                        decisions.append(e)
                    except ValueError:
                        pass
            except OSError:
                pass
        decisions.sort(key=lambda e: e.get("time", ""), reverse=True)
        with self.lock:
            jobs = sorted(self.jobs.values(), key=lambda j: -j.started)[:5]
        return {"root": str(self.root), "folders": folders, "decisions": decisions[:30], "jobs": jobs, "busy": self.busy}

    # -- the decision ------------------------------------------------
    def decide(self, form: dict):
        """Return ('job', id) or ('msg', text)."""
        name, id_, action = form.get("folder", ""), form.get("id", ""), form.get("action", "")
        if action not in ("approve", "reject"):
            raise ValueError("unknown action")
        if name not in self.folders():
            raise ValueError("unknown folder")
        d = self.root / name
        try:
            p = gatemod.load(d)
        except Exception:
            p = None
        if not p or p["id"] != id_:
            return "msg", "That request is no longer waiting (it was decided, replaced or expired). Nothing was changed."
        typed = form.get("confirm", "").strip()
        want = p["request"].get("confirm", "")
        if action == "approve" and want and typed != want:
            return "msg", f'Type "{want}" exactly to approve this step. Nothing was changed.'
        with self.lock:
            if self.busy:
                return "msg", "Another approved step is still running. Wait for it to finish."
            j = Job(name, action, p["request"]["title"])
            self.jobs[j.id], self.busy = j, True

        def work():
            try:
                self.run(str(d), [action], typed + "\n", lambda s: j.out.append(s))
            except Exception as e:
                j.err = str(e)
            with self.lock:
                j.done, self.busy = True, False
        threading.Thread(target=work, daemon=True).start()
        return "job", j.id

    # -- html --------------------------------------------------------
    def page(self, message="", job=None, refresh=0) -> str:
        e = html.escape
        st = self.state()
        css = resources.files("tak").joinpath("data", "console.css").read_text(encoding="utf-8")
        h = ['<!doctype html><html lang="en"><head><meta charset="utf-8">'
             '<meta name="viewport" content="width=device-width, initial-scale=1">']
        waiting = any(f["pending"] for f in st["folders"])
        refresh = refresh if (job or not waiting) else 0
        if refresh:
            h.append(f'<meta http-equiv="refresh" content="{refresh}">')
        h.append(f"<title>Taksha console</title><style>{css}</style></head><body><main>")
        h.append(f'<header><h1>Taksha console</h1><span class="muted">{e(st["root"])}</span></header>')
        if message:
            h.append(f'<p class="msg">{e(message)}</p>')
        if job:
            verb = "Approved" if job.action == "approve" else "Rejected"
            res = ("<span class=\"no\">Finished with an error: %s</span>" % e(job.err) if job.err else '<span class="yes">Finished.</span>') \
                if job.done else "Running; this page updates every 2 seconds."
            h.append(f"<h2>{verb}: {e(job.title)}</h2><div class=\"card\"><p class=\"muted\">Folder {e(job.folder)}, "
                     f"started {ago(time.time() - job.started)}. {res}</p><pre>{e(''.join(job.out))}</pre>"
                     '<a href="/">Back to the console</a></div>')
        else:
            h.append("<h2>Waiting for you</h2>")
            for f in st["folders"]:
                p = f["pending"]
                if p:
                    r = p["request"]
                    left = int((gatemod._epoch(p["created"]) + gatemod.TTL_SECONDS - time.time()) / 60) + 1
                    danger = " danger" if r.get("confirm") else ""
                    br = f" · {e(f['branch'])}" if f["branch"] else ""
                    hidden = (f'<input type="hidden" name="folder" value="{e(f["name"], True)}">'
                              f'<input type="hidden" name="id" value="{e(p["id"], True)}">')
                    confirm = (f'<label>This cannot be undone. Type <b>{e(r["confirm"])}</b> '
                               '<input type="text" name="confirm" autocomplete="off" required></label>') if r.get("confirm") else ""
                    h.append(f'<div class="card gate{danger}"><div class="step">{e(r["step"])} gate · {e(f["name"])}{br} · expires in {left} min</div>'
                             f'<div class="title">{e(r["title"])}</div><ul>{"".join(f"<li>{e(x)}</li>" for x in r["details"])}</ul>'
                             f'<form method="post" action="/decide">{hidden}<input type="hidden" name="action" value="approve">{confirm}'
                             '<button class="go" type="submit">Approve</button></form>'
                             f'<form method="post" action="/decide">{hidden}<input type="hidden" name="action" value="reject">'
                             '<button class="stop" type="submit">Reject</button></form></div>')
                if f["problem"]:
                    h.append(f'<p class="muted">{e(f["problem"])}</p>')
            if not waiting:
                h.append('<div class="card muted">Nothing is waiting. Run a gated step (for example <code>tak deploy</code>) '
                         "and it shows up here. This page checks again every 10 seconds.</div>")
            if st["jobs"]:
                rows = "".join(
                    f'<tr><td>{ago(time.time() - j.started)}</td><td><a href="/job?id={j.id}">{e(j.title)}</a></td><td>'
                    + ("running" if not j.done else '<span class="no">error</span>' if j.err else '<span class="yes">done</span>') + "</td></tr>"
                    for j in st["jobs"])
                h.append(f'<h2>Recent runs</h2><div class="card"><table><tr><th>When</th><th>Step</th><th>Result</th></tr>{rows}</table></div>')
        h.append("<h2>Decisions</h2>")
        if st["decisions"]:
            now = time.time()
            rows = ""
            for d in st["decisions"]:
                try:
                    t = time.mktime(time.strptime(d["time"][:19], "%Y-%m-%dT%H:%M:%S")) - time.timezone
                except (KeyError, ValueError):
                    t = now
                ok = '<span class="yes">approved</span>' if d.get("approved") else '<span class="no">rejected</span>'
                rows += (f'<tr><td>{ago(now - t)}</td><td>{e(d.get("summary", ""))}</td><td class="hide-sm">{e(d["folder"])}</td>'
                         f'<td>{ok}</td><td class="hide-sm">{e(d.get("by", ""))}</td></tr>')
            h.append('<div class="card"><table><tr><th>When</th><th>Step</th><th class="hide-sm">Folder</th><th>Decision</th>'
                     f'<th class="hide-sm">By</th></tr>{rows}</table></div>')
        else:
            h.append('<div class="card muted">No decisions recorded yet.</div>')
        h.append('<p class="muted">Served only on this computer. Stop it with Ctrl+C in the terminal that runs '
                 "<code>tak serve</code>.</p></main></body></html>")
        return "".join(h)

    def handler(self):
        c = self

        class H(BaseHTTPRequestHandler):
            def log_message(self, *a):
                pass

            def _send(self, code, body, ctype="text/html; charset=utf-8", extra=()):
                b = body.encode()
                self.send_response(code)
                for k, v in (("Content-Type", ctype), ("Content-Length", str(len(b))), ("X-Frame-Options", "DENY"),
                             ("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; form-action 'self'; frame-ancestors 'none'"),
                             ("Referrer-Policy", "no-referrer"), ("Cache-Control", "no-store"), *extra):
                    self.send_header(k, v)
                self.end_headers()
                self.wfile.write(b)

            def _redirect(self, to, extra=()):
                self.send_response(303)
                self.send_header("Location", to)
                for k, v in extra:
                    self.send_header(k, v)
                self.send_header("Content-Length", "0")
                self.end_headers()

            def _auth(self, u) -> bool:
                if not c.host_ok(self.headers.get("Host", "")):
                    self._send(403, "wrong host", "text/plain")
                    return False
                t = urllib.parse.parse_qs(u.query).get("t", [""])[0]
                if t:
                    if not c.secret(t):
                        self._send(403, "this link is not valid for the running tak serve; use the link it printed", "text/plain")
                    else:
                        self._redirect(u.path, [("Set-Cookie", f"{COOKIE}={c.token}; Path=/; HttpOnly; SameSite=Strict")])
                    return False
                ck = http.cookies.SimpleCookie(self.headers.get("Cookie", ""))
                if COOKIE not in ck or not c.secret(ck[COOKIE].value):
                    self._send(403, "open the link tak serve printed in your terminal", "text/plain")
                    return False
                return True

            def do_GET(self):
                u = urllib.parse.urlparse(self.path)
                if not self._auth(u):
                    return
                q = urllib.parse.parse_qs(u.query)
                if u.path == "/":
                    self._send(200, c.page(q.get("m", [""])[0], refresh=10))
                elif u.path == "/job":
                    j = c.jobs.get(q.get("id", [""])[0])
                    if not j:
                        return self._send(404, "not found", "text/plain")
                    self._send(200, c.page(job=j, refresh=0 if j.done else 2))
                elif u.path == "/api/state":
                    st = c.state()
                    st["jobs"] = [{"id": j.id, "title": j.title, "done": j.done} for j in st["jobs"]]
                    self._send(200, json.dumps(st), "application/json")
                else:
                    self._send(404, "not found", "text/plain")

            def do_POST(self):
                u = urllib.parse.urlparse(self.path)
                if not self._auth(u):
                    return
                o = self.headers.get("Origin", "")
                if o and o != "http://" + self.headers.get("Host", ""):
                    return self._send(403, "cross-site request refused", "text/plain")
                if u.path != "/decide":
                    return self._send(404, "not found", "text/plain")
                n = int(self.headers.get("Content-Length") or 0)
                form = {k: v[0] for k, v in urllib.parse.parse_qs(self.rfile.read(n).decode()).items()}
                try:
                    kind, val = c.decide(form)
                except ValueError as e:
                    return self._send(400, str(e), "text/plain")
                self._redirect("/job?id=" + val if kind == "job" else "/?m=" + urllib.parse.quote(val))
        return H


def _branch(d: Path) -> str:
    try:
        h = (d / ".git" / "HEAD").read_text().strip()
    except OSError:
        return ""
    return h[len("ref: refs/heads/"):] if h.startswith("ref: refs/heads/") else (h[:7] + " (detached)" if len(h) > 7 else h)


def serve(root, token, host, port, run):
    addr = f"{host}:{port}"
    if not loopback(addr):
        raise ValueError("tak serve only listens on this computer (localhost)")
    c = Console(root, token, addr, run)
    srv = ThreadingHTTPServer((host, port), c.handler())
    return srv, c
