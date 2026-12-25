"""The guided `tak` start, prompts, agents, doctor and PR-with-tests (end to end)."""
import os
import shutil
import unittest

from harness import E2E, GO_SERVICE, FAKE_AGENT, needs_go


class Tests(E2E):
    @needs_go
    def test_pr_runs_tests_then_opens(self):
        self.clone_on_branch(GO_SERVICE, "feature/ok")
        self.write("calc/NOTES.md", "notes\n")
        self.git("calc", "add", ".")
        self.git("calc", "commit", "-q", "-m", "notes")
        r = self.tak("calc", "change", "pr", "--base", "main", "--title", "Notes")
        self.want_code(r, 3)
        self.want_out(r, "Tests passed. Coverage:", "Tests: passed (go test -cover ./...)", "Coverage: ")
        self.want_code(self.tak("calc", "approve"), 0)
        calls = self.gh_calls()
        self.assertIn("pr create --base main --head feature/ok --title Notes", calls)
        self.assertIn("Coverage:", calls)

    @needs_go
    def test_doctor_ready(self):
        self.clone_on_branch(GO_SERVICE, "feature/doc")
        self.git("calc", "config", "user.name", "e2e")
        self.git("calc", "config", "user.email", "e2e@example.com")
        self.write("calc/.gitignore", ".taksha/\n")
        r = self.tak("calc", "doctor")
        self.want_code(r, 0)
        self.want_out(r, "ok    git:", "ok    gh sign-in", "ok    build tool (go)", "ok    .taksha ignored by git", "Ready.")

    @needs_go
    def test_doctor_explains_what_is_missing(self):
        self.clone_on_branch(GO_SERVICE, "feature/doc")
        r = self.tak("calc", "doctor")
        self.want_code(r, 1)
        self.want_out(r, "FAIL  git identity", "FAIL  .taksha ignored by git", "add `.taksha/` to .gitignore", "required check(s) failed")
        self.not_out(r, "FAIL  gh")


class Guided(E2E):
    def test_new_service_asks_then_scaffolds(self):
        r = self.tak("", "start", stdin="1\n\nbilling-api\n\n9090\n\n\n\n")
        self.want_code(r, 0)
        self.want_out(r, "what are we working on?", "sign in first with `gh auth login`", "Here is what tak will do:",
                      "Command: tak new billing-api --group com.example --port 9090 --branch feature/scaffold-billing-api", "Created billing-api")
        self.assertTrue(self.exists("billing-api/pom.xml"))

    def test_existing_service_stops_at_gate_then_approves(self):
        repo = self.remote("orders")
        r = self.tak("", "start", stdin="2\n" + repo + "\n\nPAY-42\nAdd retry\n\n\ny\n")
        self.want_code(r, 3)
        self.want_out(r, "New branch name (suggested, Enter to accept) [feature/pay-42-add-retry]", "== Gate: branch ==")
        self.assertFalse(self.exists("orders"))
        r = self.tak("", "approve")
        self.want_code(r, 3)
        self.want_out(r, "== Gate: code ==", "Prompt: PAY-42: Add retry")
        r = self.tak("", "approve")
        self.want_code(r, 0)
        self.want_out(r, "Committed the agent's work")
        self.assertEqual(self.git("orders", "rev-parse", "--abbrev-ref", "HEAD"), "feature/pay-42-add-retry")

    def test_continues_a_run_that_failed(self):
        self.write("billing-api", "in the way")
        r = self.tak("", "start", stdin="1\n\nbilling-api\n\n9090\n\n\n\n")
        self.want_code(r, 1)
        self.want_out(r, "did not finish", "run `tak` again here to continue")
        os.remove(os.path.join(self.root, "billing-api"))
        r = self.tak("", "start", stdin="\n\n")
        self.want_code(r, 0)
        self.want_out(r, "this did not finish", "tak new billing-api --group com.example --port 9090", "Continue where you left off?", "Created billing-api")
        self.not_out(r, "what are we working on?")
        r = self.tak("", "start", stdin="1\n\nbilling-api-2\n\n\n\n\nn\n")
        self.want_out(r, "what are we working on?")
        self.not_out(r, "left off")

    def test_remembers_each_answer(self):
        r = self.tak("", "start", stdin="1\n\nbilling-api\n")
        self.want_code(r, 1)
        self.want_out(r, "Your answers so far are saved")
        r = self.tak("", "start", stdin="y\n\n9090\n\n\n\n")
        self.want_code(r, 0)
        self.want_out(r, "you stopped part-way", "Service name", "billing-api",
                      "Choose 1 or 2, or describe what you want: 1 (saved)", "billing-api (saved)", "HTTP port [8080]",
                      "Command: tak new billing-api --group com.example --port 9090", "Created billing-api")
        self.not_out(r, "what are we working on?")

    def test_continue_can_change_answers(self):
        self.want_code(self.tak("", "start", stdin="1\n\nbilling-api\n"), 1)
        r = self.tak("", "start", stdin="e\n\n\nledger-api\n\n\n\n\n\n")
        self.want_code(r, 0)
        self.want_out(r, "Choose 1 or 2, or describe what you want [1]", "[billing-api]", "Created ledger-api")

    def test_new_suggests_the_publish_command(self):
        r = self.tak("", "new", "orders-api", extra={"FAKE_GH_LOGIN": "satya"})
        self.want_code(r, 0)
        self.want_out(r, "To publish it and open a PR into main, run: tak new orders-api --github satya")
        self.want_out(self.tak("", "new", "billing-api", "--local"), "tak new billing-api --github <owner>")

    def test_owner_defaults_to_your_github_account(self):
        gh = {"FAKE_GH_LOGIN": "satya"}
        r = self.tak("", "start", stdin="1\n\nbilling-api\n\n\n\n\n\n", extra=gh)
        self.want_code(r, 3)
        self.want_out(r, "Signed in to GitHub as satya", "(Enter for your account, - to keep it local) [satya]", "github.com/satya/billing-api", "== Gate: repo ==")
        self.mkdir("two")
        r = self.tak("two", "start", stdin="1\n\nledger-api\n\n\n\n-\n\n", extra=gh)
        self.want_code(r, 0)
        self.want_out(r, "--local", "stays on this computer", "Created ledger-api")
        self.not_out(r, "Gate: repo")

    def test_say_no_changes_nothing(self):
        r = self.tak("", "start", stdin="1\n\nbilling-api\n\n\n\n\nn\n")
        self.want_code(r, 0)
        self.want_out(r, "Stopped. Nothing was changed.")
        self.assertFalse(self.exists("billing-api"))

    def test_refuses_protected_branch(self):
        repo = self.remote("orders")
        r = self.tak("", "start", stdin="2\n" + repo + "\n\n\n\nmain\n")
        self.want_code(r, 1)
        self.want_out(r, "protected branch")

    def test_plain_tak_without_terminal_prints_help(self):
        r = self.tak("", stdin="")
        self.want_code(r, 0)
        self.want_out(r, "Usage:")

    def test_new_refuses_main_as_feature_branch(self):
        r = self.tak("", "new", "orders-api", "--branch", "main")
        self.want_code(r, 1)
        self.want_out(r, "protected branch")
        self.assertFalse(self.exists("orders-api"))

    def test_terminal_asks_at_each_gate_and_offers_pr_or_push(self):
        repo = self.remote("orders")
        r = self.tak_in_terminal("", "2\n" + repo + "\n\n\nAdd retry\n\n\ny\ny\ny\npr\ny\n", "start")
        self.want_out(r, "== Gate: branch ==", "== Gate: code ==", "Committed the agent's work", "== Gate: pr ==", "Posted Taksha's review")
        calls = self.gh_calls()
        self.assertIn("pr create --base main --head feature/add-retry --title Add retry", calls)
        self.assertNotIn("pr merge", calls)
        self.assertEqual(self.git("orders", "rev-parse", "--abbrev-ref", "HEAD"), "feature/add-retry")
        self.assertFalse(self.exists(".taksha/pending.json") or self.exists("orders/.taksha/pending.json"))
        self.assertIn("(terminal)", self.read(".taksha/log.jsonl"))

    def test_terminal_push_instead_of_pr(self):
        repo = self.remote("orders")
        r = self.tak_in_terminal("", "2\n" + repo + "\n\n\nAdd retry\n\n\ny\ny\ny\npush\ny\n", "start")
        self.want_out(r, "== Gate: push ==")
        self.assertIn("feature/add-retry", self.git("remotes/orders.git", "branch"))
        self.assertNotIn("pr create", self.gh_calls())


class Prompts(E2E):
    def test_new_with_prompt_stops_at_code_gate_then_agent_codes(self):
        r = self.tak("", "new", "orders-api", "--prompt", "An orders API with create and list endpoints", "--skip-tests")
        self.want_code(r, 3)
        self.want_out(r, "== Gate: code ==", "Let fake-agent write code", "Prompt: An orders API")
        self.assertEqual(self.agent_runs(), 0)
        r = self.tak("", "approve")
        self.want_code(r, 0)
        self.want_out(r, "Committed the agent's work on feature/scaffold-orders-api")
        self.assertEqual(self.agent_runs(), 1)
        self.assertTrue(self.exists("orders-api/AGENT_NOTES.md"))
        log = self.git("orders-api", "log", "-1", "--format=%B")
        self.assertIn("Taksha-Prompt: ", log)
        self.assertIn("An orders API", log)
        self.assertEqual(self.git("orders-api", "ls-tree", "-r", "--name-only", "main"), "")
        self.assertIn("Do not run git commit, git push, gh", self.read("agent.log"))

    def test_prompt_and_github_runs_agent_once(self):
        self.want_code(self.tak("", "new", "orders-api", "--prompt", "Orders API", "--github", "acme", "--skip-tests"), 3)
        r = self.tak("", "approve")
        self.want_code(r, 3)
        self.want_out(r, "== Gate: repo ==")
        r = self.tak("", "approve")
        self.want_code(r, 3)
        self.want_out(r, "The code for this prompt is already on", "== Gate: pr ==")
        self.want_code(self.tak("", "approve"), 0)
        self.assertEqual(self.agent_runs(), 1)
        self.assertIn("pr create --base main --head feature/scaffold-orders-api", self.gh_calls())

    @needs_go
    def test_change_start_with_prompt_codes_and_tests(self):
        repo = self.remote_with("calc", GO_SERVICE)
        args = ["change", "start", "--repo", repo, "--base", "main", "--branch", "feature/notes", "--prompt", "Add release notes"]
        self.want_code(self.tak("", *args), 3)
        r = self.tak("", "approve")
        self.want_code(r, 3)
        self.want_out(r, "== Gate: code ==")
        r = self.tak("", "approve")
        self.want_code(r, 0)
        self.want_out(r, "Committed the agent's work on feature/notes", "Tests passed", "Your change is ready on feature/notes", "tak change pr")
        self.assertTrue(self.exists("calc/AGENT_NOTES.md"))
        self.assertEqual(self.agent_runs(), 1)

    def test_agent_missing_or_idle(self):
        r = self.tak("", "new", "a-api", "--prompt", "x", "--skip-tests", extra={"TAKSHA_AGENT": "no-such-agent"})
        self.want_code(r, 1)
        self.want_out(r, "no-such-agent")
        self.want_code(self.tak("", "new", "b-api", "--prompt", "do nothing", "--skip-tests"), 3)
        r = self.tak("", "approve", extra={"FAKE_AGENT_NOOP": "1"})
        self.want_code(r, 1)
        self.want_out(r, "made no changes")

    def test_new_names_service_from_prompt(self):
        r = self.tak("", "new", "--prompt", "Build an employee service that stores leave requests", "--skip-tests")
        self.want_code(r, 3)
        self.want_out(r, "Service name from your prompt: employee-service", "== Gate: code ==")
        r = self.tak("", "approve")
        self.want_code(r, 0)
        self.want_out(r, "Committed the agent's work on feature/scaffold-employee-service")
        self.assertTrue(self.exists("employee-service/pom.xml"))

    def test_new_without_name_or_prompt_is_refused(self):
        r = self.tak("", "new")
        self.want_code(r, 1)
        self.want_out(r, "usage: tak new <name>")

    def test_start_new_suggests_name_from_prompt(self):
        r = self.tak("", "start", stdin="1\nCreate a REST API for customer orders\n\n\n\n\n\n\n\n")
        self.want_code(r, 3)
        self.want_out(r, "Service name (suggested from your prompt, Enter to accept) [customer-orders-api]",
                      "Feature branch for the first code [feature/scaffold-customer-orders-api]", "Command: tak new customer-orders-api")

    def test_existing_suggests_short_branch_from_long_prompt(self):
        repo = self.remote("orders")
        r = self.tak("", "start", stdin="2\n" + repo + "\n\n\nAdd an endpoint that returns the list of employees in a department with paging\n\n\ny\n")
        self.want_code(r, 3)
        self.want_out(r, "[feature/add-endpoint-returns-list-employees]", "== Gate: branch ==")

    def test_branch_from_ticket_alone(self):
        repo = self.remote("orders")
        r = self.tak("", "change", "start", "--repo", repo, "--base", "main", "--ticket", "EMP-7")
        self.want_code(r, 3)
        self.want_out(r, "Suggested branch: feature/emp-7", "== Gate: branch ==")


class ChoosingAgent(E2E):
    def _copilot(self):
        p = os.path.join(self.root, "bin", "copilot")
        with open(p, "w") as f:
            f.write(FAKE_AGENT)
        os.chmod(p, 0o755)

    def test_agent_flag_runs_preset_agent(self):
        self._copilot()
        r = self.tak("", "new", "orders-api", "--prompt", "Orders API", "--agent", "copilot", "--skip-tests")
        self.want_code(r, 3)
        self.want_out(r, "Let copilot write code")
        self.want_code(self.tak("", "approve"), 0)
        log = self.read("agent.log")
        self.assertTrue(log.startswith("--allow-all-tools --deny-tool shell(git) --deny-tool shell(gh) -p "), log)
        self.assertIn("Orders API", log)

    def test_missing_agent_explains_install(self):
        if shutil.which("codex"):
            self.skipTest("codex is installed")
        r = self.tak("", "new", "orders-api", "--prompt", "Orders API", "--agent", "codex")
        self.want_code(r, 1)
        self.want_out(r, "Codex CLI (OpenAI, ChatGPT) is not installed", "npm install -g @openai/codex", "gemini", "copilot")
        self.assertFalse(self.exists("orders-api"))

    def test_start_lets_you_pick_the_agent(self):
        self._copilot()
        r = self.tak("", "start", stdin="1\nOrders API\n4\norders-api\n\n\n\n\n\n")
        self.want_code(r, 3)
        self.want_out(r, "Which AI coding agent should write the code?", "4) copilot  GitHub Copilot CLI (installed)",
                      "5) fake-agent (from TAKSHA_AGENT)", "--agent copilot", "Let copilot write code")


if __name__ == "__main__":
    unittest.main()
