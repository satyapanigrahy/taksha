import tempfile
import unittest
from pathlib import Path

from tak import doctor, pipeline


class PipelineTests(unittest.TestCase):
    def test_codeql_block_only_when_language_supported(self):
        with tempfile.TemporaryDirectory() as d:
            sec = [f for f in pipeline.generate(d, ("go", ["go", "test"]), force=True) if f.kind == "security"][0]
            self.assertIn("codeql-action/init", sec.content)
            sec = [f for f in pipeline.generate(d, ("make", ["make", "test"]), force=True) if f.kind == "security"][0]
            self.assertNotIn("codeql", sec.content)
            self.assertIn("dependency-review", sec.content)

    def test_skips_existing_and_missing_dockerfile(self):
        with tempfile.TemporaryDirectory() as d:
            (Path(d) / ".github/workflows").mkdir(parents=True)
            (Path(d) / ".github/workflows/build.yml").write_text("run: go test ./...")
            r = {f.kind: f.skip for f in pipeline.generate(d, ("go", ["go", "test"]))}
            self.assertIn("already does this", r["ci"])
            self.assertIn("no Dockerfile", r["release"])
            self.assertEqual(r["security"], "")

    def test_parse_only(self):
        self.assertEqual(pipeline.parse_only("ci, release"), {"ci", "release"})
        with self.assertRaises(ValueError):
            pipeline.parse_only("nope")


class DoctorTests(unittest.TestCase):
    def test_missing_git_is_required_failure(self):
        with tempfile.TemporaryDirectory() as d:
            lines = []
            cs = doctor.run(d, which=lambda n: None, output=lambda c: (False, ""))
            self.assertEqual(doctor.report(lines.append, cs), 2)  # git, gh
            self.assertTrue(any("FAIL  git" in l for l in lines))


if __name__ == "__main__":
    unittest.main()
