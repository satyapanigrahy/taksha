"""Branch rules, the hooks of the guarded flow (port of internal/gitflow)."""
import re

PROTECTED = {"main", "master", "develop", "dev", "development", "release"}
_BRANCH = re.compile(r"^[A-Za-z0-9._/-]+$")


def _plain(name: str) -> bool:
    return bool(name) and bool(_BRANCH.match(name)) and ".." not in name and not name.startswith("-")


def valid_branch(name: str) -> None:
    """Hook: a safe, non-protected branch name, else ValueError."""
    if not _plain(name):
        raise ValueError(f"invalid branch name \"{name}\"")
    if name in PROTECTED:
        raise ValueError(f"refusing to work directly on protected branch \"{name}\"; pick a feature branch")


def suggest_branch(ticket: str, desc: str) -> str:
    from . import naming
    return naming.branch(ticket, desc)


def valid_pr(head: str, base: str) -> None:
    """Hook: a PR needs a valid feature branch into a different, plain base."""
    valid_branch(head)
    if not _plain(base):
        raise ValueError(f"invalid base branch \"{base}\"")
    if head == base:
        raise ValueError(f"a pull request needs two different branches; \"{head}\" is both")


def valid_push(branch: str) -> None:
    """Hook: push-only may use any branch except main/dev style ones."""
    valid_branch(branch)


# ---------------------------------------------------------------- git steps
from . import gate as _gate  # noqa: E402
from .gate import Request  # noqa: E402
from .run import CommandError, Runner  # noqa: E402


def current_branch(d) -> str:
    try:
        return Runner(d).output("git", "rev-parse", "--abbrev-ref", "HEAD")
    except CommandError:
        return ""


def has_remote(d) -> bool:
    try:
        Runner(d).output("git", "remote", "get-url", "origin")
        return True
    except CommandError:
        return False


def nothing_to_pr(d, base, branch) -> str:
    """Why branch has nothing for a PR into base, or '' when it has."""
    q = Runner(d)
    try:
        q.output("git", "fetch", "-q", "origin", base)
    except CommandError:
        pass
    ref = "origin/" + base
    try:
        q.output("git", "rev-parse", "--verify", "-q", ref)
    except CommandError:
        ref = base
        try:
            q.output("git", "rev-parse", "--verify", "-q", ref)
        except CommandError:
            return ""
    try:
        n = q.output("git", "rev-list", "--count", f"{ref}..{branch}")
    except CommandError:
        return ""
    if n != "0":
        try:
            q.output("git", "diff", "--quiet", ref, branch, "--", ".", ":!.taksha")
        except CommandError:
            return ""  # there are changes
    msg = f"There is nothing to open a pull request for: {branch} has no changes compared with {base}"
    if n != "0":
        msg += f" (its changes are already in {base})"
    try:
        st = q.output("git", "status", "--porcelain", "--", ".", ":!.taksha")
    except CommandError:
        st = ""
    if st:
        return (msg + f".\nYou have changes that are not committed yet. Commit them on {branch} "
                '(git add -A, then git commit -m "..."), then run this again.')
    return (msg + f'.\nMake your change on {branch} and commit it (git add -A, then git commit -m "..."), '
            "then run this again. Nothing was pushed.")


class Flow:
    """Gated git steps for one repository."""

    def __init__(self, r: Runner, g):
        self.r, self.g = r, g

    def start(self, repo, base, branch, dir_):
        valid_branch(branch)
        if not self.r.dry_run:
            try:
                if Runner(dir_, self.r.out).output("git", "rev-parse", "--abbrev-ref", "HEAD") == branch:
                    self.r.out(f"Using {dir_}, already on {branch}.")
                    return
            except CommandError:
                pass
        self.g.ask(Request("branch", f"Clone {repo} at {base} and create branch {branch}", f"{repo}@{branch}",
                           [f"git clone --branch {base} {repo} {dir_}", f"git switch -c {branch}"]))
        self.r.run("git", "clone", "--branch", base, repo, dir_)
        self.r.dir = dir_
        self.r.run("git", "switch", "-c", branch)

    def start_local(self, dir_, base, branch):
        valid_branch(branch)
        probe = Runner(dir_, self.r.out)
        if not self.r.dry_run:
            try:
                cur = probe.output("git", "rev-parse", "--abbrev-ref", "HEAD")
            except CommandError as e:
                raise CommandError(f"{dir_} is not a git repository: {e}")
            if cur == branch:
                self.r.out(f"Using {dir_}, already on {branch}.")
                self.r.dir = dir_
                return
            if probe.output("git", "status", "--porcelain"):
                raise CommandError(f"{dir_} has uncommitted changes; commit or stash them first, then run this again")
        self.g.ask(Request("branch", f"Create branch {branch} from {base} in {dir_}", f"{dir_}@{branch}",
                           [f"cd {dir_}", f"git switch -c {branch} {base}"]))
        self.r.dir = dir_
        self.r.run("git", "switch", "-c", branch, base)

    def push_for_pr(self, base, details) -> str:
        branch = self.r.output("git", "rev-parse", "--abbrev-ref", "HEAD")
        if not self.r.dry_run:
            valid_pr(branch, base)
        self.g.ask(Request("pr", f"Open a pull request from {branch} into {base}", f"{branch}->{base}",
                           list(details) + [f"git push -u origin {branch}", f"gh pr create --base {base}",
                                            "Post Taksha's review comment on the PR"]))
        self.r.run("git", "push", "-u", "origin", branch)
        return branch

    def push_only(self, details) -> str:
        branch = self.r.output("git", "rev-parse", "--abbrev-ref", "HEAD")
        if not self.r.dry_run:
            valid_push(branch)
        self.g.ask(Request("push", f"Push branch {branch} to origin (no pull request)", f"push:{branch}",
                           list(details) + [f"git push -u origin {branch}"]))
        self.r.run("git", "push", "-u", "origin", branch)
        return branch

    def merge(self, pr):
        try:
            self.r.run("gh", "pr", "checks", pr)
        except CommandError as e:
            raise CommandError(f"checks are not green for PR {pr}; fix them before merging: {e}")
        self.g.ask(Request("merge", f"Squash-merge PR {pr}", pr,
                           ["All required checks passed", f"gh pr merge {pr} --squash --delete-branch"]))
        self.r.run("gh", "pr", "merge", pr, "--squash", "--delete-branch")
