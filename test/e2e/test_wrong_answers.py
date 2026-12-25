"""Wrong answers, base branches, catalog questions and the connect-only summary."""
import os
import unittest

from harness import E2E, GO_SERVICE, needs_go

PLAN_JSON = ('Sure: {"intent":"new","unsure":false,"note":"a new orders service","items":['
             '{"group":"aws","kind":"postgres","name":"orders-db","detail":"small, private"},'
             '{"group":"aws","kind":"sqs","name":"orders-events","detail":"standard queue"},'
             '{"group":"repo","kind":"files","name":"orders-api","detail":"Spring Boot service"}],'
             '"needs":["read access to the database secret","network access from the service to the database"]}')


class WrongAnswers(E2E):
    def test_start_asks_again(self):
        self.mkdir("taken")
        stdin = "3\n1\n\n\nmy service\ntaken\nbilling-api\nCom.Example\n\nabc\n70000\n9090\nmain\n\nbad owner!\n-\nmaybe\ny\n"
        r = self.tak("", "start", stdin=stdin)
        self.want_code(r, 0)
        self.want_out(r, '"3" is not one of the choices', "a service name is needed", '"my service" has spaces',
                      "a folder named taken already exists here", '"Com.Example" is not a Java group',
                      '"abc" is not a port', '"70000" is not a port',
                      'refusing to work directly on protected branch "main"', '"bad owner!" is not a GitHub account',
                      '"maybe" is not y or n',
                      "Command: tak new billing-api --group com.example --port 9090 --branch feature/scaffold-billing-api --local",
                      "Created billing-api")
        saved = self.read(".taksha/start.json") if self.exists(".taksha/start.json") else ""
        self.assertNotIn("my service", saved)
        self.assertNotIn("abc", saved)

    def test_existing_asks_again(self):
        self.local_repo("svc", "feature/scaffold-svc", {"README.md": "x"})
        self.git("svc", "branch", "feature/taken")
        d = os.path.join(self.root, "svc")
        stdin = f"2\n\nhttps://127.0.0.1:1/x/y.git\n{d}\n9\n1\nnope\nn\nn\n\nadd a search endpoint\n\n\nfeature/taken\nfeature/new\ny\n"
        r = self.tak("", "start", stdin=stdin)
        self.want_code(r, 3)
        self.want_out(r, "tak needs to know which service", "cannot reach https://127.0.0.1:1/x/y.git",
                      '"9" is not one of the choices',
                      "There is no branch nope. Create nope as your new work branch, starting from feature/scaffold-svc?",
                      "that looks like a description, not a ticket id", "branch feature/taken already exists in svc",
                      f"--path {d} --base feature/scaffold-svc --branch feature/new", "== Gate: branch ==")


class PublishByHand(E2E):
    def test_asks_at_each_gate(self):
        d = self.pushable_repo("svc")
        r = self.tak_in_terminal("", "\ny\ny\n", "publish", "--path", d, extra={"FAKE_GH_LOGIN": "octo"})
        self.want_out(r, "== Gate: repo ==", "== Gate: pr ==", "Approve this step? (y/n)")
        self.not_out(r, "Run `tak approve`")
        calls = self.gh_calls()
        self.assertIn("repo create octo/svc --private", calls)
        self.assertIn("pr create --base main --head feature/scaffold-svc", calls)

    def test_inside_an_agent_still_waits_for_approve(self):
        d = self.pushable_repo("svc")
        r = self.tak_in_terminal("", "\ny\ny\n", "publish", "--path", d, extra={"FAKE_GH_LOGIN": "octo", "CLAUDECODE": "1"})
        self.want_out(r, "== Gate: repo ==", "tak approve")
        self.not_out(r, "Approve this step?")
        self.assertNotIn("repo create", self.gh_calls())

    def test_start_refuses_a_repo_with_no_commits(self):
        self.git("", "init", "-q", "-b", "main", "empty-svc")
        d = self.pushable_repo("svc")
        r = self.tak_in_terminal("", f"2\n{os.path.join(self.root, 'empty-svc')}\n{d}\n2\nn\n", "start")
        self.want_out(r, "empty-svc has no commits yet", "Push my branch (feature/scaffold-svc)")
        self.not_out(r, "Push my branch ()")


class NoChanges(E2E):
    @needs_go
    def test_pr_with_no_changes_says_so_before_the_gate(self):
        self.git("", "clone", "-q", self.remote_with("calc", GO_SERVICE), "calc")
        self.git("calc", "switch", "-q", "-c", "feature/nothing")
        r = self.tak("calc", "change", "pr", "--base", "main", "--title", "Nothing")
        self.want_code(r, 1)
        self.want_out(r, "There is nothing to open a pull request for: feature/nothing has no changes compared with main", "Nothing was pushed")
        self.not_out(r, "Gate: pr", "git push")
        self.assertNotIn("pr create", self.gh_calls())
        self.write("calc/NOTES.md", "notes")
        r = self.tak("calc", "change", "pr", "--base", "main", "--title", "Nothing")
        self.want_code(r, 1)
        self.want_out(r, "You have changes that are not committed yet. Commit them on feature/nothing")

    @needs_go
    def test_pr_after_changes_are_in_main_says_so(self):
        repo = self.remote_with("calc", GO_SERVICE)
        self.git("", "clone", "-q", repo, "calc")
        self.git("calc", "switch", "-q", "-c", "feature/notes")
        self.write("calc/NOTES.md", "notes")
        self.git("calc", "add", ".")
        self.git("calc", "commit", "-q", "-m", "Add notes")
        self.git("", "clone", "-q", repo, "other")
        self.write("other/NOTES.md", "notes")
        self.git("other", "add", ".")
        self.git("other", "commit", "-q", "-m", "Add notes (#1)")
        self.git("other", "push", "-q", "origin", "main")
        r = self.tak("calc", "change", "pr", "--base", "main", "--title", "Notes again")
        self.want_code(r, 1)
        self.want_out(r, "feature/notes has no changes compared with main (its changes are already in main)")


class Planning(E2E):
    def test_prompt_shows_connect_only_summary(self):
        r = self.tak("", "start", stdin="Build an orders API with a postgres db and a queue\n\n\n\n\n\n\n\n\n", extra={"FAKE_AGENT_PLAN": PLAN_JSON})
        self.want_code(r, 3)
        self.want_out(r, "tak only connects things that already exist. It never creates cloud resources.",
                      "Connects to (on AWS): postgres orders-db, sqs orders-events",
                      "Your cloud team must grant: read access to the database secret; network access from the service to the database",
                      "Command: tak new orders-api")
        self.not_out(r, "Let tak create it", "I will create it myself", "Create these on AWS yourself", "Name or ARN")

    def test_details_not_ready_stops_with_nothing_changed(self):
        d = self.pushable_repo("svc")
        r = self.tak("", "start", stdin=f"2\n{d}\n1\n\n\ncreate a database connection to postgres\n\n\nn\n")
        self.want_code(r, 1)
        self.want_out(r, "Do you have these?", "Nothing was changed. Ask your cloud team for these")
        self.not_out(r, "[RDS PostgreSQL] What is the resource called?")

    def test_agent_garbage_changes_nothing(self):
        r = self.tak("", "start", stdin="Build something\n", extra={"FAKE_AGENT_PLAN": "not json"})
        self.want_code(r, 1)
        self.want_out(r, "could not work out what this would create", "Nothing was changed")


class Branches(E2E):
    def _home(self):
        self.local_repo("home/code/svc", "main", {"README.md": "# svc\n"})
        home = os.path.join(self.root, "home")
        self.env.update({"HOME": home, "USERPROFILE": home})
        return os.path.join(self.root, "home/code/svc")

    def test_creates_typed_base_as_new_branch(self):
        d = self._home()
        r = self.tak("", "start", stdin=f"2\n{d}\n1\nfeature/db-connection\n\n\n\ny\n")
        self.want_code(r, 3)
        self.want_out(r, "There is no branch feature/db-connection. Create feature/db-connection as your new work branch, starting from main?",
                      "--base main", "--branch feature/db-connection", "== Gate: branch ==")
        self.want_code(self.tak("", "approve"), 0)
        self.assertEqual(self.git("home/code/svc", "rev-parse", "--abbrev-ref", "HEAD"), "feature/db-connection")

    def test_base_branch_guidance(self):
        d = self._home()
        r = self.tak("", "start", stdin=f"2\n{d}\n1\nmian\n\n\n\nfeature/x\ny\n")
        self.want_code(r, 3)
        self.want_out(r, "There is no branch mian. Did you mean main?", "--base main")
        r = self.tak("", "start", stdin=f"2\n{d}\n1\nmy branch!\nn\nmaster\ndb-connection\n\n\n\n\ny\n")
        self.want_code(r, 3)
        self.want_out(r, "Use feature/my-branch as the new branch? (n keeps my branch!)", "git would not accept it as a new name",
                      "master is a protected name", "Use feature/db-connection as the new branch?", "--branch feature/db-connection")

    def test_new_branch_starts_from_main_not_a_feature_branch(self):
        d = self.pushable_repo("svc")
        r = self.tak("", "start", stdin=f"2\n{d}\n1\nfeature/db-connection\n\n\n\n\ny\n")
        self.want_code(r, 3)
        self.want_out(r, "Create feature/db-connection as your new work branch, starting from main?", "--base main", "--branch feature/db-connection")
        self.not_out(r, "starting from feature/scaffold-svc")


class Catalog(E2E):
    def test_asks_catalog_questions_before_the_agent(self):
        d = self.pushable_repo("svc")
        stdin = (f"2\n{d}\n1\n\n\ncreate a database connection to postgres\n"
                 "\n\n\n" "\n\n\n\n\n\n\n\n" "db.example.internal\nemp\napp\n\n\n" "\n\ny\n")
        r = self.tak("", "start", stdin=stdin)
        self.want_code(r, 3)
        self.want_out(r, "Which cloud is it on?", "connecting the service to RDS PostgreSQL on aws",
                      "To connect to RDS PostgreSQL on aws I need: resource name, region, endpoint (host), database name, database user, name of the secret that holds the password.",
                      "Do you have these?", "[RDS PostgreSQL] What is the resource called?",
                      "Integration: RDS PostgreSQL on aws", "endpoint: db.example.internal; db_name: emp; db_user: app",
                      "Spring dependencies: org.springframework.boot:spring-boot-starter-data-jpa",
                      "never write real passwords", "== Gate: branch ==")
        r = self.tak("", "start", stdin=f"2\n{d}\n1\n\n\nadd a retry to the controller\n\n\ny\n")
        self.not_out(r, "connecting the service to")

    def test_offers_each_integration_in_turn(self):
        d = self.pushable_repo("svc")
        r = self.tak("", "start", stdin=f"2\n{d}\n1\n\n\nconnect to postgres and a queue on aws\nn\nn\n")
        self.want_out(r, "connecting the service to RDS PostgreSQL on aws", "connecting the service to SQS queue on aws")
        self.not_out(r, "What is the resource called?")

    def test_stops_on_integration_not_in_catalog(self):
        d = self.pushable_repo("svc")
        r = self.tak("", "start", stdin=f"2\n{d}\n1\n\n\nread orders from oracle and rabbitmq\n")
        self.want_out(r, "tak has no integration for oracle, rabbitmq yet.", "Nothing has been created", "tak integrations")
        self.assertNotIn(r.code, (0, 3))
        self.not_out(r, "== Gate")

    def test_integrations_lists_catalog(self):
        r = self.tak("", "integrations", "azure")
        self.want_code(r, 0)
        self.want_out(r, "Service Bus queue", "Key Vault")
        self.not_out(r, "RDS PostgreSQL")


if __name__ == "__main__":
    unittest.main()
