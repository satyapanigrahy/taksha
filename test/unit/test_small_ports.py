import tempfile
import unittest
from pathlib import Path

from tak import jira, naming, review, scaffold


class SmallPorts(unittest.TestCase):
    def test_branch_names(self):
        self.assertEqual(naming.branch("PAY-42", "Add retry to Fiserv client!"), "feature/pay-42-add-retry-fiserv-client")
        self.assertEqual(naming.branch("", "Health check"), "feature/health-check")

    def test_service_names(self):
        self.assertEqual(naming.service("An orders API with create and list endpoints"), "orders-api")

    def test_jira_keys(self):
        self.assertEqual(jira.key("pay-42"), ("PAY-42", ""))
        self.assertEqual(jira.key("https://x.atlassian.net/browse/PAY-42"), ("PAY-42", "https://x.atlassian.net"))
        self.assertEqual(jira.key("nonsense"), ("", ""))

    def test_scaffold_renders_and_keeps_github_expressions(self):
        with tempfile.TemporaryDirectory() as d:
            dest = Path(d) / "orders-api"
            files = scaffold.render("spring-boot", dest, scaffold.Options("orders-api"))
            self.assertTrue(files)
            text = "".join(p.read_text(errors="ignore") for p in dest.rglob("*") if p.is_file())
            self.assertNotIn("[[.", text)
            self.assertTrue(any("OrdersApi" in f for f in files))
            with self.assertRaises(FileExistsError):
                scaffold.render("spring-boot", dest, scaffold.Options("orders-api"))
        with self.assertRaises(ValueError):
            scaffold.Options("X").values()

    def test_review_flags_a_secret(self):
        with tempfile.TemporaryDirectory() as d:
            (Path(d) / "a.txt").write_text("key AKIAABCDEFGHIJKLMNOP\n")
            c = review.comment(review.Input(d, "feature/a", "main", ["a.txt"], tests="mvn verify"))
            self.assertIn("Possible secrets in: a.txt", c)


if __name__ == "__main__":
    unittest.main()
