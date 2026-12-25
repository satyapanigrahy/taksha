"""The guided `tak`: asks what to do, shows the plan, then runs the command
(port of cmd/tak/start.go, answers.go, prompt.go and clarify.go)."""
from __future__ import annotations

import json
import os
import re
import shutil
import subprocess
import time
from pathlib import Path

from . import agent, audit, branchname, catalog as catmod, footprint, gitflow, jira, locate, naming, update as upd
from . import __version__
from . import gate as gatemod
from .gate import Request

MAX_TRIES = 5


class Stop(Exception):
    """The run ends here; nothing was changed (message already shown)."""


def short(s: str) -> str:
    s = " ".join(s.split())
    if not s:
        return "(empty)"
    return s[:67] + "..." if len(s) > 70 else s


def quote_args(args) -> str:
    out = []
    for s in args:
        if any(c in s for c in ' \t"\''):
            s = json.dumps(s)
        out.append(s)
    return " ".join(out)


def contains(lst, s) -> bool:
    return s in lst


# ------------------------------------------------------------ memory
class Memory:
    """Records the answers of this guided run and replays the last one's."""

    def __init__(self, path):
        self.path = Path(path)
        self.saved, self.reuse, self.answers, self.order, self.run = {}, False, {}, [], None

    def seed(self, prompt: str):
        """Make the questions that ask for the prompt reuse the one the person already typed."""
        self.saved["Your prompt"] = prompt
        self.saved["Your requirements"] = prompt
        self.reuse = True

    def load(self, last: dict, reuse: bool):
        self.saved, self.reuse = last.get("answers") or {}, reuse

    def keep(self, q, v):
        if q not in self.answers:
            self.order.append(q)
        self.answers[q] = v
        self.save()

    def forget(self, q):
        self.answers.pop(q, None)
        if q in self.order:
            self.order.remove(q)
        self.save()

    def save(self):
        l = {"answers": self.answers, "order": self.order}
        if self.run:
            l.update({"args": self.run["args"], "plan": self.run["plan"], "then": self.run["then"]})
        save_last(self.path, l)


def save_last(path: Path, l: dict):
    l["saved"] = time.time()
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(json.dumps(l, indent=2), encoding="utf-8")
    path.chmod(0o600)


def load_last(path: Path):
    try:
        l = json.loads(path.read_text(encoding="utf-8"))
    except (OSError, ValueError):
        return None
    if not (l.get("args") or l.get("answers")) or time.time() - l.get("saved", 0) > 7 * 24 * 3600:
        return None
    return l


# ------------------------------------------------------------ asker
_SERVICE = re.compile(r"^[A-Za-z][A-Za-z0-9_-]{0,62}$")
_GROUP = re.compile(r"^[a-z][a-z0-9_]*(\.[a-z][a-z0-9_]*)*$")
_OWNER = re.compile(r"^[A-Za-z0-9](?:[A-Za-z0-9-]{0,38})$")
_TICKET = re.compile(r"^[A-Za-z0-9#_.-]{1,40}$")


class Asker:
    def __init__(self, T, mem: Memory = None):
        self.T, self.mem = T, mem

    def say(self, s=""):
        self.T.say(s)

    def ask(self, q, default=""):
        """Ask a guided question; the answer is saved so a later `tak` can continue."""
        m = self.mem
        if m is not None and q in m.saved:
            v = m.saved[q]
            if m.reuse:
                self.say(f"{q}: {short(v)} (saved)")
                m.keep(q, v)
                return v
            default = v
        v = self.confirm(q, default)
        if m is not None:
            m.keep(q, v)
        return v

    def confirm(self, q, default=""):
        """Print a question, read one line; empty gives the default. Never saved or replayed."""
        self.T.write(f"{q} [{default}]: " if default else f"{q}: ")
        line = self.T.i.readline()
        if line == "":
            raise EOFError("no answer given (input ended)")
        line = line.strip()
        return line or default

    def ask_valid(self, q, default, check):
        try_ = 0
        while True:
            try_ += 1
            v = self.ask(q, default)
            try:
                check(v)
                return v
            except ValueError as e:
                err = e
            if self.mem is not None:
                self.mem.forget(q)
                self.mem.saved.pop(q, None)
            if try_ >= MAX_TRIES:
                raise err
            self.say(f"  {err}. Please try again (Ctrl+C to stop).")

    def pick(self, q, default, *options):
        def check(v):
            if any(v.lower() == o.lower() for o in options):
                return
            if v == "":
                raise ValueError(f"an answer is needed: {' or '.join(options)}")
            raise ValueError(f'"{v}" is not one of the choices ({", ".join(options)})')
        return self.ask_valid(q, default, check).lower()

    def yes_no(self, q, default) -> bool:
        try_ = 0
        while True:
            try_ += 1
            v = self.confirm(q, default)
            if v.lower() in ("y", "yes"):
                return True
            if v.lower() in ("n", "no"):
                return False
            if try_ >= MAX_TRIES:
                raise ValueError("no clear y or n given")
            self.say("  Please answer y or n." if v == "" else f'  "{v}" is not y or n. Please answer y or n.')

    def type_to_confirm(self, want) -> bool:
        try_ = 0
        while True:
            try_ += 1
            v = self.confirm(f'Type "{want}" to confirm, or n to cancel', "")
            if v == want:
                return True
            if v.lower() in ("n", "no") or try_ >= MAX_TRIES:
                return False
            self.say(f'  That does not match "{want}" exactly.')

    def choose(self, q, default, *options) -> str:
        try_ = 0
        while True:
            try_ += 1
            v = self.confirm(q, default)
            for o in options:
                if v.lower() == o.lower():
                    return v.lower()
            if try_ >= MAX_TRIES:
                raise ValueError(f'"{v}" is not one of the choices')
            self.say(f'  "{v}" is not one of the choices ({", ".join(options)}). Please try again.')


# ------------------------------------------------------------ checks
def check_service_name(v):
    if v == "":
        raise ValueError("a service name is needed, like orders-api")
    if " " in v or "\t" in v:
        raise ValueError(f'"{v}" has spaces; use one word with dashes, like orders-api')
    if not _SERVICE.match(v):
        raise ValueError(f'"{v}" is not a usable name: start with a letter and use only letters, digits, - and _ (up to 63)')
    if os.path.isdir(v):
        raise ValueError(f"a folder named {v} already exists here; pick another name, or choose 2 (existing service) to work on it")


def check_group(v):
    if not _GROUP.match(v):
        raise ValueError(f'"{v}" is not a Java group: use lower-case words separated by dots, like com.example')


def check_port(v):
    try:
        n = int(v)
    except ValueError:
        n = 0
    if n < 1 or n > 65535:
        raise ValueError(f'"{v}" is not a port: use a number from 1 to 65535, like 8080')


def check_owner(v):
    if v in ("", "-") or _OWNER.match(v):
        return
    raise ValueError(f'"{v}" is not a GitHub account or organization name (letters, digits and -)')


def branch_exists(d, b) -> bool:
    return subprocess.run(["git", "rev-parse", "--verify", "--quiet", "refs/heads/" + b], cwd=d,
                          capture_output=True).returncode == 0


def check_new_branch(d):
    def check(v):
        if v == "":
            raise ValueError("a branch name is needed, like feature/add-retry")
        gitflow.valid_branch(v)
        if d and branch_exists(d, v):
            raise ValueError(f"branch {v} already exists in {os.path.basename(d)}; pick a new name")
    return check


def remote_branches(repo):
    try:
        p = subprocess.run(["git", "ls-remote", "--heads", repo], capture_output=True, text=True, timeout=30,
                           env=dict(os.environ, GIT_TERMINAL_PROMPT="0"))
    except (OSError, subprocess.TimeoutExpired):
        p = None
    if not p or p.returncode:
        raise ValueError(f"cannot reach {repo}. Check the URL and that you have access (for a private repo, sign in with `gh auth login`)")
    return [f[1].removeprefix("refs/heads/") for f in (l.split() for l in p.stdout.split("\n")) if len(f) == 2]


def first_n(s, n):
    return s[:n] + ["..."] if len(s) > n else s


def check_base(d, remote):
    def check(v):
        if v == "":
            raise ValueError("a base branch is needed, like main")
        if d:
            if not branch_exists(d, v):
                raise ValueError(f"there is no branch {v} in {os.path.basename(d)}")
            return
        if remote is not None and v not in remote:
            if not remote:
                raise ValueError("the repository has no branches yet")
            raise ValueError(f"the repository has no branch {v} (it has: {', '.join(first_n(remote, 8))})")
    return check


def check_ticket(v):
    if v == "" or is_repo_url(v) or _TICKET.match(v):
        return
    raise ValueError("that looks like a description, not a ticket id. Press Enter here, then type it at the next question")


def local_branch_names(d):
    p = subprocess.run(["git", "for-each-ref", "--format=%(refname:short)", "refs/heads"], cwd=d, capture_output=True, text=True)
    return p.stdout.split() if p.returncode == 0 else []


def edit_distance(a, b) -> int:
    prev = list(range(len(b) + 1))
    for i in range(1, len(a) + 1):
        cur = [i] + [0] * len(b)
        for j in range(1, len(b) + 1):
            cur[j] = min(prev[j] + 1, cur[j - 1] + 1, prev[j - 1] + (a[i - 1] != b[j - 1]))
        prev = cur
    return prev[-1]


def closest_branch(v, branches) -> str:
    best, best_d = "", 3
    for b in branches:
        d = edit_distance(v.lower(), b.lower())
        if d < best_d and (d == 1 or (d == 2 and len(b) >= 4)):
            best, best_d = b, d
    return best


def integration_branch(d, local) -> str:
    p = subprocess.run(["git", "symbolic-ref", "--short", "refs/remotes/origin/HEAD"], cwd=d, capture_output=True, text=True)
    if p.returncode == 0:
        b = p.stdout.strip().removeprefix("origin/")
        if b in local:
            return b
    return next((b for b in ("main", "master", "develop") if b in local), "")


def is_repo_url(s) -> bool:
    return s.startswith(("http://", "https://", "git@", "ssh://", "file://"))


def is_bare_repo(d) -> bool:
    return os.path.exists(os.path.join(d, "HEAD")) and not os.path.exists(os.path.join(d, ".git"))


def argafter(args, flag) -> str:
    for i in range(len(args) - 1):
        if args[i] == flag:
            return args[i + 1]
    return ""


# ------------------------------------------------------------ catalog questions (clarify)
DETAIL_NAMES = {"name": "resource name", "region": "region", "endpoint": "endpoint (host)", "port": "port",
                "db_name": "database name", "db_user": "database user",
                "secret_ref": "name of the secret that holds the password", "topic_name": "queue or topic name",
                "group": "consumer group", "container": "bucket or container name", "issuer": "token issuer URL",
                "audience": "audience", "project": "project or account", "partition_key": "key field"}


def needed_details(cat, i) -> list:
    out = []
    for q in cat.questions_for(i):
        if q.get("when") or q.get("default") is not None or q["type"] not in ("text", "number"):
            continue
        if q["id"] == "prefix":
            continue
        out.append(DETAIL_NAMES.get(q["id"]) or q["ask"].removesuffix("?").lower())
    return out


def ask_catalog_question(a: Asker, label, q, help_) -> str:
    default = "" if q.get("default") is None else str(q["default"])
    try_ = -1
    while True:
        try_ += 1
        v = a.ask(label, default)
        if v == "?":
            h = help_
            if q.get("hint"):
                h = q["hint"] + " " + h
            a.say("  " + h.strip())
            if try_ >= MAX_TRIES:
                raise ValueError("too many help requests")
            continue
        bad = ""
        t = q["type"]
        if t == "number" and v != "":
            try:
                int(v)
            except ValueError:
                bad = "a number is needed"
        elif t == "choice" and v != "" and v.lower() not in [o.lower() for o in q.get("options", [])]:
            bad = "choose one of: " + ", ".join(q.get("options", []))
        elif t == "yesno":
            if v.lower() in ("y", "yes"):
                v = "yes"
            elif v.lower() in ("n", "no"):
                v = "no"
            elif v != "":
                bad = "answer yes or no"
        if not bad:
            return v
        if try_ >= MAX_TRIES:
            raise ValueError(bad)
        a.say(f"  {bad}. Please try again.")


def not_supported(a: Asker, cat, why):
    a.say(f"{why}\nNothing has been created. tak can connect a Spring Boot service to {len(cat.integrations)} integrations on AWS, Azure and Google Cloud\n"
          "(databases, caches, queues, topics, storage, secrets, search and sign-in).\n"
          "Run `tak integrations` to see them, or describe the change without that integration.")
    raise Stop("stopped: that integration is not supported yet")


def pick_cloud(a: Asker, cat, d):
    if len(d.clouds) == 1:
        return d.clouds[0]
    default = d.clouds[0] if d.clouds else "aws"
    ids = cat.cloud_ids()
    return a.pick(f"Which cloud is it on? ({', '.join(ids)})", default, *ids)


def ask_integration(a: Asker, cat, i) -> str:
    a.say(f"\nTo connect to {i['name']} on {i['cloud']} I need: {', '.join(needed_details(cat, i))}.")
    if not a.yes_no("Do you have these? (y = I'll ask one by one, n = stop and get them first)", "y"):
        a.say("Nothing was changed. Ask your cloud team for these, then run `tak` again.")
        raise Stop("stopped: get the details first, then run tak again")
    a.say("One by one (Enter skips one, ? says where to find the answer).")
    answers, facts = {}, []
    for q in cat.questions_for(i):
        if any(answers.get(k) != v for k, v in (q.get("when") or {}).items()):
            continue
        v = ask_catalog_question(a, f"[{i['name']}] {q['ask']}", q, cat.help_for(q["id"], i))
        answers[q["id"]] = v
        if v:
            facts.append(f"{q['id']}: {v}")
    auth_label = next((x["label"] for x in i["auth"] if x.get("recommended")), "")
    if len(i["auth"]) > 1:
        a.say("How should the service sign in?")
        opts, dflt = [], "1"
        for n, au in enumerate(i["auth"], 1):
            a.say(f"  {n}) {au['label']}{' (recommended)' if au.get('recommended') else ''}")
            opts.append(str(n))
            if au.get("recommended"):
                dflt = str(n)
        n = a.pick(f"[{i['name']}] Choose a number", dflt, *opts)
        auth_label = i["auth"][int(n) - 1]["label"]
    b = [f"Integration: {i['name']} on {i['cloud']} ({i['plain']})"]
    if facts:
        b.append(". Details from the person: " + "; ".join(facts))
    if auth_label:
        b.append(". Sign-in: " + auth_label)
    sp = i["spring"]
    if sp.get("dependencies"):
        b.append(". Spring dependencies: " + ", ".join(sp["dependencies"]))
    if sp.get("properties"):
        b.append(". Properties: " + ", ".join(f"{k}={v}" for k, v in sorted(sp["properties"].items())))
    if i.get("env"):
        b.append(". Environment variables: " + ", ".join(i["env"]))
    if i.get("permissions"):
        b.append(". Permissions the service needs (report them, do not grant them): " + "; ".join(i["permissions"]))
    if i.get("note"):
        b.append(". Note: " + i["note"])
    return "".join(b)


def clarify(a: Asker, desc: str) -> str:
    """Skill: work out the details to ask. Hook: anything not in the catalog stops the run."""
    cat = catmod.Catalog.load()
    d = cat.detect(desc)
    if d.unsupported:
        not_supported(a, cat, "tak has no integration for " + ", ".join(d.unsupported) + " yet.")
    if not d.candidates:
        return desc
    cloud = pick_cloud(a, cat, d)
    by_cat, cats = {}, []
    for i in d.candidates:
        if i["cloud"] == cloud:
            if i["category"] not in by_cat:
                cats.append(i["category"])
            by_cat.setdefault(i["category"], []).append(i)
    if not cats:
        not_supported(a, cat, f"tak has nothing for that on {cloud} yet.")
    chosen = []
    for c in sorted(cats):
        lst = by_cat[c]
        narrow = [i for i in lst if i["id"] in d.specific]
        for i in (narrow or lst):
            if a.yes_no(f"This looks like connecting the service to {i['name']} on {cloud} ({i['plain']}). Include it? (n skips it)", "y"):
                chosen.append(i)
    if not chosen:
        return desc
    out = desc
    for i in chosen:
        out += ". " + ask_integration(a, cat, i)
    out += (". First read the service's existing code and config (application.yaml or properties, build file, existing clients) and follow its "
            "conventions. Put anything not given above in configuration as an environment variable or placeholder, and never write real passwords or "
            "keys into files. Also add a connection check test: it is skipped unless the environment variable TAKSHA_DB_CHECK=1 is set, and when set it "
            "connects using the app's normal configuration and reads one row (for example SELECT 1, then one row from a table), and it must never write, "
            "create or delete anything.")
    return out


# ------------------------------------------------------------ prompt planning (footprint)
def show_footprint(a: Asker, fp: footprint.Footprint):
    a.write_line = a.say
    a.say(f"\nUnderstood as: {fp.intent}" + (f" ({fp.note})" if fp.note else ""))
    aws, repo, gh = [], [], []
    for it in fp.items:
        label = f"{it.kind} {it.name}".strip()
        (repo if it.group == footprint.REPO else gh if it.group == footprint.GITHUB else aws).append(label)
    a.say("tak only connects things that already exist. It never creates cloud resources.")
    if aws:
        a.say("Connects to (on AWS): " + ", ".join(aws))
    if repo:
        a.say("Changes in your repo: " + ", ".join(repo))
    if gh:
        a.say("On GitHub: " + ", ".join(gh))
    if fp.needs:
        a.say("Your cloud team must grant: " + "; ".join(fp.needs))
    if fp.unsure:
        a.say("(Your request is vague, so this may be incomplete.)")


def plan_from_prompt(a: Asker, root, prompt):
    """Returns dict(choice, prompt, extra_plan, stop)."""
    try:
        agent.check()
    except RuntimeError as e:
        raise ValueError(f"tak needs an AI agent to read your description, and found a problem:\n{e}\nOr type 1 or 2 to use the menu instead")
    a.say(f"\nReading your request with {agent.name()} (it can only read, it changes nothing)...")
    try:
        fp = footprint.classify(prompt, agent.query)
    except (ValueError, RuntimeError) as e:
        raise ValueError(f"could not work out what this would create: {e}\nNothing was changed. Try again, or type 1 or 2 to use the menu")
    show_footprint(a, fp)
    if fp.unsure and not fp.aws_items():
        a.say("\nYour request is too vague for tak to rule out changes on AWS.")
        if a.yes_no("Does it involve anything on AWS? (y/n)", "n"):
            a.say('Say which resources you mean (for example "a Postgres database and an SQS queue"), then run `tak` again. Nothing was changed.')
            return {"stop": True}
    pp = {"choice": "", "prompt": prompt, "extra_plan": [], "stop": False}
    if fp.needs:
        pp["extra_plan"].append("Your cloud team must grant: " + "; ".join(fp.needs))
    if fp.intent == "new":
        pp["choice"] = "1"
    elif fp.intent == "change":
        pp["choice"] = "2"
    else:
        a.say(f'\nThis looks like "{fp.intent}" work. Pick the closest guided flow:')
    return pp


def resume_run(a: Asker, root):
    run = footprint.load(root)
    if not run:
        return None, False, False
    a.say(f"Last time ({time.strftime('%-d %b %H:%M', time.localtime(run.saved))}) you asked: {short(run.prompt)}")
    for i in run.waiting():
        it = run.footprint.items[i]
        if a.yes_no(f"Have you created {(it.kind + ' ' + it.name).strip()}? (y/n)", "n"):
            it.status = footprint.DONE
            audit.write(root, "footprint", f"{it.kind} {it.name}: created by you", True, audit.user() + " (terminal)", f"{it.kind}/{it.name}")
    footprint.save(root, run)
    if run.waiting():
        a.say("\nStill waiting on AWS (from an older tak):")
        for n, i in enumerate(run.waiting(), 1):
            a.say(f"  {n}. {run.footprint.items[i].guide()}")
        a.say("When they exist, run `tak` here again.")
        return run, True, False
    return run, True, True


# ------------------------------------------------------------ finding the service
def find_local(a: Asker, where: str) -> str:
    if os.path.isdir(where):
        ab = os.path.abspath(where)
        if not os.path.exists(os.path.join(ab, ".git")):
            raise ValueError(f"{ab} is not a git repository (no .git folder). Use `tak new` for a new service")
        return ab
    if any(c in where for c in "/\\:"):
        raise ValueError(f"no folder {where} on this computer")
    name, home = where, os.path.expanduser("~")
    a.say(f"I'll look for a git folder named {name} on this computer. tak only reads folder names: it opens no files and sends nothing anywhere.")
    try_ = 0
    while True:
        try_ += 1
        r = a.confirm("Which folder or drive should I search? (Enter: your home folder, then everywhere)", "")
        if r == "" or os.path.isdir(r):
            root = r
            break
        if try_ >= MAX_TRIES:
            raise ValueError(f"no folder {r} on this computer")
        a.say(f"  There is no folder {r} on this computer. Give a folder or drive (like C:\\ or {home}), or press Enter.")
    found = []

    def search(roots, label):
        nonlocal found
        a.say(f"Searching {label} for {name}. This can take up to a minute...")
        found, timed_out = locate.find(name, roots)
        if timed_out and not found:
            raise ValueError(f"could not find {name} in time; give its folder path instead")
    if root:
        search([root], root)
    else:
        if home:
            search([home], f"your home folder ({home})")
        if not found:
            drives = locate.drives()
            a.say(f"Not in your home folder. Next I'd search everywhere on this computer ({' '.join(drives)}).")
            if not a.yes_no("Search everywhere? (y/n)", "y"):
                raise ValueError(f"{name} is not in your home folder; give its folder path instead")
            search(drives, "everywhere")
    if not found:
        raise ValueError(f"found no git folder named {name}; give its folder path instead")
    if len(found) == 1:
        if not a.yes_no(f"Found {found[0]}. Use it? (y/n)", "y"):
            raise ValueError("then give the service's folder path")
        return found[0]
    a.say(f"Found {len(found)} folders named {name}:")
    for i, p in enumerate(found, 1):
        a.say(f"  {i}) {p}")
    pick = a.choose("Which one? (number)", "1", *[str(i) for i in range(1, len(found) + 1)])
    return found[int(pick) - 1]


def ask_agent(a: Asker) -> str:
    has = set(agent.installed())
    choices = []
    a.say("Which AI coding agent should write the code?")
    for p in agent.PRESETS:
        choices.append(p.name)
        a.say(f"  {len(choices)}) {p.name:<8} {p.label} ({'installed' if p.name in has else 'not installed'})")
    default = agent.current()
    custom = os.environ.get(agent.ENV, "").strip()
    if custom and custom not in choices:
        choices.append(custom)
        a.say(f"  {len(choices)}) {default} (from {agent.ENV})")
        default = custom
    elif default not in has:
        default = next((p.name for p in agent.PRESETS if p.name in has), default)
    a.say("  Or type another agent's command line; {prompt} is replaced by your prompt.")
    chosen = ""

    def check(pick):
        nonlocal chosen
        if pick == "":
            raise ValueError(f"pick a number from 1 to {len(choices)}, or type an agent's command line")
        if pick.isdigit():
            n = int(pick)
            if n < 1 or n > len(choices):
                raise ValueError(f"pick a number from 1 to {len(choices)}")
            pick = choices[n - 1]
        agent.select(pick)
        try:
            agent.check()
        except RuntimeError as e:
            raise ValueError(str(e))
        chosen = pick
    a.ask_valid("Agent", default, check)
    return chosen


# ------------------------------------------------------------ asking base / work
def ask_base(a: Asker, path, default, branches):
    """Which branch to start from; returns (base, new_branch)."""
    if not path:
        return a.ask_valid("Base branch to start from", default, check_base(path, branches)), ""
    local = local_branch_names(path)

    def need_base(v):
        if v == "":
            raise ValueError("a base branch is needed, like main")
    while True:
        v = a.ask_valid("Base branch to start from", default, need_base)
        if v in local:
            return v, ""
        near = closest_branch(v, local)
        if near and a.yes_no(f"There is no branch {v}. Did you mean {near}?", "y"):
            return near, ""
        if v in gitflow.PROTECTED:
            a.say(f"There is no branch {v} in {os.path.basename(path)}, and {v} is a protected name: work happens on a feature branch. "
                  "Type an existing branch, or a new name like feature/add-retry.")
            continue
        name = v
        sug = branchname.suggest(v, local)
        if not sug:
            a.say(f"There is no branch {v}, and nothing usable is left to build a branch name from. "
                  "Type an existing branch, or a new name like feature/ABC-123-add-retry.")
            continue
        if sug != v:
            if a.yes_no(f"There is no branch {v}. Branch names here are lowercase with an allowed prefix (feature/, bugfix/, hotfix/, chore/, ...). "
                        f"Use {sug} as the new branch? (n keeps {v})", "y"):
                name = sug
        try:
            gitflow.valid_branch(name)
        except ValueError as e:
            a.say(f"There is no branch {v}, and git would not accept it as a new name ({e}). "
                  "Use letters, digits, - _ . and / only, with no spaces: like feature/add-retry.")
            continue
        # A new work branch starts from the integration branch, never from another feature branch.
        frm = integration_branch(path, local)
        if not frm:
            frm = default if default in local else ""
        if not frm:
            a.say(f"There is no branch {v} in {os.path.basename(path)}.")
            continue
        if a.yes_no(f"There is no branch {v}. Create {name} as your new work branch, starting from {frm}?", "y"):
            return frm, name


def ask_work(a: Asker):
    """Returns (prompt, ticket, summary)."""
    ticket = a.ask_valid("Jira ticket (key like PAY-42, or its link; Enter to skip)", "", check_ticket)
    if ticket:
        key, _ = jira.key(ticket)
        if key:
            ferr = None
            try:
                issue = jira.fetch(ticket)
            except jira.JiraError as e:
                ferr = e
            ticket = key
            if ferr is None:
                a.say(f"{issue.key}: {issue.summary}")
                extra = a.ask("Anything to add for the coding agent? (Enter to skip)", "")
                prompt = issue.prompt()
                if extra:
                    prompt += ". Also: " + extra
                return prompt, ticket, issue.summary
            a.say(str(ferr))
        a.say(f"Describe what {ticket} needs. An AI coding agent builds it on a new branch; nothing is pushed until you approve.")
        prompt = a.ask("Requirements for " + ticket, "")
        if prompt:
            prompt = f"{ticket}: {prompt}"
        return prompt, ticket, prompt.removeprefix(ticket + ": ")
    a.say("Describe the feature or fix. An AI coding agent builds it on a new branch;")
    a.say("nothing is pushed until you approve. Leave empty to make the change yourself.")
    prompt = a.ask("Your requirements", "")
    return prompt, "", prompt


def publish_plan(path, branch):
    plan = ["Check: a feature branch (not main), nothing uncommitted, your git name and email, GitHub CLI installed",
            "Check you are signed in to GitHub; if not, start GitHub's own sign-in (tak never sees your password)"]
    if gitflow.has_remote(path):
        plan.append("Check the remote (origin) is reachable and find its default branch")
    else:
        plan += ["No remote yet: ask which account or organization, check the name is free",
                 "Ask you, then create the private GitHub repository and push main (the PR base)"]
    plan += ["Build and run the tests locally",
             f"Ask you before pushing {branch} and opening the PR, then post Taksha's review on it",
             "Merging stays with you: review the PR, then `tak change merge <number>`"]
    return ["publish", "--path", path], plan, None


def ask_new(a: Asker):
    from .commands import gh_login
    a.say("Describe the service you want. An AI coding agent builds it on a feature branch;")
    a.say("nothing is pushed until you approve. Leave empty for the plain starter template.")
    prompt = a.ask("Your prompt", "")
    agent_choice = ask_agent(a) if prompt else ""
    name_q, suggested = "Service name (e.g. orders-api)", naming.service(prompt)
    if suggested:
        name_q = "Service name (suggested from your prompt, Enter to accept)"
    name = a.ask_valid(name_q, suggested, check_service_name)
    group = a.ask_valid("Java group", "com.example", check_group)
    port = a.ask_valid("HTTP port", "8080", check_port)
    branch = a.ask_valid("Feature branch for the first code", "feature/scaffold-" + name, check_new_branch(""))
    owner_q, login = "GitHub owner for a private repo (leave empty to keep it local)", gh_login()
    if not login:
        a.say("To publish to GitHub, sign in first with `gh auth login` (it opens your browser). You can also keep it local and publish later.")
    else:
        a.say(f"Signed in to GitHub as {login}. Type an organization name instead to publish there.")
        owner_q = "GitHub owner for a private repo (Enter for your account, - to keep it local)"
    owner = a.ask_valid(owner_q, login, check_owner)
    keep_local = owner in ("", "-")
    if owner == "-":
        owner = ""
    args = ["new", name, "--group", group, "--port", port, "--branch", branch]
    if keep_local:
        args.append("--local")
    plan = [f"Create {name} with a Spring Boot 3 / Java 21 service (package {group}, port {port})",
            f"Give main only an empty first commit, and commit the code on {branch}"]
    if prompt:
        args += ["--prompt", prompt, "--agent", agent_choice]
        plan.append(f"Ask you, then let {agent.name()} build your prompt on {branch} and commit it")
    if owner:
        args += ["--github", owner]
        plan += [f"Ask you before creating the private repo github.com/{owner}/{name}", "Build and run the tests locally, with coverage",
                 f"Ask you before opening a PR from {branch} into main, then post Taksha's review on it",
                 "Merging stays with you: review the PR, then `tak change merge <number>`"]
    else:
        plan.append("Nothing is pushed; it stays on this computer until you publish it")
    return args, plan


def ask_existing(a: Asker):
    where_q = "Where is the service? A GitHub URL, a folder path, or just its name"
    state = {"repo": "", "path": "", "branches": []}

    def check_where(where):
        if where == "":
            raise ValueError("tak needs to know which service: paste its GitHub URL, give its folder, or type its name (like employee-service)")
        if is_repo_url(where) or is_bare_repo(where):
            state["branches"] = remote_branches(where)
            state["repo"] = where
            return
        p = find_local(a, where)
        if not gitflow.current_branch(p):
            raise ValueError(f'{p} has no commits yet. Commit your code there first (git add -A, then git commit -m "..."), or give another service')
        state["path"] = p
    a.ask_valid(where_q, "", check_where)
    repo, path, branches = state["repo"], state["path"], state["branches"]
    if path and a.mem is not None:
        a.mem.keep(where_q, path)  # continue with the folder found, without searching again
    if path:
        name, cur = os.path.basename(path), gitflow.current_branch(path)
        a.say(f"What do you want to do with {name}?")
        a.say("  1) Work on a new feature or fix (from a Jira ticket or your description)")
        a.say(f"  2) Push my branch ({cur}) to GitHub and open a PR")
        if a.pick("Choose 1 (feature or fix) or 2 (push to GitHub)", "1", "1", "2") == "2":
            args, plan, then = publish_plan(path, cur)
            return args, plan, then
    base_def = "main"
    if path:
        cur = gitflow.current_branch(path)
        if cur and cur != "HEAD":
            base_def = cur
    if not path and base_def not in branches and branches:
        base_def = next((b for b in ("main", "master", "develop") if b in branches), branches[0])
    base, new_branch = ask_base(a, path, base_def, branches)
    desc, ticket, summary = ask_work(a)
    agent_choice = ""
    if desc:
        desc = clarify(a, desc)
        agent_choice = ask_agent(a)
    branch_q, suggested = "New branch name", gitflow.suggest_branch(ticket, summary)
    if suggested:
        branch_q = "New branch name (suggested, Enter to accept)"
    branch = new_branch
    if not branch:
        branch = a.ask_valid(branch_q, suggested, check_new_branch(path))
        sug = branchname.suggest(branch, local_branch_names(path)) if path else ""
        if path and sug and sug != branch:
            if a.yes_no(f"Branch names here are lowercase with an allowed prefix. Use {sug} instead of {branch}?", "y"):
                branch = sug
    dir_, remote = path, True
    if path:
        remote = gitflow.has_remote(path)
        args = ["change", "start", "--path", path, "--base", base, "--branch", branch]
        plan = [f"Ask you, then create branch {branch} from {base} in {path}"]
    else:
        dir_ = os.path.basename(repo).removesuffix(".git")
        if os.path.exists(dir_):
            dir_ += "-" + os.path.basename(branch)
        args = ["change", "start", "--repo", repo, "--base", base, "--branch", branch, "--dir", dir_]
        plan = [f"Ask you, then clone {repo} into {dir_}", f"Create branch {branch} from {base}"]
    if not desc:
        plan.append("Then you make the change, run `tak test` and `tak change pr`")
        return args, plan, None
    args += ["--prompt", desc, "--agent", agent_choice]
    plan += [f"Ask you, then let {agent.name()} make your change and commit it on {branch}", "Build and run the tests locally, with coverage"]
    if "Integration: " in desc:
        plan.append("Then, only if you approve, try the connection to the real resource (read only: connect and read one row)")
    if not remote:
        plan.append("Nothing is pushed: this folder is not on GitHub yet, so tak shows how to publish it")
        return args, plan, None
    plan += [f"Ask you before opening a PR from {branch} into {base}, then post Taksha's review on it",
             "Merging stays with you: review the PR, then `tak change merge <number>`"]
    then = [dir_, "change", "pr", "--base", base, "--title", agent.subject(desc), "--body", "Opened by Taksha from this prompt:\n\n" + desc]
    return args, plan, then


# ------------------------------------------------------------ gates at the terminal
def ask_gates_here(a: Asker):
    """Make every gate ask the person at this terminal; returns the undo. Nothing
    happens inside an AI agent, which must never answer its own gates."""
    from .commands import State, under_agent
    if State.terminal_prompt is not None or under_agent():
        return lambda: None

    def prompt(r: Request) -> bool:
        if r.confirm:
            return a.type_to_confirm(r.confirm)
        return a.yes_no("Approve this step? (y/n)", "")
    State.terminal_prompt = prompt

    def undo():
        State.terminal_prompt = None
    return undo


def offer_publish(a: Asker, path, T):
    from .commands import run_cli
    a.say(f"\n{os.path.basename(path)} is not on GitHub yet.")
    if not a.yes_no("Publish it now as a private GitHub repo and open a PR into main? (y/n)", "n"):
        a.say("Nothing was pushed. Publish later with the command above.")
        return
    a.say("")
    run_cli(T, ["publish", "--path", path])


def connection_check(T):
    from .commands import State, run_cli
    if State.terminal_prompt is None:
        T.say("Next, when your credentials are set: `tak check` tries the connection (read only, after your approval).")
        return
    try:
        run_cli(T, ["check"])
    except gatemod.Declined:
        T.say("Skipped the connection check. Run `tak check` any time.")


# ------------------------------------------------------------ the guided start
def cmd_start(T):
    from .commands import State, interactive, run_cli
    wait_on_you = False
    start_path = Path(os.getcwd()) / ".taksha" / "start.json"
    mem = Memory(start_path)
    a = Asker(T, mem)
    undo = lambda: None
    if interactive():
        n = upd.notice(__version__)
        if n:
            T.say(n)
        undo = ask_gates_here(a)
    root = os.getcwd()
    state = {"waiting": False}
    try:
        return _start(T, a, mem, root, start_path, state)
    finally:
        undo()


def _start(T, a, mem, root, start_path, state):
    from .commands import run_cli
    args, plan, then, resumed = [], [], None, False
    finished = lambda e: e is None or isinstance(e, (gatemod.Declined, gatemod.Pending))
    err = None
    try:
        last = load_last(start_path)
        if last:
            when = time.strftime("%-d %b %H:%M", time.localtime(last["saved"]))
            if last.get("args"):
                T.say(f"Last time ({when}) this did not finish:\n  tak {quote_args(last['args'])}")
            else:
                T.say(f"Last time ({when}) you stopped part-way. Your answers so far:")
            for q in last.get("order") or []:
                T.say(f"  {q}: {short(last['answers'].get(q, ''))}")
            pick = a.choose("Continue where you left off? (y = continue, e = change answers, n = start over)", "y", "y", "yes", "e", "n", "no")
            if pick[0] == "y":
                mem.load(last, True)
                if last.get("args"):
                    args, plan, then, resumed = last["args"], last.get("plan") or [], last.get("then"), True
                    mem.answers, mem.order = last.get("answers") or {}, last.get("order") or []
            elif pick[0] == "e":
                mem.load(last, False)
            else:
                start_path.unlink(missing_ok=True)
        extra_plan, from_run = [], None
        if not resumed:
            r, found, done = resume_run(a, root)
            if found:
                if not done:
                    state["waiting"] = True
                    return
                T.say("Everything it needed on AWS is in place. Carrying on with your request.")
                mem.seed(r.prompt)
                from_run = r
            answer = choice = ""
            if from_run:
                answer = from_run.prompt
                choice = {"new": "1", "change": "2"}.get(from_run.footprint.intent) or a.pick("Choose 1 or 2", "", "1", "2", "new", "existing")
            else:
                q0 = "Choose 1 or 2, or describe what you want"
                if not (q0 in mem.saved and mem.reuse):
                    T.say("Taksha: what are we working on?")
                    T.say("  Describe it in your own words. tak connects existing services to existing resources; it never creates cloud resources.")
                    T.say("  Or type 1 (a new service) or 2 (an existing service).")

                def check_first(v):
                    if v == "":
                        raise ValueError("describe what you want, or type 1 or 2")
                    if v.isdigit() and v not in ("1", "2"):
                        raise ValueError(f'"{v}" is not one of the choices (1, 2, or describe what you want)')
                answer = a.ask_valid(q0, "", check_first)
                choice = answer.lower()
            choice = {"new": "1", "existing": "2"}.get(choice, choice)
            if choice not in ("1", "2"):
                pp = plan_from_prompt(a, root, answer)
                if pp.get("stop"):
                    start_path.unlink(missing_ok=True)
                    state["waiting"] = bool(footprint.load(root) and footprint.load(root).waiting())
                    return
                extra_plan, choice = pp["extra_plan"], pp["choice"]
                if not choice:
                    choice = a.pick("Choose 1 or 2", "", "1", "2", "new", "existing")
                mem.seed(answer)
            try:
                if choice in ("1", "new"):
                    args, plan = ask_new(a)
                else:
                    args, plan, then = ask_existing(a)
            except (ValueError, Stop, EOFError):
                if mem.answers:
                    T.say("\nYour answers so far are saved. Run `tak` again here to continue from this question.")
                raise
            plan = plan + extra_plan
        T.say("\nHere is what tak will do:")
        for i, p in enumerate(plan, 1):
            T.say(f"  {i}. {p}")
        T.say("Command: tak " + quote_args(args))
        if not a.yes_no("Go ahead? (y/n)", "y"):
            T.say("Stopped. Nothing was changed.")
            start_path.unlink(missing_ok=True)
            return
        T.say("")
        mem.run = {"args": args, "plan": plan, "then": then}
        mem.save()
        run_cli(T, args)
        p = argafter(args, "--path")
        if then is None and p and from_run_interactive() and not gitflow.has_remote(p):
            offer_publish(a, p, T)
        if then is not None:
            os.chdir(then[0])
            T.say("")
            if "Integration: " in " ".join(then):
                connection_check(T)
            nxt = then[1:]
            if from_run_interactive() and nxt[:2] == ["change", "pr"]:
                c = a.pick("Open a pull request, or just push the branch? (pr/push)", "pr", "pr", "push")
                if c == "push":
                    nxt = ["change", "push"]
            run_cli(T, nxt)
    except BaseException as e:
        err = e
        raise
    finally:
        if finished(err):
            start_path.unlink(missing_ok=True)
            if not state["waiting"]:
                footprint.clear(root)
        else:
            T.say("\nThis run did not finish. Fix the problem above, then run `tak` again here to continue where you left off.")


def from_run_interactive() -> bool:
    from .commands import interactive
    return interactive()
