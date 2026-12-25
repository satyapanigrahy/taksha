import json
import tempfile
import unittest
from pathlib import Path

from tak import deploy, footprint


class DeployTests(unittest.TestCase):
    def test_write_terraform_once_and_gitignore(self):
        with tempfile.TemporaryDirectory() as d:
            self.assertTrue(deploy.write(Path(d) / "x", "aws"))
            self.assertTrue((Path(d) / "x" / ".gitignore").exists())
            self.assertFalse(deploy.write(Path(d) / "x", "aws"))
            with self.assertRaises(ValueError):
                deploy.write(Path(d) / "y", "oracle")

    def test_helpers(self):
        self.assertEqual(deploy.image_from_remote("git@github.com:Sat/Orders.git"), "ghcr.io/sat/orders:latest")
        self.assertEqual(deploy.service_name("My_Service!!"), "my-service")
        self.assertAlmostEqual(deploy.monthly_cost_usd(256, 512), 730 * (0.25 * 0.04048 + 0.5 * 0.004445 + 0.005))
        with tempfile.TemporaryDirectory() as d:
            (Path(d) / "Dockerfile").write_text("FROM x\nEXPOSE 9090/tcp\n")
            self.assertEqual(deploy.port_from_dockerfile(Path(d) / "Dockerfile"), 9090)

    def test_parse_plan(self):
        s = deploy.parse_plan(json.dumps({"resource_changes": [
            {"address": "a", "change": {"actions": ["create"]}},
            {"address": "b", "change": {"actions": ["delete", "create"]}},
            {"address": "c", "change": {"actions": ["no-op"]}}]}))
        self.assertEqual((s.add, s.change, s.destroy), (2, 0, 1))
        self.assertEqual(str(s), "2 to add, 0 to change, 1 to destroy")


class FootprintTests(unittest.TestCase):
    def test_parse_is_conservative(self):
        f = footprint.parse('Here: {"intent":"WEIRD","items":[{"group":"cloud","kind":""},{"group":"repo","kind":"files"}]}')
        self.assertEqual((f.intent, f.items[0].group, f.items[0].kind), ("other", "aws", "resource"))
        self.assertEqual(f.aws_items(), [0])
        for bad in ("", "no json", "{broken"):
            with self.assertRaises(ValueError):
                footprint.parse(bad)

    def test_run_save_wait_clear(self):
        with tempfile.TemporaryDirectory() as d:
            r = footprint.Run("p", footprint.Footprint(items=[footprint.Item(kind="a", status=footprint.YOU),
                                                              footprint.Item(kind="b", status=footprint.DONE)]))
            footprint.save(d, r)
            self.assertEqual(footprint.load(d).waiting(), [0])
            footprint.clear(d)
            self.assertIsNone(footprint.load(d))


if __name__ == "__main__":
    unittest.main()
