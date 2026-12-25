import json
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path

REPO = str(Path(__file__).resolve().parent.parent)


def tak(cwd, *args, stdin=""):
    return subprocess.run([sys.executable, "-m", "tak", *args], cwd=cwd, input=stdin, text=True,
                          capture_output=True, env={"PYTHONPATH": REPO, "PATH": "/usr/bin:/bin"})


class CliE2E(unittest.TestCase):
    def test_version_and_help(self):
        with tempfile.TemporaryDirectory() as d:
            self.assertIn("tak 0.", tak(d, "version").stdout)
            self.assertEqual(tak(d).returncode, 0)

    def test_unsupported_integration_stops_with_nothing_saved(self):
        with tempfile.TemporaryDirectory() as d:
            r = tak(d, "start", "connect to oracle", "--branch", "feature/x")
            self.assertEqual(r.returncode, 1)
            self.assertIn("no integration for oracle", r.stdout)
            self.assertFalse((Path(d) / ".taksha" / "pending.json").exists())

    def test_protected_branch_refused(self):
        with tempfile.TemporaryDirectory() as d:
            r = tak(d, "start", "connect to postgres on aws", "--branch", "dev")
            self.assertEqual(r.returncode, 1)
            self.assertIn("protected branch", r.stdout)

    def test_gate_saves_pending_and_reject_clears(self):
        with tempfile.TemporaryDirectory() as d:
            # cloud already named; answers: include y, have details y, then each question default
            r = tak(d, "start", "connect to postgres on aws", "--branch", "feature/pg", stdin="y\ny\n" + "\n" * 30)
            self.assertEqual(r.returncode, 3, r.stdout + r.stderr)
            self.assertIn("== Gate: plan ==", r.stdout)
            f = Path(d) / ".taksha" / "pending.json"
            self.assertEqual(json.loads(f.read_text())["request"]["step"], "plan")
            self.assertEqual(tak(d, "reject").returncode, 0)
            self.assertFalse(f.exists())


if __name__ == "__main__":
    unittest.main()
