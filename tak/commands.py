"""tak commands (port of cmd/tak/main.go and friends). Each command takes the
terminal `T` (say/write/ask) and an argv list, and raises on failure."""
from __future__ import annotations

import hashlib
import json
import os
import shutil
import subprocess
import sys
import time
from pathlib import Path

from . import __version__, agent, audit, catalog, deploy as dep, doctor, gate as gatemod, gitflow, loop, looptools
from . import naming, pipeline as pipe, project, review, scaffold, update as upd
from .flags import FlagError, FlagSet
from .gate import Gate, Request
from .run import CommandError, Runner, need


class Fail(Exception):
    """A user-facing error: printed as `tak: <message>`, exit 1."""


# ---------------------------------------------------------------- shared
class State:
    """Process-wide switches the Go version kept as globals."""
    approval = None          # set only while `tak approve` re-runs the step it approved
    terminal_prompt = None   # set by the guided start when a person types at a terminal
    test_env: dict = {}      # extra environment for the test run: set only by `tak check`


def under_agent() -> bool:
    return any(os.environ.get(v) for v in ("CLAUDECODE", "GEMINI_CLI", "CODEX_SANDBOX", "TAKSHA_AGENT_RUN"))


def interactive() -> bool:
    try:
        return sys.stdin.isatty()
    except (ValueError, AttributeError):
        return False


def person_at_terminal() -> bool:
    return interactive()


def new_flags(name):
    fs = FlagSet(name)
    fs.bool("yes"); fs.bool("dry-run")
    return fs


def parse(fs, args, T):
    try:
        return fs.parse(args)
    except FlagError as e:
        T.say(str(e))
        raise Fail(str(e))


def make_gate(fs, T, full) -> Gate:
    if fs.yes and os.environ.get("TAKSHA_ENV") != "dev":
        raise Fail("--yes is only allowed when TAKSHA_ENV=dev")
    g = Gate(os.getcwd(), T.say, full, auto_approve=fs.yes, prompt=State.terminal_prompt)
    return g.with_approval(State.approval) if State.approval else g


def gh_login() -> str:
    if not find_tool("gh"):
        return ""
    try:
        p = subprocess.run(["gh", "api", "user", "--jq", ".login"], capture_output=True, text=True, timeout=10)
    except (OSError, subprocess.TimeoutExpired):
        return ""
    return p.stdout.strip() if p.returncode == 0 else ""


def find_tool(tool: str) -> bool:
    if shutil.which(tool):
        return True
    dirs = ["/opt/homebrew/bin", "/usr/local/bin", "/home/linuxbrew/.linuxbrew/bin"] if os.name != "nt" else []
    if os.name == "nt" and tool == "gh":
        for env in ("ProgramFiles", "ProgramW6432", "LOCALAPPDATA"):
            v = os.environ.get(env)
            if v:
                dirs.append(os.path.join(v, "Programs", "GitHub CLI") if env == "LOCALAPPDATA" else os.path.join(v, "GitHub CLI"))
    for d in dirs:
        if (Path(d) / (tool + (".exe" if os.name == "nt" else ""))).is_file():
            os.environ["PATH"] = d + os.pathsep + os.environ.get("PATH", "")
            return bool(shutil.which(tool))
    return False


# ---------------------------------------------------------------- tests
class TestResult:
    def __init__(self, cmd="", coverage="", skipped=False):
        self.cmd, self.coverage, self.skipped = cmd, coverage, skipped

    def summary(self) -> str:
        if self.skipped:
            return " (tests skipped)"
        if not self.cmd:
            return " (no tests found to run)"
        if self.coverage:
            return f", tested locally: all tests passed, coverage {self.coverage}"
        return ", tested locally: all tests passed"

    def details(self) -> list:
        if self.skipped:
            return ["Tests: skipped (--skip-tests)"]
        if not self.cmd:
            return ["Tests: none found to run"]
        d = [f"Tests: passed ({self.cmd})"]
        if self.coverage:
            d.append("Coverage: " + self.coverage)
        return d


def run_tests(d, T, dry_run=False) -> TestResult:
    p = project.detect(d)
    if not p:
        T.say("No known build tool found here, so no tests were run.")
        return TestResult()
    cmdline = " ".join(p[1])
    T.say(f"Detected a {p[0]} project. Running its tests:\n$ {cmdline}")
    if not p[1][0].startswith("./") and not shutil.which(p[1][0]):
        raise Fail(f"{p[1][0]} is not installed or not on PATH; install it, or use --skip-tests")
    if dry_run:
        return TestResult(cmdline)
    env = dict(os.environ, **State.test_env) if State.test_env else None
    pr = subprocess.run(p[1], cwd=d, env=env, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True)
    T.write(pr.stdout)
    if pr.returncode:
        raise Fail(f"tests failed ({cmdline}); fix them before opening a PR")
    tr = TestResult(cmdline, project.coverage(d, p[0], pr.stdout))
    T.say(f"Tests passed. Coverage: {tr.coverage}" if tr.coverage else "Tests passed.")
    return tr


def cmd_test(T, args):
    if not project.detect("."):
        raise Fail("no known build tool found here (looked for Maven, Gradle, Go, npm/yarn/pnpm, Python, Rust and a Makefile test target)")
    run_tests(".", T)


# ---------------------------------------------------------------- PRs
def create_pr(r: Runner, T, base, head, title, body) -> str:
    if not r.dry_run:
        try:
            open_ = r.output("gh", "pr", "list", "--head", head, "--base", base, "--state", "open", "--json", "url", "--jq", ".[0].url")
            if open_.startswith("http"):
                T.say(f"A PR from {head} is already open, so it now has the new commits: {open_}")
                return open_
        except CommandError:
            pass
    T.say(f'$ gh pr create --base {base} --head {head} --title {json.dumps(title)}')
    if r.dry_run:
        return ""
    url = r.output("gh", "pr", "create", "--base", base, "--head", head, "--title", title, "--body", body)
    T.say("Opened " + url)
    return url


def post_review(r: Runner, T, d, url, branch, base, tr: TestResult):
    if r.dry_run or not url:
        return
    g = Runner(d, T.say)
    ref = "origin/" + base
    try:
        g.output("git", "rev-parse", "--verify", ref)
    except CommandError:
        ref = base

    def out(*a):
        try:
            return g.output(*a)
        except CommandError:
            return ""
    files = [f for f in out("git", "diff", "--name-only", ref + "...HEAD").split("\n") if f]
    stat = out("git", "diff", "--shortstat", ref + "...HEAD").strip()
    root = out("git", "rev-parse", "--show-toplevel") or d
    body = review.comment(review.Input(root, branch, base, files, stat, tr.cmd, tr.skipped, tr.coverage))
    T.say(f"$ gh pr comment {url} (Taksha review)")
    try:
        r.output("gh", "pr", "comment", url, "--body", body)
    except CommandError as e:
        T.say(f"Could not post the review comment: {e}")
        return
    T.say("Posted Taksha's review on the PR. A person still reviews and approves it.")


# ---------------------------------------------------------------- the agent step
def code_with_agent(g: Gate, r: Runner, T, d, prompt, branch, new_service=False):
    """Stop at the code gate, let the coding agent write code in d, commit it."""
    id_ = agent.prompt_id(prompt)
    if not r.dry_run:
        try:
            log = r.output("git", "log", "--format=%B", "-n", "50")
        except CommandError:
            log = ""
        if f"{agent.TRAILER}: {id_}" in log:
            T.say(f"The code for this prompt is already on {branch}.")
            return
    try:
        agent.check()
    except RuntimeError as e:
        raise Fail(str(e))
    kind = test_cmd = ""
    p = project.detect(d)
    if p:
        kind, test_cmd = p[0], " ".join(p[1])
    g.ask(Request("code", f"Let {agent.name()} write code for your prompt in {d} on {branch}", f"{d}:{id_}",
                  [f"Prompt: {agent.subject(prompt)}",
                   f"The agent may only edit files in {d}; it cannot push, open PRs or merge",
                   f"Taksha commits the result on {branch}; nothing leaves your machine at this step"]))
    if r.dry_run:
        T.say(f"$ {agent.name()} (coding agent) in {d}")
        return
    before = r.output("git", "rev-parse", "HEAD")
    T.say(f"\n{agent.name()} is writing the code. This can take a few minutes.")
    try:
        agent.run(d, agent.instructions(prompt, kind, branch, test_cmd, new_service), stream=T.write)
    except RuntimeError as e:
        raise Fail(str(e))
    cur = r.output("git", "rev-parse", "--abbrev-ref", "HEAD")
    if cur != branch:
        raise Fail(f"the agent left {d} on \"{cur}\" instead of {branch}; check it before going on")
    r.run("git", "add", "-A")
    dirty = r.output("git", "status", "--porcelain")
    after = r.output("git", "rev-parse", "HEAD")
    msg = ["commit", "-m", agent.subject(prompt), "-m", prompt, "-m", f"{agent.TRAILER}: {id_}"]
    if not dirty:
        if after == before:
            raise Fail("the coding agent made no changes; try a clearer prompt")
        msg.append("--allow-empty")  # the agent committed its own work; mark it
    r.run("git", *msg)
    stat = r.output("git", "diff", "--shortstat", f"{before}..HEAD").strip()
    T.say(f"Committed the agent's work on {branch}: {stat}")


# ---------------------------------------------------------------- tak new
def cmd_new(T, args):
    full = ["new"] + args
    fs = new_flags("new")
    fs.string("group", "com.example"); fs.string("dir", "."); fs.int("port", 8080); fs.string("github")
    fs.string("template", "spring-boot"); fs.string("branch"); fs.bool("skip-tests"); fs.string("prompt")
    fs.string("agent"); fs.bool("local")
    pos = parse(fs, args, T)
    if len(pos) > 1 or (not pos and not fs.prompt):
        raise Fail('usage: tak new <name> [flags], or tak new --prompt "..." to name it from the prompt')
    if pos:
        name = pos[0]
    else:
        name = naming.service(fs.prompt)
        if not name:
            raise Fail('could not pick a service name from the prompt; give one: tak new <name> --prompt "..."')
        T.say("Service name from your prompt: " + name)
    dest = os.path.normpath(os.path.join(fs.dir, name))
    agent.select(fs.agent)
    if fs.prompt:
        try:
            agent.check()
        except RuntimeError as e:
            raise Fail(str(e))
    feat = fs.branch or "feature/scaffold-" + name
    try:
        gitflow.valid_branch(feat)
        need("git")
    except (ValueError, CommandError) as e:
        raise Fail(str(e))
    r = Runner(dest, T.say, fs.dry_run)
    g = make_gate(fs, T, full)
    if os.path.exists(os.path.join(dest, ".git")) and (fs.github or fs.prompt):
        T.say(f"Using the existing service in {dest}.")
    else:
        try:
            files = scaffold.render(fs.template, dest, scaffold.Options(name, fs.group, fs.port))
        except (ValueError, FileExistsError) as e:
            raise Fail(str(e))
        T.say(f"Created {dest} from the {fs.template} template ({len(files)} files).")
        # main only gets an empty root commit (a PR needs a base); the code goes on a feature branch.
        for step in (["git", "init", "-b", "main"], ["git", "commit", "--allow-empty", "-m", "Initial commit"],
                     ["git", "switch", "-c", feat], ["git", "add", "."],
                     ["git", "commit", "-m", f"Scaffold {name} with Taksha"]):
            r.run(*step)
    if fs.prompt:
        code_with_agent(g, r, T, dest, fs.prompt, feat, True)
    if not fs.github:
        if fs.prompt and not fs.skip_tests:
            tr = run_tests(dest, T, fs.dry_run)
            T.say(f"\nYour code is ready on {feat}{tr.summary()}.")
        T.say(f"Local repository ready on branch {feat} (main has only an empty first commit).")
        login = "" if fs.local or fs.dry_run else gh_login()
        later = "tak new " + name + (f" --dir {fs.dir}" if fs.dir != "." else "")
        T.say(f"To publish it and open a PR into main, run: {later} --github {login or '<owner>'}")
        return
    try:
        need("gh")
        branch = feat
        if not fs.dry_run:
            cur = r.output("git", "rev-parse", "--abbrev-ref", "HEAD")
            try:
                gitflow.valid_branch(cur)
            except ValueError as e:
                raise Fail(f"{dest} is on \"{cur}\": {e}. Move the code to a feature branch first (git switch -c feature/scaffold-{name})")
            branch = cur
    except CommandError as e:
        raise Fail(str(e))
    repo = f"{fs.github}/{name}"
    has_origin = True
    try:
        r.output("git", "remote", "get-url", "origin")
    except CommandError:
        has_origin = False
    if not has_origin or fs.dry_run:
        g.ask(Request("repo", f"Create a new private GitHub repository named {repo}", repo,
                      [f"gh repo create {repo} --private --source . --remote origin",
                       "git push origin main   (only the empty first commit, as the PR base)",
                       f"Your code stays on {branch} until you approve the PR step"]))
        r.run("gh", "repo", "create", repo, "--private", "--source", ".", "--remote", "origin")
        r.run("git", "push", "origin", "main")
        T.say(f"Created github.com/{repo}.")
    if fs.skip_tests:
        tr = TestResult(skipped=True)
        T.say("Skipping tests (--skip-tests).")
    else:
        tr = run_tests(dest, T, fs.dry_run)
    T.say(f"\nYour initial code is ready on {branch}{tr.summary()}.")
    g.ask(Request("pr", f"Open a pull request from {branch} into main on {repo}", f"{repo}:{branch}",
                  tr.details() + [f"git push -u origin {branch}", f"gh pr create --base main --head {branch}",
                                  "Post Taksha's review comment on the PR"]))
    r.run("git", "push", "-u", "origin", branch)
    url = create_pr(r, T, "main", branch, f"Scaffold {name} with Taksha", f"First code for {name}, opened by Taksha.")
    post_review(r, T, dest, url, branch, "main", tr)
    T.say(f"Next: review the PR, then run `tak change merge <number>` in {dest}.")
    T.say(f"After that, add CI/CD to it: `tak pipeline` in {dest} (build, tests, security scan and image release).")


# ---------------------------------------------------------------- tak change
def cmd_change(T, args):
    if not args:
        raise Fail("usage: tak change start|pr|push|merge ...")
    full = ["change"] + args
    sub, args = args[0], args[1:]
    fs = new_flags("change " + sub)
    for n in ("repo", "base", "branch", "ticket", "desc", "path", "dir", "title", "prompt", "agent"):
        fs.string(n)
    fs.v["body"] = "Opened by Taksha. Review, comment, and approve when ready."
    fs._defs["body"] = ("s", fs.v["body"])
    fs.bool("skip-tests")
    pos = parse(fs, args, T)
    g = make_gate(fs, T, full)
    f = gitflow.Flow(Runner(None, T.say, fs.dry_run), g)

    if sub == "start":
        if fs.path:
            ab = os.path.abspath(fs.path)
            if not os.path.exists(os.path.join(ab, ".git")):
                raise Fail(f"{ab} is not a git repository (no .git folder)")
            fs.v["path"] = fs.v["dir"] = ab
            if not fs.base:
                fs.v["base"] = gitflow.current_branch(ab)
            if not fs.base or fs.base == "HEAD":
                raise Fail("could not tell the folder's current branch; give --base")
        elif not fs.repo or not fs.base:
            raise Fail("give --repo and --base to clone a repository, or --path for one already on this computer")
        agent.select(fs.agent)
        if fs.prompt:
            try:
                agent.check()
            except RuntimeError as e:
                raise Fail(str(e))
        branch = fs.branch
        if not branch:
            desc = fs.desc or (fs.prompt if not fs.ticket else "")
            if not desc and not fs.ticket:
                raise Fail("give --branch, or --prompt, --desc or --ticket to get a suggested name")
            branch = gitflow.suggest_branch(fs.ticket, desc)
            T.say("Suggested branch: " + branch)
        dir_ = fs.dir or os.path.basename(fs.repo).removesuffix(".git")
        try:
            need("git")
            if fs.path:
                f.start_local(fs.path, fs.base, branch)
            else:
                f.start(fs.repo, fs.base, branch, dir_)
        except (CommandError, ValueError) as e:
            raise Fail(str(e))
        publish = ""
        if fs.path and not fs.dry_run and not gitflow.has_remote(fs.path):
            publish = (f"\n{fs.path} is not on GitHub yet, so there is no PR to open. To publish it as a private repo and "
                       f"open a PR (tak checks your GitHub sign-in and asks you first):\n  tak publish --path {fs.path}\n")
        if not fs.prompt:
            if publish:
                T.write(f"Ready: make your changes in {dir_} on {branch} and run `tak test`.{publish}")
                return
            T.say(f"Ready: make your changes in {dir_}, run the tests, then `tak change pr --base {fs.base} --title ...`.")
            return
        r = Runner(dir_, T.say, fs.dry_run)
        code_with_agent(g, r, T, dir_, fs.prompt, branch, False)
        if not fs.skip_tests:
            tr = run_tests(dir_, T, fs.dry_run)
            T.say(f"\nYour change is ready on {branch}{tr.summary()}.")
        if publish:
            T.write(f"Look at the change with `git show` in {dir_}.{publish}")
            return
        T.say(f"Next: cd {dir_}, look at the change (git show), then `tak change pr --base {fs.base} --title ...`.")
    elif sub in ("pr", "push"):
        if sub == "pr" and (not fs.base or not fs.title):
            raise Fail("--base and --title are required")
        try:
            need("git", *(["gh"] if sub == "pr" else []))
        except CommandError as e:
            raise Fail(str(e))
        if sub == "pr" and not fs.dry_run:
            cur = gitflow.current_branch(".")
            if cur:
                try:
                    gitflow.valid_branch(cur)
                    why = gitflow.nothing_to_pr(".", fs.base, cur)
                    if why:
                        raise Fail(why)
                except ValueError:
                    pass
        if fs.skip_tests:
            tr = TestResult(skipped=True)
            T.say("Skipping tests (--skip-tests)." + (" Say so in the PR description." if sub == "pr" else ""))
        else:
            tr = run_tests(".", T, fs.dry_run)
        try:
            if sub == "push":
                branch = f.push_only(tr.details())
                T.say(f"Pushed {branch}. No pull request was opened; `tak change pr --base <branch> --title ...` opens one later.")
                return
            branch = f.push_for_pr(fs.base, tr.details())
            url = create_pr(f.r, T, fs.base, branch, fs.title, fs.body)
        except (ValueError, CommandError) as e:
            raise Fail(str(e))
        post_review(f.r, T, ".", url, branch, fs.base, tr)
    elif sub == "merge":
        if len(pos) != 1:
            raise Fail("usage: tak change merge <pr-number>")
        try:
            need("gh")
            f.merge(pos[0])
        except CommandError as e:
            raise Fail(str(e))
        if not fs.dry_run:
            after_merge(f.r, T, pos[0])
    else:
        raise Fail(f"unknown change step \"{sub}\" (use start, pr, push or merge)")


def after_merge(r: Runner, T, pr):
    q = Runner(r.dir)

    def out(*a):
        try:
            return q.output(*a)
        except CommandError:
            return ""
    head = out("gh", "pr", "view", pr, "--json", "headRefName", "--jq", ".headRefName")
    base = out("gh", "pr", "view", pr, "--json", "baseRefName", "--jq", ".baseRefName")
    cur = out("git", "rev-parse", "--abbrev-ref", "HEAD")
    T.say(f"Merged PR {pr}.")
    if base and cur == head and cur != base:
        try:
            if q.output("git", "status", "--porcelain", "--", ".", ":!.taksha") == "":
                r.run("git", "switch", base)
                r.run("git", "pull", "--ff-only", "origin", base)
                T.say(f"This folder is now on {base} with the merged code ({cur} stays here until you delete it).")
        except CommandError:
            pass
    T.say("Next: once the release workflow has built the image, `tak deploy` (it stops at the apply gate with the cost); for the next change, `tak`.")


# ---------------------------------------------------------------- approve / reject
def cmd_approve(T, args):
    root = os.getcwd()
    try:
        p = gatemod.load(root)
    except (gatemod.NoPending, ValueError) as e:
        raise Fail(str(e))
    T.say(f"Approving {p['request']['step']}: {p['request']['title']}")
    typed = ""
    want = p["request"].get("confirm", "")
    if want:
        typed = T.ask(f'This cannot be undone. Type "{want}" to confirm', "")
    try:
        p = gatemod.approve(root, typed)
    except (gatemod.NoPending, ValueError) as e:
        raise Fail(str(e))
    os.chdir(p["dir"])
    State.approval = p
    try:
        return run_cli(T, p["args"])
    finally:
        State.approval = None


def cmd_reject(T, args):
    try:
        p = gatemod.reject(os.getcwd())
    except (gatemod.NoPending, ValueError) as e:
        raise Fail(str(e))
    T.say(f"Rejected {p['request']['step']}: {p['request']['title']}. Nothing was changed.")


# ---------------------------------------------------------------- small commands
def cmd_status(T, args):
    r = Runner(None, T.say)
    try:
        T.say("Branch: " + r.output("git", "rev-parse", "--abbrev-ref", "HEAD"))
    except CommandError:
        T.say("Not inside a git repository.")
    try:
        pr = r.output("gh", "pr", "view", "--json", "number,state,reviewDecision", "--jq",
                      '"PR #\\(.number): \\(.state), review \\(.reviewDecision)"')
        if pr:
            T.say(pr)
    except (CommandError, OSError):
        pass
    p = project.detect(".")
    if p:
        T.say(f"Project: {p[0]} (tests: {' '.join(p[1])})")
    try:
        pe = gatemod.load(".")
        T.say(f"Waiting for approval: {pe['request']['step']}: {pe['request']['title']} (run `tak approve` or `tak reject`)")
    except Exception:
        pass
    try:
        lines = Path(".taksha/log.jsonl").read_text(encoding="utf-8").strip().split("\n")
    except OSError:
        T.say("No gate decisions recorded here yet.")
        return
    T.say("Last gate decisions:")
    for l in lines[-5:]:
        T.say("  " + l)


def cmd_doctor(T, args):
    find_tool("gh")
    T.say("tak doctor: checking what tak needs here.")
    n = doctor.report(T.say, doctor.run(os.getcwd(), which=lambda x: shutil.which(x)))
    if n:
        raise Fail(f"{n} required check(s) failed")


def cmd_integrations(T, args):
    cat = catalog.Catalog.load()
    for cl in cat.data["clouds"]:
        if args and args[0].lower() != cl["id"]:
            continue
        T.say(f"{cl['name']}:")
        for i in cat.for_cloud(cl["id"]):
            T.say(f"  {i['category']:<9} {i['name']}")
    T.say('Describe the work in the guided `tak` (for example "connect to postgres on aws") and tak asks the right questions.')


def cmd_check(T, args):
    full = ["check"] + args
    fs = new_flags("check")
    pos = parse(fs, args, T)
    if pos:
        raise Fail("usage: tak check")
    d = os.getcwd()
    p = project.detect(d)
    if not p:
        raise Fail("could not tell how this service is built, so tak cannot run its connection check (looked for Maven, Gradle, Go, npm, Python, Rust and a Makefile test target)")
    g = make_gate(fs, T, full)
    g.ask(Request("check", "Check the connection to the real resource (read only)", d,
                  [f"runs `{' '.join(p[1])}` with TAKSHA_DB_CHECK=1, so the service's connection check test runs",
                   "it connects and reads one row; it must never write",
                   "it uses the credentials already in your environment; tak never sees them",
                   "nothing is changed in the cloud"]))
    State.test_env = {"TAKSHA_DB_CHECK": "1"}
    try:
        run_tests(d, T, fs.dry_run)
    except Fail as e:
        raise Fail(f"the connection check failed: {e}")
    finally:
        State.test_env = {}
    T.say("\nThe connection check passed.")


class TermAsker:
    def __init__(self, T):
        self.T = T

    def ask(self, q, options):
        if options:
            q += f" ({' / '.join(options)})"
        try:
            return self.T.ask(q, "")
        except EOFError:
            raise Fail("no answer (input ended)")

    def confirm(self, q):
        return self.ask(q + " (y/n)", None).lower() in ("y", "yes")


def cmd_agent(T, args):
    if under_agent():
        raise Fail("tak agent asks you questions, so it must be run by a person, not from inside an AI agent")
    goal = " ".join(args).strip()
    if not goal:
        raise Fail('usage: tak agent "what you want, e.g. connect employee-service to Postgres"')
    try:
        agent.check()
        summary = loop.run(goal, os.getcwd(), agent.think, TermAsker(T), looptools.default_tools(), T.say)
    except (RuntimeError, ValueError, loop.Stopped) as e:
        raise Fail(str(e))
    T.say("\n" + summary)
    T.say("\nNothing was changed. Every decision is in .taksha/agent-log.jsonl.")


def cmd_update(T, args):
    fs = FlagSet("update")
    fs.bool("check"); fs.string("version")
    parse(fs, args, T)
    try:
        tag = fs.version if fs.version else upd.latest()
    except RuntimeError as e:
        raise Fail(f"could not reach GitHub to check for updates: {e}")
    if fs.version and not tag.startswith("v"):
        tag = "v" + tag
    if not fs.version and not upd.newer(tag, __version__) and __version__ != "dev":
        T.say(f"tak {__version__} is the latest version.")
        return
    if fs.check:
        T.say(f"tak {tag.lstrip('v')} is available (you have {__version__}). Run `tak update` to install it.")
        return
    rc = upd.update(__version__, T.say, fetch=lambda: tag)
    if rc:
        raise Fail("the update did not finish")


def cmd_serve(T, args):
    from . import console
    fs = FlagSet("serve")
    fs.string("addr", "127.0.0.1:7777"); fs.bool("no-open")
    parse(fs, args, T)
    if not console.loopback(fs.addr):
        raise Fail(f"tak serve listens on this computer only; use 127.0.0.1:<port> or localhost:<port>, not {fs.addr}")
    if not person_at_terminal():
        raise Fail("start tak serve yourself in your own terminal: its link lets whoever has it approve gates, so it is only printed there")
    host, port = fs.addr.rsplit(":", 1)

    def run_self(d, a, stdin, out):
        p = subprocess.run([sys.executable, "-m", "tak", *a], cwd=d, input=stdin, text=True, stdout=subprocess.PIPE,
                           stderr=subprocess.STDOUT, env=dict(os.environ, TAKSHA_VIA="web"))
        out(p.stdout)
        if p.returncode not in (0, 3):
            raise RuntimeError(f"exit status {p.returncode}")  # 3: stopped at its next gate; the page shows it
    try:
        srv, c = console.serve(os.getcwd(), console.new_token(), host, int(port), run_self)
    except OSError as e:
        raise Fail(f"cannot listen on {fs.addr} (is tak serve already running?): {e}")
    c.addr = f"{host}:{srv.server_address[1]}"
    link = f"http://{c.addr}/?t={c.token}"
    T.say(f"Taksha console for {os.getcwd()}\n\n  {link}\n\nOpen that link in your browser. Keep it private: it can approve gates.\nPress Ctrl+C to stop.")
    if not fs.no_open:
        import webbrowser
        webbrowser.open(link)
    try:
        srv.serve_forever()
    except KeyboardInterrupt:
        pass


# ---------------------------------------------------------------- tak pipeline
def cmd_pipeline(T, args):
    if args and args[0] == "status":
        return cmd_pipeline_status(T, args[1:])
    full = ["pipeline"] + args
    fs = new_flags("pipeline")
    fs.string("base", "main"); fs.string("branch", "feature/taksha-pipeline"); fs.string("only"); fs.bool("force")
    pos = parse(fs, args, T)
    if pos:
        raise Fail("usage: tak pipeline [--base main] [--only ci,security,release] [--force], or tak pipeline status")
    d = os.getcwd()
    if not os.path.exists(os.path.join(d, ".git")):
        raise Fail("run tak pipeline in the root of a git repository")
    p = project.detect(d)
    if not p:
        raise Fail("could not tell how this repo is built (looked for Maven, Gradle, Go, npm, Python, Rust and a Makefile test target)")
    try:
        files = pipe.generate(d, p, fs.base, pipe.parse_only(fs.only), fs.force)
    except ValueError as e:
        raise Fail(str(e))
    T.say(f"Detected a {p[0]} project (tests: {' '.join(p[1])}).")
    write, h = [], hashlib.sha256()
    for f in files:
        if f.skip:
            T.say(f"  skip  {f.path}: {f.skip}")
            continue
        T.say(f"  add   {f.path}: {f.purpose}")
        write.append(f)
        h.update((f.path + "\n" + f.content).encode())
    if not write:
        T.say("Nothing to add: the pipeline is already in place.")
        return
    git = Runner(d, T.say)
    try:
        cur = git.output("git", "rev-parse", "--abbrev-ref", "HEAD")
    except CommandError as e:
        raise Fail(str(e))
    target, create = cur, False
    if cur in gitflow.PROTECTED or cur == fs.base or cur == "HEAD":
        target, create = fs.branch, True
    try:
        gitflow.valid_branch(target)
    except ValueError as e:
        raise Fail(str(e))
    g = make_gate(fs, T, full)
    details = [f"git switch -c {target} (you are on {cur}, which is never worked on directly)"] if create else []
    details += [f"write {f.path}: {f.purpose}" for f in write]
    details.append(f"git commit the workflows on {target} (nothing is pushed)")
    g.ask(Request("pipeline", f"Add {len(write)} CI/CD workflow(s) on {target}", f"{target}@{h.hexdigest()[:12]}", details))
    r = Runner(d, T.say, fs.dry_run)
    try:
        if create:
            try:
                git.output("git", "rev-parse", "--verify", "--quiet", "refs/heads/" + target)
                r.run("git", "switch", target)
            except CommandError:
                r.run("git", "switch", "-c", target)
        for f in write:
            T.say("write " + f.path)
            if fs.dry_run:
                continue
            (Path(d) / pipe.DIR).mkdir(parents=True, exist_ok=True)
            (Path(d) / f.path).write_text(f.content, encoding="utf-8")
        r.run("git", "add", "--", *[f.path for f in write])
        r.run("git", "commit", "-m", "Add Taksha CI/CD pipeline\n\n" + "".join(f"- {f.path}: {f.purpose}\n" for f in write))
    except CommandError as e:
        raise Fail(str(e))
    T.say(f"\nCommitted the pipeline on {target}. Nothing was pushed.")
    T.say(f'Next: tak change pr --base {fs.base} --title "Add CI/CD pipeline"   (stops at the pr gate)')
    T.say("After the PR is open: tak pipeline status   (shows the runs and why any failed)")


def failure_hint(log: str) -> str:
    l = log.lower()
    if ("tests run:" in l and "failures:" in l) or "--- fail" in l or "failed tests" in l:
        return "a test failed; run `tak test` locally to reproduce it, fix it on this branch and push again."
    if "denied: permission_denied" in l or "403 forbidden" in l:
        return "the workflow could not push the image; check Settings > Actions > General > Workflow permissions allows read and write, or the package's access settings."
    if "advanced security must be enabled" in l or "code scanning is not enabled" in l:
        return "code scanning needs a public repo or GitHub Advanced Security; delete taksha-security.yml or make the repo public."
    if "could not resolve dependencies" in l or "npm err! code e404" in l or "no matching distribution" in l:
        return "a dependency could not be downloaded; check its name and version, and any private registry credentials."
    if any(w in l for w in ("gofmt", "spotless", "prettier", "lint")):
        return "a format or lint check failed; run the formatter locally and commit the result."
    return ""


def cmd_pipeline_status(T, args):
    fs = FlagSet("pipeline status")
    fs.string("branch"); fs.int("limit", 10); fs.int("lines", 30)
    parse(fs, args, T)
    try:
        need("gh")
    except CommandError:
        raise Fail("tak pipeline status needs the GitHub CLI: https://cli.github.com, then gh auth login")
    r = Runner(None, T.say)
    branch = fs.branch
    try:
        if not branch:
            try:
                branch = r.output("git", "rev-parse", "--abbrev-ref", "HEAD")
            except CommandError:
                raise Fail("run it inside a git repository, or pass --branch")
        raw = r.output("gh", "run", "list", "--branch", branch, "--limit", str(fs.limit), "--json",
                       "databaseId,workflowName,status,conclusion,url,headBranch,event")
    except CommandError as e:
        raise Fail(str(e))
    try:
        runs = json.loads(raw or "[]")
    except ValueError as e:
        raise Fail(f"could not read gh run list output: {e}")
    if not runs:
        T.say(f"No workflow runs on {branch} yet. Push the branch or open the PR to start them.")
        return
    seen, latest = set(), []
    for x in runs:
        if x["workflowName"] not in seen:
            seen.add(x["workflowName"])
            latest.append(x)
    T.say(f"Latest runs on {branch}:")
    failed = 0
    for x in latest:
        state = x["conclusion"] if x["status"] == "completed" else x["status"]
        if x["status"] != "completed":
            mark = "... "
        elif x["conclusion"] in ("failure", "timed_out", "startup_failure"):
            mark, failed = "FAIL", failed + 1
        elif x["conclusion"] in ("skipped", "cancelled", "neutral"):
            mark = "skip"
        else:
            mark = "ok  "
        T.say(f"  {mark} {x['workflowName']:<24} {state:<11} {x['url']}")
    for x in latest:
        if x["status"] != "completed" or x["conclusion"] not in ("failure", "timed_out"):
            continue
        T.say(f"\n== {x['workflowName']} failed: last {fs.lines} log lines of the failing step ==")
        try:
            log = r.output("gh", "run", "view", str(x["databaseId"]), "--log-failed")
        except CommandError as e:
            T.say(f"(could not read the log: {e})")
            continue
        T.say("\n".join(log.split("\n")[-fs.lines:]))
        hint = failure_hint(log)
        if hint:
            T.say("Hint: " + hint)
    if failed:
        raise Fail(f"{failed} workflow(s) failed on {branch}")


# ---------------------------------------------------------------- tak deploy / destroy
AWS_HELP = "install the AWS CLI (https://aws.amazon.com/cli/) and sign in with `aws configure` or `aws sso login`"
AZURE_HELP = "install the Azure CLI (https://aka.ms/azcli) and sign in with `az login`"
GCP_HELP = ("install the gcloud CLI (https://cloud.google.com/sdk/docs/install), then run `gcloud auth login`, "
            "`gcloud auth application-default login` and `gcloud config set project <id>`")


def cloud_setup(cloud, r: Runner):
    c = dep.lookup(cloud)
    if not c:
        raise Fail(f"cloud \"{cloud}\" is not supported; choose one of {', '.join(dep.CLOUDS)}")
    if not shutil.which("terraform"):
        raise Fail("terraform is not installed: https://developer.hashicorp.com/terraform/install")
    account, extra = "", []

    def out(*a):
        try:
            return r.output(*a)
        except CommandError:
            return ""
    if c.name == "aws":
        if not shutil.which("aws"):
            raise Fail("the AWS CLI is not installed: " + AWS_HELP)
        acct = out("aws", "sts", "get-caller-identity", "--query", "Account", "--output", "text")
        if not acct:
            raise Fail("the AWS CLI is not signed in: " + AWS_HELP)
        account = "AWS account " + acct
    elif c.name == "azure":
        if not shutil.which("az"):
            raise Fail("the Azure CLI is not installed: " + AZURE_HELP)
        sub = out("az", "account", "show", "--query", "id", "-o", "tsv")
        if not sub:
            raise Fail("the Azure CLI is not signed in: " + AZURE_HELP)
        account, extra = "Azure subscription " + sub, ["subscription_id=" + sub]
    else:
        if not shutil.which("gcloud"):
            raise Fail("the gcloud CLI is not installed: " + GCP_HELP)
        proj = out("gcloud", "config", "get-value", "project")
        if not proj or proj == "(unset)":
            raise Fail("no GCP project is set: " + GCP_HELP)
        if not out("gcloud", "auth", "application-default", "print-access-token"):
            raise Fail("Terraform cannot sign in to GCP yet: run `gcloud auth application-default login`")
        account, extra = "GCP project " + proj, ["project=" + proj]
    return c, account, extra


def file_hash(path) -> str:
    return hashlib.sha256(Path(path).read_bytes()).hexdigest()[:16]


def planned(tf: Runner, plan_path) -> dep.Summary:
    return dep.parse_plan(tf.output("terraform", "show", "-json", plan_path))


def tf_outputs(tf: Runner) -> dict:
    raw = json.loads(tf.output("terraform", "output", "-json") or "{}")
    return {k: str(v.get("value")) for k, v in raw.items()}


def wait_budget():
    total, step = 180.0, 5.0
    try:
        v = int(os.environ.get("TAKSHA_DEPLOY_WAIT", ""))
        if v >= 0:
            total = float(v)
            if total < step:
                step = total / 4
    except ValueError:
        pass
    return total, step


def check_live(T, url, log_hint, deadline, step):
    import urllib.error
    import urllib.request
    T.say(f"Checking {url} ...")
    start = said = time.time()
    while True:
        status, code = "no answer", 0
        try:
            with urllib.request.urlopen(url, timeout=10) as resp:
                code, status = resp.status, f"{resp.status}"
        except urllib.error.HTTPError as e:
            code, status = e.code, f"{e.code} {e.reason}"
        except (urllib.error.URLError, OSError):
            pass
        if code and code < 400:
            T.say(f"Live: {url} answered {code}.")
            return
        if time.time() > deadline:
            raise Fail(f"{url} gave {status}; see the logs: {log_hint}")
        if time.time() - said >= 30:
            T.say(f"  not answering yet after {int(time.time() - start)}s; new services can take a few minutes to start...")
            said = time.time()
        time.sleep(step)


def smoke_aws(tf, T, path):
    o = tf_outputs(tf)
    cluster, service, region, logs = o.get("cluster_name", ""), o.get("service_name", ""), o.get("region", ""), o.get("log_group", "")
    if not cluster or not service:
        raise Fail("terraform outputs lack cluster_name or service_name; was the deploy applied?")
    aws = Runner(None, T.say)

    def q(*a):
        try:
            return aws.output("aws", *a)
        except CommandError:
            return ""
    total, step = wait_budget()
    deadline, ip = time.time() + total, ""
    while True:
        task = q("ecs", "list-tasks", "--cluster", cluster, "--service-name", service, "--desired-status", "RUNNING",
                 "--region", region, "--query", "taskArns[0]", "--output", "text")
        if task and task != "None":
            eni = q("ecs", "describe-tasks", "--cluster", cluster, "--tasks", task, "--region", region, "--query",
                    "tasks[0].attachments[0].details[?name=='networkInterfaceId'].value | [0]", "--output", "text")
            if eni and eni != "None":
                ip = q("ec2", "describe-network-interfaces", "--network-interface-ids", eni, "--region", region,
                       "--query", "NetworkInterfaces[0].Association.PublicIp", "--output", "text")
                ip = "" if ip == "None" else ip
        if ip or time.time() > deadline:
            break
        time.sleep(step)
    if not ip:
        raise Fail(f"the task has no public IP yet; see its logs: aws logs tail {logs} --since 10m --region {region}")
    url = f"http://{ip}:{o.get('port') or '8080'}{path}"
    check_live(T, url, f"aws logs tail {logs} --since 10m --region {region}", deadline, step)
    T.say("The IP changes when the task restarts. Stop paying with `tak destroy`.")


def smoke_url(tf, T, c, path):
    o = tf_outputs(tf)
    base = o.get("url", "").rstrip("/")
    if not base:
        raise Fail("terraform outputs lack url; was the deploy applied?")
    hint = f"gcloud run services logs read {o.get('service_name')} --region {o.get('region')} --limit 50"
    if c.name == "azure":
        hint = f"az containerapp logs show -n {o.get('service_name')} -g {o.get('resource_group')} --tail 50"
    total, step = wait_budget()
    check_live(T, base + path, hint, time.time() + total, step)
    T.say(f"It scales to zero when idle, so the first request after a pause is slower. Stop it with `tak destroy --cloud {c.name}`.")


def cmd_deploy(T, args):
    full = ["deploy"] + args
    fs = new_flags("deploy")
    fs.string("cloud", "aws"); fs.string("name"); fs.string("image"); fs.string("region"); fs.int("port", 0)
    fs.int("cpu", 256); fs.int("memory", 512); fs.string("budget-email"); fs.string("health-path"); fs.bool("no-smoke")
    pos = parse(fs, args, T)
    if pos:
        raise Fail("usage: tak deploy [--cloud aws|azure|gcp] [--name <service>] [--image <image>] [--region <region>]")
    d = os.getcwd()
    r = Runner(d, T.say)
    c, account, extra = cloud_setup(fs.cloud, r)
    region = fs.region or c.region
    budget = fs.budget_email
    if budget and c.name != "aws":
        T.say(f"Note: --budget-email is for AWS only; set a budget for {c.label} in its console.")
        budget = ""
    o = dep.Options(dep.service_name(fs.name) or dep.service_name(os.path.basename(d)), fs.image, region,
                    fs.port, fs.cpu, fs.memory, budget, extra)
    if not o.image:
        try:
            remote = r.output("git", "remote", "get-url", "origin")
        except CommandError:
            remote = ""
        o.image = dep.image_from_remote(remote)
        if not o.image:
            raise Fail("could not work out the image from the git remote; pass --image <registry/name:tag>")
    if not o.port:
        o.port = dep.port_from_dockerfile(os.path.join(d, "Dockerfile")) or 8080
    health = fs.health_path
    if not health:
        p = project.detect(d)
        health = "/actuator/health" if p and p[0] in ("maven", "gradle") else "/"
    tf_dir = dep.dir_for(d, c.name)
    try:
        wrote = dep.write(tf_dir, c.name)
    except ValueError as e:
        raise Fail(str(e))
    if wrote:
        b = gitflow.current_branch(".")
        try:
            gitflow.valid_branch(b)
            T.say(f"Wrote Terraform to deploy/{c.name}/. Commit it on {b} and open a PR with `tak change pr` so it is reviewed like code.")
        except ValueError:
            T.say(f"Wrote Terraform to deploy/{c.name}/. Have it reviewed like code: `git switch -c feature/deploy-{c.name}`, commit it, then `tak change pr`.")
    else:
        T.say(f"Using the Terraform in deploy/{c.name}/.")
    g = make_gate(fs, T, full)
    tf = Runner(str(tf_dir), T.say, fs.dry_run)
    plan_dir = Path(d) / ".taksha"
    plan_dir.mkdir(parents=True, exist_ok=True)
    plan_path = str(plan_dir / f"{c.name}.tfplan")
    sum_, ref = None, ""
    want = g.approved_ref("apply")
    try:
        if want:
            try:
                if file_hash(plan_path) == want:
                    ref = want
                    sum_ = planned(tf, plan_path)
                    T.say("Applying the plan you approved.")
                else:
                    raise OSError
            except OSError:
                T.say("The saved plan changed since you approved it, so Taksha plans again and asks again.")
                ref = ""
        if not ref:
            tf.run("terraform", "init", "-input=false")
            tf.run("terraform", "plan", "-input=false", f"-out={plan_path}", *o.vars())
            if fs.dry_run:
                return
            sum_ = planned(tf, plan_path)
            ref = file_hash(plan_path)
        if sum_.none():
            T.say("Nothing to change: the cloud already matches.")
            Path(plan_path).unlink(missing_ok=True)
        else:
            details = [f"{account}, region {o.region}, on {c.runtime}",
                       f"image {o.image} on port {o.port}, {o.cpu} CPU units / {o.memory} MiB",
                       c.cost_note(o.cpu, o.memory), "plan: " + str(sum_)]
            for i, res in enumerate(sum_.resources):
                if i == 15:
                    details.append(f"... and {len(sum_.resources) - 15} more")
                    break
                details.append("  " + res)
            details.append("stop paying any time with `tak destroy`")
            g.ask(Request("apply", f"Deploy {o.service} to {c.label} ({o.region}): {sum_}", ref, details))
            tf.run("terraform", "apply", "-input=false", plan_path)
            Path(plan_path).unlink(missing_ok=True)
            T.say(f"\nDeployed {o.service}.")
    except CommandError as e:
        raise Fail(str(e))
    if fs.no_smoke:
        return
    try:
        smoke_aws(tf, T, health) if c.name == "aws" else smoke_url(tf, T, c, health)
    except CommandError as e:
        raise Fail(str(e))


def cmd_destroy(T, args):
    full = ["destroy"] + args
    fs = new_flags("destroy")
    fs.string("cloud", "aws")
    parse(fs, args, T)
    d = os.getcwd()
    c, account, extra = cloud_setup(fs.cloud, Runner(d, T.say))
    tf_dir = str(dep.dir_for(d, c.name))
    tf = Runner(tf_dir, T.say, fs.dry_run)
    try:
        o = tf_outputs(Runner(tf_dir, T.say))
    except (CommandError, ValueError, OSError):
        o = {}
    if not o.get("service_name"):
        T.say(f"Nothing deployed to {c.name} from this folder (no Terraform state in deploy/{c.name}/).")
        return
    g = make_gate(fs, T, full)
    plan_path = str(Path(d) / ".taksha" / f"{c.name}-destroy.tfplan")
    sum_, ref = None, ""
    want = g.approved_ref("destroy")
    try:
        if want:
            try:
                if file_hash(plan_path) == want:
                    ref, sum_ = want, planned(tf, plan_path)
            except OSError:
                pass
        if not ref:
            v = dep.Options(o["service_name"], o.get("image", ""), o.get("region", ""), int(o.get("port") or 0), 256, 512, "", extra)
            Path(plan_path).parent.mkdir(parents=True, exist_ok=True)
            tf.run("terraform", "plan", "-destroy", "-input=false", f"-out={plan_path}", *v.vars())
            if fs.dry_run:
                return
            sum_ = planned(tf, plan_path)
            ref = file_hash(plan_path)
        details = [f"{account}, region {o.get('region')}", "plan: " + str(sum_)] + ["  " + x for x in sum_.resources]
        details.append("type the service name at `tak approve` to confirm")
        g.ask(Request("destroy", f"Destroy {o['service_name']} on {c.label} ({o.get('region')}): {sum_.destroy} resource(s)",
                      ref, details, confirm=o["service_name"]))
        tf.run("terraform", "apply", "-input=false", plan_path)
        Path(plan_path).unlink(missing_ok=True)
    except CommandError as e:
        raise Fail(str(e))
    T.say(f"\nDestroyed {o['service_name']}. Nothing is left running for it on {c.label}.")


# ---------------------------------------------------------------- tak publish
def ensure_gh(T) -> None:
    if find_tool("gh"):
        return
    raise Fail("publishing needs the GitHub CLI. Install it (Windows: winget install GitHub.cli; macOS: brew install gh; "
               "others: https://cli.github.com), open a new terminal so it is found, then run this again. "
               "Everything tak needs: `tak doctor`, or docs/prerequisites.md")


def cmd_publish(T, args):
    full = ["publish"] + args
    fs = new_flags("publish")
    fs.string("path", "."); fs.string("github"); fs.string("base"); fs.string("title"); fs.bool("skip-tests")
    parse(fs, args, T)
    d = os.path.abspath(fs.path)
    try:
        need("git")
        os.chdir(d)
    except (CommandError, OSError) as e:
        raise Fail(f"no folder {d}: {e}" if isinstance(e, OSError) else str(e))
    if person_at_terminal():
        from .start import Asker, ask_gates_here
        undo = ask_gates_here(Asker(T))
        try:
            return _publish(T, full, fs, d)
        finally:
            undo()
    return _publish(T, full, fs, d)


def _publish(T, full, fs, d):
    r, q = Runner(d, T.say, fs.dry_run), Runner(d, T.say)

    def ok(s):
        T.say("  ok  " + s)

    def out(*a):
        try:
            return q.output(*a)
        except CommandError:
            return None
    T.say(f"Checking {d} before pushing:")
    if not os.path.exists(os.path.join(d, ".git")):
        raise Fail(f"{d} is not a git repository (no .git folder)")
    ok("git repository")
    branch = out("git", "rev-parse", "--abbrev-ref", "HEAD")
    if branch is None:
        raise Fail('this repository has no commits yet; commit your code first (git add -A, then git commit -m "...")')
    try:
        gitflow.valid_branch(branch)
    except ValueError:
        raise Fail(f"you are on {branch}. tak pushes feature branches only and changes main through PRs: create one with "
                   "`git switch -c feature/<name>`, then run this again")
    ok("on feature branch " + branch)
    st = out("git", "status", "--porcelain")
    if st:
        raise Fail(f'{len(st.split(chr(10)))} file(s) have uncommitted changes. Commit them first (git add -A, then git commit -m "...") '
                   "or stash them, then run this again")
    ok("nothing uncommitted")
    ident = out("git", "var", "GIT_AUTHOR_IDENT")
    if ident is None:
        raise Fail('git does not know who you are. Run: git config --global user.name "Your Name" and '
                   "git config --global user.email you@example.com")
    if ">" in ident:
        ident = ident[:ident.index(">") + 1]
    ok("git identity " + ident)
    ensure_gh(T)
    ok("GitHub CLI installed")
    login = gh_login()
    if not login:
        if not person_at_terminal():
            raise Fail("you are not signed in to GitHub. Run `gh auth login` (it opens your browser; tak never sees your password), then run this again")
        T.say("You are not signed in to GitHub. Starting GitHub's own sign-in (gh auth login): it opens your browser, and tak never sees your password.")
        if subprocess.run(["gh", "auth", "login"]).returncode:
            raise Fail("GitHub sign-in did not finish; run `gh auth login`, then this again")
        login = gh_login()
        if not login:
            raise Fail("still not signed in to GitHub; run `gh auth login`, then this again")
    ok("signed in to GitHub as " + login)
    base, owner = fs.base, fs.github
    if out("git", "remote", "get-url", "origin") is None or fs.dry_run:
        base = base or "main"
        if out("git", "rev-parse", "--verify", "--quiet", "refs/heads/" + base) is None and not fs.dry_run:
            raise Fail(f"there is no local {base} branch to use as the PR base. Give the base with --base <branch>")
        if not owner:
            owner = login
            if person_at_terminal() and State.terminal_prompt is not None:
                from .start import Asker, check_owner
                owner = Asker(T).ask_valid(f"Publish under which account? (Enter for {login}, or type an organization)", login, check_owner)
        repo = f"{owner}/{os.path.basename(d)}"
        if subprocess.run(["gh", "api", "repos/" + repo, "--silent"], capture_output=True).returncode == 0 and not fs.dry_run:
            raise Fail(f"github.com/{repo} already exists. If it is this project, connect it with "
                       f"`git remote add origin https://github.com/{repo}.git`, then run this again")
        ok(f"no remote yet; github.com/{repo} is free")
        g = make_gate(fs, T, full)
        g.ask(Request("repo", f"Create a new private GitHub repository named {repo}", repo,
                      [f"gh repo create {repo} --private --source . --remote origin", f"git push origin {base}   (the PR base)",
                       f"Your work stays on {branch} until you approve the PR step"]))
        try:
            r.run("gh", "repo", "create", repo, "--private", "--source", ".", "--remote", "origin")
            r.run("git", "push", "origin", base)
        except CommandError as e:
            raise Fail(str(e))
        T.say(f"Created github.com/{repo}.")
    else:
        if out("git", "ls-remote", "--heads", "origin") is None:
            raise Fail(f"cannot reach the remote (origin). Check the URL (git remote -v) and that {login} can push to it")
        ok("remote reachable")
        if not base:
            base = "main"
            head = out("git", "ls-remote", "--symref", "origin", "HEAD")
            f = (head or "").split()
            if len(f) >= 2 and f[0] == "ref:":
                base = f[1].removeprefix("refs/heads/")
    why = gitflow.nothing_to_pr(d, base, branch)
    if why:
        raise Fail(why)
    title = fs.title or (out("git", "log", "-1", "--format=%s") or "")
    T.say("")
    pr = ["pr", "--base", base, "--title", title, "--body", f"Opened by Taksha from {branch}."]
    if fs.skip_tests:
        pr.append("--skip-tests")
    if fs.dry_run:
        pr.append("--dry-run")
    cmd_change(T, pr)


# ---------------------------------------------------------------- dispatch
HELP = """tak: take a service from code to cloud, with your approval at every gate.

Usage:
  tak                 (or tak start) asks: new or existing service? Then shows the plan
  tak new [name] [--prompt "what to build"] [--agent claude|gemini|codex|copilot] [--group com.example] [--dir .] [--port 8080] [--branch feature/scaffold-<name>] [--github <owner>] [--skip-tests]
  tak change start (--repo <url> --base <branch> | --path <folder> [--base <branch>]) [--branch <name> | --ticket <id> --desc <text>] [--prompt "what to change"] [--agent <name>]
  tak change pr --base <branch> --title <text> [--body <text>] [--skip-tests]
  tak change push [--skip-tests]   push the branch with no PR (main, master, dev and develop are refused)
  tak change merge <pr-number>
  tak pipeline [--base main] [--only ci,security,release] [--force]   add CI, security scan and image release workflows
  tak pipeline status [--branch <name>]   latest workflow runs, with the log of any failure
  tak deploy [--cloud aws|azure|gcp] [--name <service>] [--image <image>] [--region <region>] [--budget-email <you@x>]
                      Terraform plan, then the apply gate (plan summary and monthly cost), then a live check
  tak destroy [--cloud aws|azure|gcp]   remove it all, after the destroy gate (type the service name)
  tak approve         carry out the step waiting at a gate
  tak reject          cancel it
  tak test            build and test this repo (Maven, Gradle, npm, Go, Python, Rust, Make)
  tak integrations [aws|azure|gcp]   the cloud services tak can connect a service to
  tak doctor          check git, gh, build tools and cloud CLIs, and say how to fix gaps
  tak check                          after you approve: run the app's read-only connection check against the real resource
  tak agent "<goal>"                 AI loop that looks (read-only) and asks you; changes nothing
  tak serve [--addr 127.0.0.1:7777]   local web console: waiting gates with Approve/Reject, and the decision log
  tak status
  tak publish [--path .] [--github <owner>] [--base main]   push this feature branch to GitHub and open a PR,
                      after checking branch, uncommitted work, git identity, gh sign-in and the remote
                      (no remote: creates a private repo first, at the repo gate)
  tak update [--check] [--version v0.4.0]   install the latest release from GitHub over this tak
  tak version

Gated steps (branch, code, repo, push, pr, merge, apply, destroy) never act on the first run.
They show what they will do and wait. You decide with "tak approve" or
"tak reject" (in the guided tak on your own terminal, just answer y or n).
Destroy also asks you to type the service name.
--yes skips gates (except destroy) only when TAKSHA_ENV=dev.
"""

COMMANDS = {
    "new": cmd_new, "change": cmd_change, "pipeline": cmd_pipeline, "deploy": cmd_deploy, "destroy": cmd_destroy,
    "approve": cmd_approve, "reject": cmd_reject, "agent": cmd_agent, "check": cmd_check, "serve": cmd_serve,
    "test": cmd_test, "doctor": cmd_doctor, "integrations": cmd_integrations, "status": cmd_status,
    "publish": cmd_publish, "update": cmd_update,
}


def run_cli(T, args):
    if not args and interactive() and T.i is sys.stdin:
        from .start import cmd_start
        return cmd_start(T)
    if not args or args[0] in ("-h", "--help", "help"):
        T.write(HELP)
        return
    a, rest = args[0], args[1:]
    if a == "start":
        from .start import cmd_start
        return cmd_start(T)
    if a == "version":
        T.say("tak " + __version__)
        return
    if a not in COMMANDS:
        raise Fail(f'unknown command "{a}"\n\n{HELP}')
    return COMMANDS[a](T, rest)
