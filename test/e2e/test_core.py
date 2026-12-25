"""tak new, change, gates, audit log, tests and PRs (end to end)."""
import json
import os
import subprocess
import time
import unittest

from harness import E2E, SERVICE


class Basics(E2E):
    def test_help_and_version(self):
        self.want_out(self.tak("", "--help"), "tak approve", "tak reject")
        r = self.tak("", "version")
        self.want_code(r, 0)
        self.want_out(r, "tak ")
        self.want_code(self.tak("", "nope"), 1)


class New(E2E):
    def test_scaffolds_a_committed_service(self):
        r = self.tak("", "new", "orders-api", "--group", "io.satya")
        self.want_code(r, 0)
        for f in ("pom.xml", "Dockerfile", ".github/workflows/ci.yml",
                  "src/main/java/io/satya/ordersapi/OrdersApiApplication.java",
                  "src/main/java/io/satya/ordersapi/HelloController.java"):
            self.assertTrue(self.exists("orders-api/" + f), f"missing {f}")
        self.assertIn("Scaffold orders-api with Taksha", self.git("orders-api", "log", "--oneline"))
        self.assertEqual(self.git("orders-api", "rev-parse", "--abbrev-ref", "HEAD"), "feature/scaffold-orders-api")
        self.assertEqual(self.git("orders-api", "ls-tree", "-r", "--name-only", "main"), "",
                         "main must hold no code, only an empty first commit")
        # Only a read-only lookup of the signed-in account, to suggest the publish command.
        self.assertEqual(self.gh_calls().replace("api user --jq .login", "").strip(), "")

    def test_rejects_bad_input(self):
        for args in (["new", "Orders"], ["new", "x"], ["new", "bad_name"],
                     ["new", "ok-name", "--group", "Not.Valid"], ["new"]):
            self.assertNotEqual(self.tak("", *args).code, 0, f"tak {args} should fail")
        self.want_code(self.tak("", "new", "orders-api"), 0)
        r = self.tak("", "new", "orders-api")
        self.want_code(r, 1)
        self.want_out(r, "already exists")

    def test_github_asks_for_repo_then_pr_then_reviews(self):
        args = ["new", "orders-api", "--github", "acme", "--skip-tests"]
        r = self.tak("", *args)  # 1. repo gate: nothing on GitHub yet
        self.want_code(r, 3)
        self.want_out(r, "== Gate: repo ==", "Create a new private GitHub repository named acme/orders-api", "tak approve")
        self.assertNotIn("repo create", self.gh_calls())

        r = self.tak("", "approve")  # 2. repo created, then it stops again at the PR gate
        self.want_code(r, 3)
        self.want_out(r, "Created github.com/acme/orders-api", "Your initial code is ready on feature/scaffold-orders-api", "== Gate: pr ==")
        calls = self.gh_calls()
        self.assertIn("repo create acme/orders-api --private --source . --remote origin", calls)
        self.assertNotIn("pr create", calls)
        remote = self.gh_log + ".remote.git"
        out = subprocess.run(["git", "--git-dir", remote, "ls-tree", "-r", "--name-only", "main"], capture_output=True, text=True)
        self.assertEqual((out.returncode, out.stdout.strip()), (0, ""), "remote main must stay empty")

        r = self.tak("", "approve")  # 3. branch pushed, PR opened, review comment posted. No merge.
        self.want_code(r, 0)
        self.want_out(r, "Posted Taksha's review", "tak change merge")
        calls = self.gh_calls()
        self.assertEqual(calls.count("repo create"), 1)
        for want in ("pr create --base main --head feature/scaffold-orders-api",
                     "pr comment https://github.com/acme/orders/pull/1 --body ### Taksha review"):
            self.assertIn(want, calls)
        self.assertNotIn("pr merge", calls)
        ok = subprocess.run(["git", "--git-dir", remote, "rev-parse", "--verify", "feature/scaffold-orders-api"], capture_output=True)
        self.assertEqual(ok.returncode, 0, "feature branch not pushed")

    def test_github_reject_at_pr_gate(self):
        self.want_code(self.tak("", "new", "orders-api", "--github", "acme", "--skip-tests"), 3)
        self.want_code(self.tak("", "approve"), 3)
        self.want_code(self.tak("", "reject"), 0)
        self.assertNotIn("pr create", self.gh_calls())

    def test_github_after_plain_new(self):
        self.want_code(self.tak("", "new", "orders-api"), 0)
        self.want_code(self.tak("", "new", "orders-api", "--github", "acme", "--skip-tests"), 3)
        self.want_code(self.tak("", "approve"), 3)
        self.assertIn("repo create acme/orders-api", self.gh_calls())


class Gates(E2E):
    def test_change_start_gate_approve_clones_and_branches(self):
        repo = self.remote("orders")
        r = self.tak("", "change", "start", "--repo", repo, "--base", "main", "--ticket", "PAY-42", "--desc", "Add retry")
        self.want_code(r, 3)
        self.want_out(r, "Suggested branch: feature/pay-42-add-retry", "== Gate: branch ==")
        self.assertFalse(self.exists("orders"), "nothing may be cloned before approval")
        self.want_out(self.tak("", "status"), "Waiting for approval: branch")
        self.want_code(self.tak("", "approve"), 0)
        self.assertEqual(self.git("orders", "rev-parse", "--abbrev-ref", "HEAD"), "feature/pay-42-add-retry")

    def test_reject_cancels_and_nothing_happens(self):
        repo = self.remote("orders")
        self.want_code(self.tak("", "change", "start", "--repo", repo, "--base", "main", "--branch", "feature/x"), 3)
        r = self.tak("", "reject")
        self.want_code(r, 0)
        self.want_out(r, "Nothing was changed")
        self.assertFalse(self.exists("orders"))
        self.want_code(self.tak("", "approve"), 1)

    def test_approval_is_one_shot(self):
        repo = self.remote("orders")
        self.want_code(self.tak("", "change", "start", "--repo", repo, "--base", "main", "--branch", "feature/x"), 3)
        self.want_code(self.tak("", "approve"), 0)
        r = self.tak("", "approve")
        self.want_code(r, 1)
        self.want_out(r, "nothing is waiting for approval")

    def test_expired_approval_is_refused(self):
        repo = self.remote("orders")
        self.want_code(self.tak("", "change", "start", "--repo", repo, "--base", "main", "--branch", "feature/x"), 3)
        p = ".taksha/pending.json"
        pending = json.loads(self.read(p))
        pending["created"] = time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime(time.time() - 3600))
        self.write(p, json.dumps(pending))
        r = self.tak("", "approve")
        self.want_code(r, 1)
        self.want_out(r, "expired")
        self.assertFalse(self.exists("orders"), "an expired approval must not clone")

    def test_protected_branches_refused(self):
        repo = self.remote("orders")
        for b in ("main", "master", "develop", "dev", "-x", "a..b"):
            r = self.tak("", "change", "start", "--repo", repo, "--base", "main", "--branch", b)
            self.assertNotIn(r.code, (0, 3), f"branch {b!r} should be refused before any gate:\n{r.out}")

    def test_yes_needs_dev_env(self):
        repo = self.remote("orders")
        args = ["change", "start", "--repo", repo, "--base", "main", "--branch", "feature/x", "--yes"]
        r = self.tak("", *args)
        self.want_code(r, 1)
        self.want_out(r, "TAKSHA_ENV=dev")
        r = self.tak("", *args, extra={"TAKSHA_ENV": "dev"})
        self.want_code(r, 0)
        self.want_out(r, "auto-approved")
        self.assertTrue(self.exists("orders"))

    def test_approval_covers_only_its_folder(self):
        self.mkdir("a")
        self.mkdir("b")
        self.want_code(self.tak("a", "change", "merge", "7"), 3)
        r = self.tak("b", "approve")
        self.want_code(r, 1)
        self.want_out(r, "nothing is waiting")

    def test_audit_log_records_every_decision(self):
        self.mkdir("svc")
        self.want_code(self.tak("svc", "change", "merge", "7"), 3)
        self.want_code(self.tak("svc", "approve"), 0)
        self.want_code(self.tak("svc", "change", "merge", "8"), 3)
        self.want_code(self.tak("svc", "reject"), 0)
        lines = self.read("svc/.taksha/log.jsonl").strip().split("\n")
        self.assertEqual(len(lines), 2, lines)
        first, second = json.loads(lines[0]), json.loads(lines[1])
        self.assertEqual((first["ref"], first["approved"], second["ref"], second["approved"]), ("7", True, "8", False))
        self.want_out(self.tak("svc", "status"), "Last gate decisions")


class PRsAndMerge(E2E):
    def test_open_pr_pushes_feature_branch(self):
        repo = self.remote("orders")
        self.want_code(self.tak("", "change", "start", "--repo", repo, "--base", "main", "--branch", "feature/greeting"), 3)
        self.want_code(self.tak("", "approve"), 0)
        self.write("orders/hello.txt", "hi\n")
        self.git("orders", "add", ".")
        self.git("orders", "commit", "-q", "-m", "greeting")
        r = self.tak("orders", "change", "pr", "--base", "main", "--title", "Friendlier greeting")
        self.want_code(r, 3)
        self.want_out(r, "== Gate: pr ==", "Open a pull request from feature/greeting into main")
        self.assertNotIn("feature/greeting", self.git("remotes/orders.git", "branch"))
        self.want_code(self.tak("orders", "approve"), 0)
        self.assertIn("feature/greeting", self.git("remotes/orders.git", "branch"))
        calls = self.gh_calls()
        self.assertIn("pr create --base main --head feature/greeting --title Friendlier greeting", calls)
        self.assertTrue("pr comment" in calls and ("hello.txt" in calls or "1 file changed" in calls), calls)

    def test_open_pr_refused_on_protected_branch(self):
        repo = self.remote("orders")
        self.git("", "clone", "-q", repo, "orders")
        r = self.tak("orders", "change", "pr", "--base", "main", "--title", "x")
        self.want_code(r, 1)
        self.want_out(r, "protected branch")

    def test_pr_needs_two_different_branches(self):
        repo = self.remote("orders")
        self.want_code(self.tak("", "change", "start", "--repo", repo, "--base", "main", "--branch", "feature/same"), 3)
        self.want_code(self.tak("", "approve"), 0)
        r = self.tak("orders", "change", "pr", "--base", "feature/same", "--title", "x", "--skip-tests")
        self.want_code(r, 1)
        self.want_out(r, "nothing to open a pull request for")

    def test_push_only_stops_at_push_gate_then_pushes_without_pr(self):
        repo = self.remote("orders")
        self.want_code(self.tak("", "change", "start", "--repo", repo, "--base", "main", "--branch", "feature/greeting"), 3)
        self.want_code(self.tak("", "approve"), 0)
        self.write("orders/hello.txt", "hi\n")
        self.git("orders", "add", ".")
        self.git("orders", "commit", "-q", "-m", "greeting")
        r = self.tak("orders", "change", "push", "--skip-tests")
        self.want_code(r, 3)
        self.want_out(r, "== Gate: push ==", "Push branch feature/greeting")
        self.assertNotIn("feature/greeting", self.git("remotes/orders.git", "branch"))
        self.want_code(self.tak("orders", "approve"), 0)
        self.assertIn("feature/greeting", self.git("remotes/orders.git", "branch"))
        self.assertNotIn("pr create", self.gh_calls())

    def test_push_refused_on_main_and_dev(self):
        repo = self.remote("orders")
        self.git("", "clone", "-q", repo, "orders")
        for branch in (None, "dev"):
            if branch:
                self.git("orders", "switch", "-q", "-c", branch)
            r = self.tak("orders", "change", "push", "--skip-tests")
            self.want_code(r, 1)
            self.want_out(r, "protected branch")
            self.assertFalse(self.exists("orders/.taksha/pending.json"), "no gate before the check")

    def test_merge_gate(self):
        self.mkdir("svc")
        r = self.tak("svc", "change", "merge", "7")
        self.want_code(r, 3)
        self.want_out(r, "== Gate: merge ==", "Squash-merge PR 7")
        self.assertNotIn("pr merge", self.gh_calls())
        self.want_code(self.tak("svc", "approve"), 0)
        self.assertIn("pr merge 7 --squash --delete-branch", self.gh_calls())

    def test_merge_moves_the_folder_to_main(self):
        repo = self.remote_with("calc", SERVICE)
        self.git("", "clone", "-q", repo, "calc")
        self.git("calc", "switch", "-q", "-c", "feature/notes")
        self.write("calc/NOTES.md", "notes")
        self.git("calc", "add", ".")
        self.git("calc", "commit", "-q", "-m", "Add notes")
        head = {"FAKE_GH_PR_HEAD": "feature/notes"}
        self.want_code(self.tak("calc", "change", "merge", "7", extra=head), 3)
        r = self.tak("calc", "approve", extra=head)
        self.want_code(r, 0)
        self.want_out(r, "Merged PR 7.", "This folder is now on main", "Next: once the release workflow has built the image, `tak deploy`")
        self.assertEqual(self.git("calc", "rev-parse", "--abbrev-ref", "HEAD"), "main")

    def test_merge_refused_when_checks_fail(self):
        self.mkdir("svc")
        r = self.tak("svc", "change", "merge", "7", extra={"FAKE_GH_CHECKS_EXIT": "1"})
        self.want_code(r, 1)
        self.want_out(r, "checks are not green")
        self.assertFalse(self.exists("svc/.taksha/pending.json"))


class AnyLanguage(E2E):
    def test_tak_test_detects_and_runs_tests(self):
        self.clone_on_branch(SERVICE, "feature/x")
        r = self.tak("calc", "test")
        self.want_code(r, 0)
        self.want_out(r, "Detected a make project", "Tests passed")
        self.want_out(self.tak("calc", "status"), "Project: make (tests: make test)")

    def test_tak_test_unknown_project(self):
        self.mkdir("empty")
        r = self.tak("empty", "test")
        self.want_code(r, 1)
        self.want_out(r, "no known build tool")

    def test_pr_refused_when_tests_fail(self):
        self.clone_on_branch(SERVICE, "feature/break")
        self.write("calc/value", "5\n")
        self.git("calc", "commit", "-q", "-am", "oops")
        r = self.tak("calc", "change", "pr", "--base", "main", "--title", "Broken")
        self.want_code(r, 1)
        self.want_out(r, "tests failed")
        self.assertNotIn("feature/break", self.git("remotes/calc.git", "branch"))
        self.assertNotIn("pr create", self.gh_calls())
        r = self.tak("calc", "change", "pr", "--base", "main", "--title", "Broken", "--skip-tests")
        self.want_code(r, 3)
        self.want_out(r, "Skipping tests", "Tests: skipped")


if __name__ == "__main__":
    unittest.main()
