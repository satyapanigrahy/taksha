import tempfile
import unittest

from tak import gate
from tak.clarify import Stop
from tak.flow import Flow


class FakeEnv:
    def __init__(self, answers=None, choice="pr"):
        self.log, self.said, self.choice = [], [], choice
        self.answers = answers or {}

    def say(self, s): self.said.append(s)
    def yes(self, q, d): return True
    def ask(self, q, d): return self.answers.get(q.split("] ")[-1], d or "x")
    def choose(self, q, opts, d): return self.choice if "pull request" in q else d
    def read_only(self, cmd, cwd=None): self.log.append(("ro", cmd[0])); return True, ""
    def agent(self, root, prompt): self.log.append(("agent",))
    def git(self, args): self.log.append(("git", *args))
    def pr(self, base, branch, text): self.log.append(("pr", base, branch))


def approve_all(d):
    """Gate that approves every step via the terminal prompt."""
    return gate.Gate(d, out=lambda s: None, prompt=lambda r: True)


class FlowTests(unittest.TestCase):
    def test_unsupported_stops_before_any_gate(self):
        with tempfile.TemporaryDirectory() as d:
            env = FakeEnv()
            with self.assertRaises(Stop):
                Flow(env, d, approve_all(d)).run("connect to oracle", "feature/x", "main")
            self.assertEqual(env.log, [])

    def test_protected_branch_refused_up_front(self):
        with tempfile.TemporaryDirectory() as d:
            with self.assertRaises(ValueError):
                Flow(FakeEnv(), d, approve_all(d)).run("add postgres", "dev", "main")

    def test_full_pr_path(self):
        with tempfile.TemporaryDirectory() as d:
            env = FakeEnv()
            self.assertEqual(Flow(env, d, approve_all(d)).run("connect to postgres on aws", "feature/pg", "main"), "pr")
            self.assertIn(("pr", "main", "feature/pg"), env.log)

    def test_push_only_path_never_opens_pr(self):
        with tempfile.TemporaryDirectory() as d:
            env = FakeEnv(choice="push")
            self.assertEqual(Flow(env, d, approve_all(d)).run("connect to postgres on aws", "feature/pg", "main"), "pushed")
            self.assertFalse([e for e in env.log if e[0] == "pr"])

    def test_gate_stops_everything_until_approved(self):
        with tempfile.TemporaryDirectory() as d:
            env = FakeEnv()
            g = gate.Gate(d, out=lambda s: None)  # no terminal: saves pending
            with self.assertRaises(gate.Pending):
                Flow(env, d, g).run("connect to postgres on aws", "feature/pg", "main")
            self.assertEqual([e for e in env.log if e[0] in ("agent", "git")], [])

    def test_resume_skips_the_agent(self):
        with tempfile.TemporaryDirectory() as d:
            env = FakeEnv()
            f = Flow(env, d, approve_all(d))
            f._save(step="tested", text="t", prompt="p", cloud="aws", branch="feature/pg")
            f.run("ignored", "feature/pg", "main")
            self.assertNotIn(("agent",), env.log)


if __name__ == "__main__":
    unittest.main()
