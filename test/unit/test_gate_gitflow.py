import tempfile
import unittest

from tak import gate, gitflow


class GitflowTests(unittest.TestCase):
    def test_branches(self):
        for ok in ("feature/abc-1", "fix/login"):
            gitflow.valid_branch(ok)
        for bad in ("", "main", "dev", "develop", "-x", "a..b", "has space"):
            with self.assertRaises(ValueError, msg=bad):
                gitflow.valid_branch(bad)

    def test_pr(self):
        gitflow.valid_pr("feature/a", "main")
        for head, base in (("main", "dev"), ("feature/a", "feature/a"), ("feature/a", ""), ("dev", "main")):
            with self.assertRaises(ValueError):
                gitflow.valid_pr(head, base)


class GateTests(unittest.TestCase):
    def req(self, ref="r"):
        return gate.Request(step="push", title="Push", ref=ref, details=["git push"])

    def test_first_run_stops_then_approve_passes_once(self):
        with tempfile.TemporaryDirectory() as d:
            g = gate.Gate(d, out=lambda s: None)
            with self.assertRaises(gate.Pending):
                g.ask(self.req())
            g2 = gate.Gate(d, out=lambda s: None).with_approval(gate.approve(d))
            g2.ask(self.req())  # approved once
            with self.assertRaises(gate.NoPending):
                gate.load(d)

    def test_approval_covers_only_its_ref(self):
        with tempfile.TemporaryDirectory() as d:
            g = gate.Gate(d, out=lambda s: None)
            with self.assertRaises(gate.Pending):
                g.ask(self.req("a"))
            g = g.with_approval(gate.approve(d))
            with self.assertRaises(gate.Pending):
                g.ask(self.req("b"))

    def test_terminal_no_declines(self):
        with tempfile.TemporaryDirectory() as d:
            g = gate.Gate(d, out=lambda s: None, prompt=lambda r: False)
            with self.assertRaises(gate.Declined):
                g.ask(self.req())

    def test_reject_clears(self):
        with tempfile.TemporaryDirectory() as d:
            g = gate.Gate(d, out=lambda s: None)
            with self.assertRaises(gate.Pending):
                g.ask(self.req())
            gate.reject(d)
            with self.assertRaises(gate.NoPending):
                gate.load(d)


if __name__ == "__main__":
    unittest.main()
