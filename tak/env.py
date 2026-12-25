"""Real-world side of the flow: terminal questions, git, gh and the coding agent."""
import subprocess
import sys


class Terminal:
    def __init__(self, stdin=None, stdout=None):
        self.i, self.o = stdin or sys.stdin, stdout or sys.stdout

    def say(self, s=""):
        print(s, file=self.o)

    def write(self, s):
        self.o.write(s)
        self.o.flush()

    def ask(self, q, default=""):
        suffix = f" [{default}]" if default else ""
        print(f"{q}{suffix}: ", end="", file=self.o, flush=True)
        line = self.i.readline()
        if line == "":
            raise EOFError("no answer given (input ended)")
        return line.strip() or default

    def yes(self, q, default=True):
        while True:
            v = self.ask(q + " (y/n)", "y" if default else "n").lower()
            if v in ("y", "yes"):
                return True
            if v in ("n", "no"):
                return False
            self.say(f"\"{v}\" is not y or n. Please try again.")

    def choose(self, q, options, default):
        while True:
            v = self.ask(f"{q} ({'/'.join(options)})", default).lower()
            if v in options:
                return v
            self.say(f"\"{v}\" is not one of the choices. Please try again.")

    def read_only(self, cmd, cwd=None):
        try:
            p = subprocess.run(cmd, cwd=cwd, capture_output=True, text=True, timeout=600)
        except (OSError, subprocess.TimeoutExpired) as e:
            return False, str(e)
        return p.returncode == 0, p.stdout + p.stderr

    def git(self, args):
        subprocess.run(["git", *args], check=True)

    def agent(self, root, prompt):
        from . import agent
        agent.check()
        agent.run(root, prompt, stream=lambda t: print(t, file=self.o))

    def pr(self, base, branch, text):
        subprocess.run(["gh", "pr", "create", "--base", base, "--head", branch,
                        "--title", text[:70], "--body", "Opened by Taksha from:\n\n" + text], check=True)
