"""End-to-end harness: the real tak (python -m tak), real git against local
repositories, and a fake `gh` that records what it was asked to do. Nothing
here touches the network or GitHub."""
import os
import shutil
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path

REPO = str(Path(__file__).resolve().parents[2])

FAKE_AGENT = """#!/bin/sh
echo "$*" >> "$FAKE_AGENT_LOG"
case "$*" in *"planning brain of tak"*) n=$(cat "$FAKE_AGENT_LOG.n" 2>/dev/null || echo 0); n=$((n+1)); echo $n > "$FAKE_AGENT_LOG.n"; sed -n "${n}p" "$FAKE_AGENT_REPLIES"; exit 0 ;; esac
case "$*" in *"planning step of a tool that connects"*) printf '%s' "$FAKE_AGENT_PLAN"; exit 0 ;; esac
[ -n "$FAKE_AGENT_NOOP" ] && exit 0
echo "built by the agent" > AGENT_NOTES.md
"""

FAKE_GH = """#!/bin/sh
# Fake gh: records every call, succeeds unless told otherwise.
echo "$*" >> "$FAKE_GH_LOG"
case "$*" in
  "pr view "*headRefName*) [ -n "$FAKE_GH_PR_HEAD" ] && echo "$FAKE_GH_PR_HEAD"; exit 0 ;;
  "pr view "*baseRefName*) echo main; exit 0 ;;
esac
case "$1 $2" in
  "pr checks") exit "${FAKE_GH_CHECKS_EXIT:-0}" ;;
  "pr create") echo "https://github.com/acme/orders/pull/1" ;;
  "pr list")   [ -n "$FAKE_GH_OPEN_PR" ] && echo "$FAKE_GH_OPEN_PR" ;;
  "pr view")   exit 1 ;;
  "repo create") git init -q --bare "$FAKE_GH_LOG.remote.git" && git remote add origin "$FAKE_GH_LOG.remote.git" ;;
  "run list")  if [ -n "$FAKE_GH_RUNS" ]; then printf '%s' "$FAKE_GH_RUNS"; else echo "[]"; fi ;;
  "api user")  if [ -n "$FAKE_GH_LOGIN" ]; then echo "$FAKE_GH_LOGIN"; elif [ -f "$FAKE_GH_LOG.signedin" ]; then echo signed-in-user; fi ;;
  "api repos/"*) [ -n "$FAKE_GH_REPO_EXISTS" ] || exit 1 ;;
  "auth login") touch "$FAKE_GH_LOG.signedin" ;;
  "run view")  printf 'build\\tTests run: 3, Failures: 1, Errors: 0\\nbuild\\t--- FAIL: TestAdd\\n' ;;
esac
exit 0
"""

# A tiny project whose `make test` passes only while `value` holds 4.
SERVICE = {
    "Makefile": "test:\n\t@test \"$$(cat value)\" = 4 && echo 'ok: value is 4'\n",
    "value": "4\n",
}


class Result:
    def __init__(self, out, code):
        self.out, self.code = out, code


class E2E(unittest.TestCase):
    def setUp(self):
        self._tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self._tmp.cleanup)
        self.root = os.path.realpath(self._tmp.name)
        bin_ = os.path.join(self.root, "bin")
        os.makedirs(bin_)
        for name, body in (("gh", FAKE_GH), ("fake-agent", FAKE_AGENT)):
            p = os.path.join(bin_, name)
            Path(p).write_text(body)
            os.chmod(p, 0o755)
        self.gh_log = os.path.join(self.root, "gh.log")
        self.env = dict(os.environ)
        self.env.update({
            "PATH": bin_ + os.pathsep + os.environ["PATH"], "FAKE_GH_LOG": self.gh_log,
            "FAKE_AGENT_LOG": os.path.join(self.root, "agent.log"), "TAKSHA_AGENT": "fake-agent",
            "GIT_AUTHOR_NAME": "e2e", "GIT_AUTHOR_EMAIL": "e2e@example.com",
            "GIT_COMMITTER_NAME": "e2e", "GIT_COMMITTER_EMAIL": "e2e@example.com",
            "GIT_CONFIG_GLOBAL": "/dev/null", "TAKSHA_ENV": "", "TAKSHA_NO_UPDATE_CHECK": "1",
            "JIRA_URL": "", "JIRA_EMAIL": "", "JIRA_API_TOKEN": "", "JIRA_PAT": "",
            # tests stand in for a person, even when run from an agent's shell
            "CLAUDECODE": "", "GEMINI_CLI": "", "CODEX_SANDBOX": "", "TAKSHA_AGENT_RUN": "",
            "PYTHONPATH": REPO, "PYTHONDONTWRITEBYTECODE": "1",
        })

    # -- running things ----------------------------------------------------
    def run_cmd(self, dir_, cmd, extra=None, stdin=None):
        env = dict(self.env, **(extra or {}))
        p = subprocess.run(cmd, cwd=os.path.join(self.root, dir_), env=env, input=stdin, text=True,
                           stdout=subprocess.PIPE, stderr=subprocess.STDOUT)
        return Result(p.stdout, p.returncode)

    def tak(self, dir_, *args, extra=None, stdin=None):
        return self.run_cmd(dir_, [sys.executable, "-m", "tak", *args], extra, stdin)

    def tak_in_terminal(self, dir_, stdin, *args, extra=None):
        """Run tak with a pseudo-terminal on stdin (util-linux `script`), as a person would."""
        if not shutil.which("script"):
            self.skipTest("script not installed")
        cmd = " ".join("'%s'" % a.replace("'", "'\\''") for a in [sys.executable, "-m", "tak", *args])
        return self.run_cmd(dir_, ["script", "-qec", cmd, "/dev/null"], extra, stdin)

    def git(self, dir_, *args):
        r = self.run_cmd(dir_, ["git", *args])
        self.assertEqual(r.code, 0, f"git {args} failed: {r.out}")
        return r.out.strip()

    def remote_with(self, name, files):
        """A bare repo with one commit on main."""
        bare = os.path.join(self.root, "remotes", name + ".git")
        os.makedirs(bare)
        self.git("remotes/" + name + ".git", "init", "-q", "--bare", "-b", "main")
        seed = "seed-" + name
        os.makedirs(os.path.join(self.root, seed))
        self.git(seed, "init", "-q", "-b", "main")
        for f, body in files.items():
            p = Path(self.root, seed, f)
            p.parent.mkdir(parents=True, exist_ok=True)
            p.write_text(body)
        self.git(seed, "add", ".")
        self.git(seed, "commit", "-q", "-m", "init")
        self.git(seed, "push", "-q", bare, "main")
        return bare

    def remote(self, name):
        return self.remote_with(name, {"README.md": f"# {name}\n"})

    def gh_calls(self) -> str:
        try:
            return Path(self.gh_log).read_text()
        except OSError:
            return ""

    def mkdir(self, d):
        os.makedirs(os.path.join(self.root, d), exist_ok=True)

    def write(self, rel, text):
        p = Path(self.root, rel)
        p.parent.mkdir(parents=True, exist_ok=True)
        p.write_text(text)

    def read(self, rel) -> str:
        return Path(self.root, rel).read_text()

    def exists(self, rel) -> bool:
        return os.path.exists(os.path.join(self.root, rel))

    def clone_on_branch(self, files, branch):
        repo = self.remote_with("calc", files)
        self.want_code(self.tak("", "change", "start", "--repo", repo, "--base", "main", "--branch", branch), 3)
        self.want_code(self.tak("", "approve"), 0)

    # -- assertions --------------------------------------------------------
    def want_code(self, r, code):
        self.assertEqual(r.code, code, f"exit code {r.code}, want {code}\n{r.out}")

    def want_out(self, r, *parts):
        for p in parts:
            self.assertIn(p, r.out, f"output missing {p!r}:\n{r.out}")

    def not_out(self, r, *parts):
        for p in parts:
            self.assertNotIn(p, r.out, f"output has {p!r}:\n{r.out}")


GO_SERVICE = {
    "go.mod": "module example.com/calc\n\ngo 1.22\n",
    "calc.go": "package calc\n\nfunc Add(a, b int) int { return a + b }\n",
    "calc_test.go": 'package calc\n\nimport "testing"\n\nfunc TestAdd(t *testing.T) {\n\tif Add(2, 2) != 4 {\n\t\tt.Fatal("2+2")\n\t}\n}\n',
}

needs_go = unittest.skipUnless(shutil.which("go"), "go toolchain not installed")


def agent_runs(self) -> int:
    try:
        return Path(self.root, "agent.log").read_text().count("Rules:")
    except OSError:
        return 0


E2E.agent_runs = agent_runs


def local_repo(self, dir_, branch, files):
    """A git repository with files committed on branch, and no remote."""
    self.mkdir(dir_)
    self.git(dir_, "init", "-q", "-b", branch)
    for f, body in files.items():
        self.write(os.path.join(dir_, f), body)
    self.git(dir_, "add", ".")
    self.git(dir_, "commit", "-q", "-m", "init")


E2E.local_repo = local_repo


def pushable_repo(self, name):
    """main with an empty first commit, plus a feature branch with one commit, no remote."""
    self.git("", "init", "-q", "-b", "main", name)
    self.git(name, "commit", "-q", "--allow-empty", "-m", "Initial commit")
    self.git(name, "switch", "-q", "-c", "feature/scaffold-" + name)
    self.write(name + "/README.md", f"# {name}\n")
    self.git(name, "add", ".")
    self.git(name, "commit", "-q", "-m", "Scaffold " + name)
    return os.path.join(self.root, name)


E2E.pushable_repo = pushable_repo
