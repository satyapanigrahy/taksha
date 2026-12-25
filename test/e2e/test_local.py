"""Local folders, publish, serve and PR-to-open-PR (end to end)."""
import os
import unittest

from harness import E2E, GO_SERVICE, needs_go


class Serve(E2E):
    def test_only_for_a_person_on_this_computer(self):
        r = self.tak("", "serve", "--addr", "0.0.0.0:7777")
        self.want_code(r, 1)
        self.want_out(r, "this computer only")
        r = self.tak("", "serve", "--no-open")
        self.want_code(r, 1)
        self.want_out(r, "in your own terminal")


class Local(E2E):
    @needs_go
    def test_change_start_in_a_local_folder(self):
        self.local_repo("work/calc", "feature/scaffold-calc", GO_SERVICE)
        self.write("work/calc/scratch.txt", "wip")
        args = ["change", "start", "--path", "work/calc", "--branch", "feature/notes", "--prompt", "Add release notes"]
        r = self.tak("", *args)
        self.assertNotEqual(r.code, 0)
        self.want_out(r, "uncommitted changes")
        os.remove(os.path.join(self.root, "work/calc/scratch.txt"))
        r = self.tak("", *args)
        self.want_code(r, 3)
        folder = os.path.join(self.root, "work/calc")
        self.want_out(r, "== Gate: branch ==", f"Create branch feature/notes from feature/scaffold-calc in {folder}")
        self.assertEqual(self.git("work/calc", "rev-parse", "--abbrev-ref", "HEAD"), "feature/scaffold-calc")
        self.want_code(self.tak("", "approve"), 3)
        r = self.tak("", "approve")
        self.want_code(r, 0)
        self.want_out(r, "Committed the agent's work on feature/notes", "Tests passed", "is not on GitHub yet", f"tak publish --path {folder}")
        self.assertEqual(self.git("work/calc", "rev-parse", "--abbrev-ref", "HEAD"), "feature/notes")
        self.assertTrue(self.exists("work/calc/AGENT_NOTES.md"))
        self.assertNotIn("pr create", self.gh_calls())

    def test_start_finds_an_existing_service_by_name(self):
        self.local_repo("home/code/employee-service", "feature/scaffold-employee-service", {"README.md": "# employee-service\n"})
        self.local_repo("home/node_modules/employee-service", "main", {"x": "y"})  # never searched
        home = os.path.join(self.root, "home")
        self.env.update({"HOME": home, "USERPROFILE": home})
        r = self.tak("", "start", stdin="2\nemployee-service\n\ny\n1\n\nEMP-7\n\n\ny\n")
        self.want_code(r, 3)
        d = os.path.join(self.root, "home/code/employee-service")
        self.want_out(r, "only reads folder names", "Searching your home folder", f"Found {d}. Use it?",
                      "Base branch to start from [feature/scaffold-employee-service]", f"--path {d}", "== Gate: branch ==")
        r = self.tak("", "approve")
        self.want_code(r, 0)
        self.want_out(r, "is not on GitHub yet")
        self.assertEqual(self.git("home/code/employee-service", "rev-parse", "--abbrev-ref", "HEAD"), "feature/emp-7")
        r = self.tak("", "start", stdin="2\nno-such-service\n\nn\n")
        self.assertNotEqual(r.code, 0)
        self.want_out(r, "Not in your home folder", "Search everywhere? (y/n)",
                      "no-such-service is not in your home folder; give its folder path instead", "Where is the service?")

    def test_start_pushes_a_local_branch_and_signs_in(self):
        self.git("", "init", "-q", "-b", "main", "svc")
        self.git("svc", "commit", "-q", "--allow-empty", "-m", "Initial commit")
        self.git("svc", "switch", "-q", "-c", "feature/scaffold-svc")
        self.write("svc/README.md", "# svc\n")
        self.git("svc", "add", ".")
        self.git("svc", "commit", "-q", "-m", "Scaffold svc")
        d = os.path.join(self.root, "svc")
        r = self.tak_in_terminal("", f"2\n{d}\n2\ny\n\ny\ny\n", "start")
        self.want_out(r, "What do you want to do with svc?", "Push my branch (feature/scaffold-svc) to GitHub",
                      f"Command: tak publish --path {d}", "ok  on feature branch feature/scaffold-svc", "ok  nothing uncommitted",
                      "not signed in to GitHub", "tak never sees your password", "ok  signed in to GitHub as signed-in-user", "Publish under which account?",
                      "github.com/signed-in-user/svc is free", "== Gate: repo ==", "== Gate: pr ==")
        calls = self.gh_calls()
        for want in ("auth login", "repo create signed-in-user/svc --private",
                     "pr create --base main --head feature/scaffold-svc --title Scaffold svc"):
            self.assertIn(want, calls, r.out)
        self.assertEqual(self.agent_runs(), 0)

    def test_start_publish_no_pushes_nothing(self):
        self.local_repo("svc", "feature/scaffold-svc", {"README.md": "x"})
        r = self.tak_in_terminal("", f"2\n{os.path.join(self.root, 'svc')}\n1\n\nSVC-2\n\n\ny\ny\nn\n", "start")
        self.want_out(r, "Publish it now", "Nothing was pushed")
        self.not_out(Result_(self.gh_calls()), "repo create", "auth login")


class Result_:
    def __init__(self, out):
        self.out = out


class Publish(E2E):
    def test_checks_before_pushing(self):
        self.local_repo("svc", "main", {"README.md": "x"})
        r = self.tak("", "publish", "--path", "svc")
        self.assertNotEqual(r.code, 0)
        self.want_out(r, "you are on main")
        self.git("svc", "switch", "-q", "-c", "feature/x")
        self.write("svc/new.txt", "wip")
        r = self.tak("", "publish", "--path", "svc")
        self.assertNotEqual(r.code, 0)
        self.want_out(r, "1 file(s) have uncommitted changes")
        self.git("svc", "add", ".")
        self.git("svc", "commit", "-q", "-m", "Add new")
        r = self.tak("", "publish", "--path", "svc")
        self.assertNotEqual(r.code, 0)
        self.want_out(r, "not signed in to GitHub", "gh auth login")
        r = self.tak("", "publish", "--path", "svc", extra={"FAKE_GH_LOGIN": "octo", "FAKE_GH_REPO_EXISTS": "1"})
        self.assertNotEqual(r.code, 0)
        self.want_out(r, "github.com/octo/svc already exists")
        calls = self.gh_calls()
        self.assertNotIn("repo create", calls)
        self.assertNotIn("pr create", calls)

    def test_publish_refuses_dev_and_main(self):
        self.local_repo("svc", "dev", {"README.md": "x"})
        r = self.tak("", "publish", "--path", "svc")
        self.assertNotEqual(r.code, 0)
        self.want_out(r, "you are on dev")

    @needs_go
    def test_branch_of_a_cloned_repo_opens_pr(self):
        self.git("", "clone", "-q", self.remote_with("calc", GO_SERVICE), "calc")
        self.git("calc", "switch", "-q", "-c", "feature/notes")
        self.write("calc/NOTES.md", "notes")
        self.git("calc", "add", ".")
        self.git("calc", "commit", "-q", "-m", "Add notes")
        login = {"FAKE_GH_LOGIN": "octo"}
        r = self.tak("", "publish", "--path", "calc", extra=login)
        self.want_code(r, 3)
        self.want_out(r, "ok  remote reachable", "Tests passed", "== Gate: pr ==")
        self.assertNotIn("repo create", self.gh_calls())
        r = self.tak("calc", "approve", extra=login)
        self.want_code(r, 0)
        self.assertIn("pr create --base main --head feature/notes --title Add notes", self.gh_calls(), r.out)

    @needs_go
    def test_change_pr_pushes_to_the_open_pr(self):
        self.git("", "clone", "-q", self.remote_with("calc", GO_SERVICE), "calc")
        self.git("calc", "switch", "-q", "-c", "feature/notes")
        self.write("calc/NOTES.md", "notes")
        self.git("calc", "add", ".")
        self.git("calc", "commit", "-q", "-m", "Add notes")
        opn = {"FAKE_GH_OPEN_PR": "https://github.com/acme/calc/pull/4"}
        self.want_code(self.tak("calc", "change", "pr", "--base", "main", "--title", "More notes", extra=opn), 3)
        r = self.tak("calc", "approve", extra=opn)
        self.want_code(r, 0)
        self.want_out(r, "A PR from feature/notes is already open, so it now has the new commits: https://github.com/acme/calc/pull/4")
        self.not_out(r, "$ gh pr create")
        self.assertNotIn("pr create", self.gh_calls())


if __name__ == "__main__":
    unittest.main()
