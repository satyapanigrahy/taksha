import tempfile
import unittest
from types import SimpleNamespace

from tak import update


class UpdateTests(unittest.TestCase):
    def test_newer(self):
        self.assertTrue(update.newer("v0.4.1", "0.4.0"))
        self.assertFalse(update.newer("v0.4.0", "0.4.0"))
        self.assertFalse(update.newer("v0.4.1", "dev"))
        self.assertFalse(update.newer("bad", "0.4.0"))

    def test_notice_uses_a_daily_cache(self):
        calls = []
        def fetch(timeout=3):
            calls.append(1)
            return "v9.0.0"
        with tempfile.TemporaryDirectory() as d:
            f = d + "/c.json"
            self.assertIn("9.0.0 is available", update.notice("0.4.0", f, fetch))
            update.notice("0.4.0", f, fetch)
            self.assertEqual(len(calls), 1)

    def test_update_installs_the_tag(self):
        seen, said = [], []
        rc = update.update("0.4.0", said.append, lambda cmd: seen.append(cmd) or SimpleNamespace(returncode=0), lambda: "v0.5.0")
        self.assertEqual(rc, 0)
        self.assertTrue(seen[0][-1].endswith("@v0.5.0"))
        self.assertEqual(update.update("0.5.0", said.append, None, lambda: "v0.5.0"), 0)


if __name__ == "__main__":
    unittest.main()
