import json
import tempfile
import unittest
from pathlib import Path

from tak import loop, looptools


class FakeAsker:
    def __init__(self, yes=True, answers=()):
        self.yes, self.answers, self.asked = yes, list(answers), []

    def confirm(self, q):
        self.asked.append(q)
        return self.yes

    def ask(self, q, options):
        return self.answers.pop(0)


def scripted(*replies):
    it = iter(replies)
    return lambda prompt: json.dumps(next(it))


class LoopTests(unittest.TestCase):
    def go(self, d, brain, asker, **kw):
        return loop.run("connect orders to its db", d, brain, asker, looptools.default_tools(), **kw)

    def test_plan_declined_runs_nothing(self):
        with tempfile.TemporaryDirectory() as d:
            with self.assertRaises(loop.Stopped):
                self.go(d, scripted({"plan": ["look"], "tools": ["aws_read"]}), FakeAsker(False))

    def test_cloud_tool_refused_until_cloud_chosen(self):
        with tempfile.TemporaryDirectory() as d:
            calls = []
            looptools.run_aws = lambda a: calls.append(a) or "{}"
            brain = scripted({"plan": ["x"], "tools": ["aws_read"]},
                             {"tool": "aws_read", "args": {"service": "sts", "command": "get-caller-identity"}},
                             {"tool": "choose_cloud"},
                             {"tool": "aws_read", "args": {"service": "sts", "command": "get-caller-identity"}},
                             {"done": "ok"})
            self.assertEqual(self.go(d, brain, FakeAsker(True, ["aws"])), "ok")
            self.assertEqual(len(calls), 1)  # only after choose_cloud

    def test_write_calls_and_bad_args_are_refused(self):
        s = loop.Session("/", None)
        for a in ({"service": "rds", "command": "delete-db-instance"}, {"service": "iam", "command": "x"},
                  {"service": "sts", "command": "get-caller-identity", "args": "--profile root"}):
            with self.assertRaises(ValueError):
                looptools.aws_read(s, a)

    def test_files_stay_inside_and_hide_secrets(self):
        with tempfile.TemporaryDirectory() as d:
            (Path(d) / ".env").write_text("x")
            (Path(d) / "app.yaml").write_text("ok")
            s = loop.Session(d, None)
            self.assertEqual(looptools.read_file(s, {"path": "app.yaml"}), "ok")
            for bad in (".env", "../x", "/etc/passwd", ".git/config"):
                with self.assertRaises(ValueError):
                    looptools.read_file(s, {"path": bad})

    def test_step_limit_asks_before_continuing(self):
        with tempfile.TemporaryDirectory() as d:
            brain = scripted({"plan": ["x"], "tools": ["list_files"]}, *([{"tool": "list_files", "args": {}}] * 2))
            with self.assertRaises(RuntimeError):
                self._limit(d, brain)

    def _limit(self, d, brain):
        a = FakeAsker(True)
        a.confirm = lambda q: q.startswith("Approve")  # approve plan, refuse more steps
        self.go(d, brain, a, max_steps=2)


if __name__ == "__main__":
    unittest.main()
