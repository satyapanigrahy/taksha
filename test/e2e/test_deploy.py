"""deploy, destroy and pipeline (end to end, with fake terraform/aws/az/gcloud)."""
import http.server
import os
import threading
import unittest

from harness import E2E, GO_SERVICE, needs_go

FAKE_TERRAFORM = r"""#!/bin/sh
echo "$*" >> "$FAKE_TF_LOG"
case "$1" in
  init) echo "Terraform has been successfully initialized!" ;;
  plan)
    out=""; kind=create
    for a in "$@"; do case "$a" in -out=*) out="${a#-out=}";; -destroy) kind=destroy;; esac; done
    echo "$kind $$ $(date +%s%N)" > "$out"; echo "Plan saved" ;;
  show)
    if grep -q '^destroy' "$3"; then
      echo '{"resource_changes":[{"address":"aws_ecs_service.app","change":{"actions":["delete"]}},{"address":"aws_ecs_cluster.this","change":{"actions":["delete"]}}]}'
    elif [ -f terraform.tfstate ]; then echo '{"resource_changes":[]}'
    else
      echo '{"resource_changes":[{"address":"aws_ecs_service.app","change":{"actions":["create"]}},{"address":"aws_ecs_cluster.this","change":{"actions":["create"]}}]}'
    fi ;;
  apply)
    if grep -q '^destroy' "$3"; then rm -f terraform.tfstate; echo "Destroy complete!"; else echo state > terraform.tfstate; echo "Apply complete!"; fi ;;
  output)
    if [ -f terraform.tfstate ]; then
      printf '{"cluster_name":{"value":"calc"},"service_name":{"value":"calc"},"region":{"value":"us-east-1"},"log_group":{"value":"/taksha/calc"},"image":{"value":"img"},"port":{"value":%s},"resource_group":{"value":"calc-taksha"},"url":{"value":"http://127.0.0.1:%s/"}}' "${FAKE_APP_PORT:-8080}" "${FAKE_APP_PORT:-8080}"
    else echo '{}'; fi ;;
esac
"""

FAKE_AWS = """#!/bin/sh
echo "$*" >> "$FAKE_AWS_LOG"
case "$1 $2" in
  "sts get-caller-identity") [ -n "$FAKE_AWS_SIGNED_OUT" ] && exit 255; echo 123456789012 ;;
  "ecs list-tasks") echo arn:aws:ecs:us-east-1:123456789012:task/calc/abc ;;
  "ecs describe-tasks") echo eni-0abc ;;
  "ec2 describe-network-interfaces") echo 127.0.0.1 ;;
esac
"""

FAKE_AZ = """#!/bin/sh
echo "$*" >> "$FAKE_AZ_LOG"
case "$1 $2" in
  "account show") [ -n "$FAKE_AZ_SIGNED_OUT" ] && exit 1; echo 00000000-1111-2222-3333-444444444444 ;;
esac
"""

FAKE_GCLOUD = """#!/bin/sh
echo "$*" >> "$FAKE_GCLOUD_LOG"
case "$*" in
  "config get-value project") echo "${FAKE_GCP_PROJECT-my-proj}" ;;
  "auth application-default print-access-token") [ -n "$FAKE_GCP_NO_ADC" ] && exit 1; echo ya29.token ;;
esac
"""


class _App(http.server.BaseHTTPRequestHandler):
    def do_GET(self):
        ok = self.path == "/"
        self.send_response(200 if ok else 404)
        self.end_headers()
        self.wfile.write(b"ok" if ok else b"")

    def log_message(self, *a):
        pass


class Cloud(E2E):
    def cloud(self) -> str:
        bin_ = os.path.join(self.root, "bin")
        for name, body in (("terraform", FAKE_TERRAFORM), ("aws", FAKE_AWS), ("az", FAKE_AZ), ("gcloud", FAKE_GCLOUD)):
            p = os.path.join(bin_, name)
            with open(p, "w") as f:
                f.write(body)
            os.chmod(p, 0o755)
        srv = http.server.HTTPServer(("127.0.0.1", 0), _App)
        threading.Thread(target=srv.serve_forever, daemon=True).start()
        self.addCleanup(srv.server_close)
        self.addCleanup(srv.shutdown)
        port = str(srv.server_address[1])
        self.env.update({
            "FAKE_TF_LOG": os.path.join(self.root, "tf.log"), "FAKE_AWS_LOG": os.path.join(self.root, "aws.log"),
            "FAKE_AZ_LOG": os.path.join(self.root, "az.log"), "FAKE_GCLOUD_LOG": os.path.join(self.root, "gcloud.log"),
            "FAKE_APP_PORT": port, "TAKSHA_DEPLOY_WAIT": "2",
        })
        return port

    def log(self, name) -> str:
        try:
            return self.read(name)
        except OSError:
            return ""


class Deploy(Cloud):
    def test_stops_at_apply_gate_then_applies_the_approved_plan(self):
        port = self.cloud()
        self.clone_on_branch(GO_SERVICE, "feature/x")
        r = self.tak("calc", "deploy", "--image", "ghcr.io/acme/calc:latest", "--port", port)
        self.want_code(r, 3)
        self.want_out(r, "Wrote Terraform to deploy/aws/. Commit it on feature/x and open a PR", "== Gate: apply ==",
                      "Deploy calc to AWS (us-east-1): 2 to add", "AWS account 123456789012", "about $13 a month",
                      "+ aws_ecs_service.app", "tak destroy")
        self.assertNotIn("apply", self.log("tf.log"))
        self.assertTrue(self.exists("calc/deploy/aws/main.tf") and self.exists("calc/deploy/aws/.gitignore"))
        r = self.tak("calc", "approve")
        self.want_code(r, 0)
        self.want_out(r, "Applying the plan you approved", "Deployed calc", f"Live: http://127.0.0.1:{port}/ answered 200")
        tf = "\n" + self.log("tf.log")
        self.assertEqual((tf.count("\nplan "), tf.count("\napply ")), (1, 1), tf)
        self.assertIn("-var service=calc", tf)
        self.assertIn("-var image=ghcr.io/acme/calc:latest", tf)
        r = self.tak("calc", "deploy", "--image", "ghcr.io/acme/calc:latest", "--port", port)
        self.want_code(r, 0)
        self.want_out(r, "Nothing to change", "Live:")

    def test_on_main_says_to_branch_first(self):
        port = self.cloud()
        self.git("", "clone", "-q", self.remote_with("calc", GO_SERVICE), "calc")
        r = self.tak("calc", "deploy", "--image", "ghcr.io/acme/calc:latest", "--port", port)
        self.want_code(r, 3)
        self.want_out(r, "`git switch -c feature/deploy-aws`, commit it, then `tak change pr`")

    def test_needs_signed_in_aws(self):
        self.cloud()
        self.env["FAKE_AWS_SIGNED_OUT"] = "1"
        self.clone_on_branch(GO_SERVICE, "feature/x")
        r = self.tak("calc", "deploy", "--image", "x")
        self.want_code(r, 1)
        self.want_out(r, "not signed in", "aws configure")
        self.assertFalse(self.exists("calc/deploy"))

    def test_without_github_remote_asks_for_image(self):
        self.cloud()
        self.clone_on_branch(GO_SERVICE, "feature/x")
        r = self.tak("calc", "deploy")
        self.want_code(r, 1)
        self.want_out(r, "pass --image")

    def test_gcp_uses_the_project_and_checks_the_url(self):
        port = self.cloud()
        self.clone_on_branch(GO_SERVICE, "feature/x")
        r = self.tak("calc", "deploy", "--cloud", "gcp", "--image", "ghcr.io/acme/calc:latest", "--port", port, "--budget-email", "a@b.c")
        self.want_code(r, 3)
        self.want_out(r, "Wrote Terraform to deploy/gcp/", "--budget-email is for AWS only", "Deploy calc to GCP (us-central1): 2 to add",
                      "GCP project my-proj, region us-central1, on Cloud Run", "scales to zero")
        tf = self.log("tf.log")
        self.assertIn("-var project=my-proj", tf)
        self.assertIn("-var region=us-central1", tf)
        self.assertNotIn("budget_email", tf)
        self.assertTrue(self.exists("calc/deploy/gcp/main.tf"))
        r = self.tak("calc", "approve")
        self.want_code(r, 0)
        self.want_out(r, "Deployed calc", f"Live: http://127.0.0.1:{port}/ answered 200", "tak destroy --cloud gcp")
        self.assertEqual(self.log("aws.log"), "")

    def test_gcp_needs_project_and_adc_login(self):
        self.cloud()
        self.clone_on_branch(GO_SERVICE, "feature/x")
        self.env["FAKE_GCP_PROJECT"] = ""
        r = self.tak("calc", "deploy", "--cloud", "gcp", "--image", "x")
        self.want_code(r, 1)
        self.want_out(r, "no GCP project is set", "gcloud config set project")
        self.env.update({"FAKE_GCP_PROJECT": "p", "FAKE_GCP_NO_ADC": "1"})
        r = self.tak("calc", "deploy", "--cloud", "gcp", "--image", "x")
        self.want_code(r, 1)
        self.want_out(r, "gcloud auth application-default login")
        self.assertFalse(self.exists("calc/deploy"))

    def test_azure_then_destroy(self):
        port = self.cloud()
        self.clone_on_branch(GO_SERVICE, "feature/x")
        self.env["FAKE_AZ_SIGNED_OUT"] = "1"
        r = self.tak("calc", "deploy", "--cloud", "azure", "--image", "x")
        self.want_code(r, 1)
        self.want_out(r, "not signed in", "az login")
        self.env["FAKE_AZ_SIGNED_OUT"] = ""
        r = self.tak("calc", "deploy", "--cloud", "Azure", "--image", "img", "--port", port, "--region", "westeurope")
        self.want_code(r, 3)
        self.want_out(r, "Deploy calc to Azure (westeurope)", "Azure subscription 00000000-1111", "Container Apps")
        self.want_code(self.tak("calc", "approve"), 0)
        self.assertIn("-var subscription_id=00000000-1111-2222-3333-444444444444", self.log("tf.log"))
        r = self.tak("calc", "destroy", "--cloud", "azure")
        self.want_code(r, 3)
        self.want_out(r, "Destroy calc on Azure")
        r = self.tak("calc", "approve", stdin="calc\n")
        self.want_code(r, 0)
        self.want_out(r, "Destroyed calc", "on Azure")
        self.assertFalse(self.exists("calc/deploy/azure/terraform.tfstate"))

    def test_rejects_unknown_cloud(self):
        self.cloud()
        self.clone_on_branch(GO_SERVICE, "feature/x")
        r = self.tak("calc", "deploy", "--cloud", "oracle", "--image", "x")
        self.want_code(r, 1)
        self.want_out(r, "choose one of aws, azure, gcp")

    def test_destroy_needs_the_service_name_typed(self):
        port = self.cloud()
        self.clone_on_branch(GO_SERVICE, "feature/x")
        self.want_out(self.tak("calc", "destroy"), "Nothing deployed")
        self.want_code(self.tak("calc", "deploy", "--image", "img", "--port", port), 3)
        self.want_code(self.tak("calc", "approve"), 0)
        r = self.tak("calc", "destroy")
        self.want_code(r, 3)
        self.want_out(r, "== Gate: destroy ==", "Destroy calc on AWS (us-east-1): 2 resource(s)", "- aws_ecs_cluster.this")
        self.want_code(self.tak("calc", "approve", stdin="oops\n"), 1)
        self.assertTrue(self.exists("calc/deploy/aws/terraform.tfstate"), "a wrong name must not destroy anything")
        r = self.tak("calc", "approve", stdin="calc\n")
        self.want_code(r, 0)
        self.want_out(r, "Destroyed calc")
        self.assertFalse(self.exists("calc/deploy/aws/terraform.tfstate"))


class Pipeline(E2E):
    @needs_go
    def test_on_main_moves_to_feature_branch_after_gate(self):
        files = dict(GO_SERVICE, **{"Dockerfile": "FROM scratch\n", ".gitignore": ".taksha/\n"})
        self.git("", "clone", "-q", self.remote_with("calc", files), "calc")
        r = self.tak("calc", "pipeline")
        self.want_code(r, 3)
        self.want_out(r, "Detected a go project", "add   .github/workflows/taksha-ci.yml", "add   .github/workflows/taksha-release.yml",
                      "== Gate: pipeline ==", "git switch -c feature/taksha-pipeline")
        self.assertFalse(self.exists("calc/.github/workflows/taksha-ci.yml"))
        r = self.tak("calc", "approve")
        self.want_code(r, 0)
        self.want_out(r, "Committed the pipeline on feature/taksha-pipeline", "tak change pr --base main")
        self.assertEqual(self.git("calc", "rev-parse", "--abbrev-ref", "HEAD"), "feature/taksha-pipeline")
        self.assertNotIn("taksha-", self.git("calc", "ls-tree", "-r", "--name-only", "main"))
        committed = self.git("calc", "show", "--name-only", "--format=", "HEAD")
        for f in ("taksha-ci.yml", "taksha-security.yml", "taksha-release.yml"):
            self.assertIn(f, committed)
        self.assertNotIn(".taksha", committed)
        self.want_out(self.tak("calc", "pipeline"), "Nothing to add")

    @needs_go
    def test_skips_what_the_repo_already_has(self):
        files = dict(GO_SERVICE, **{".github/workflows/ci.yml": "jobs:\n  t:\n    steps:\n      - run: go test ./...\n"})
        self.clone_on_branch(files, "feature/ci")
        r = self.tak("calc", "pipeline", "--only", "ci,release")
        self.want_code(r, 0)
        self.want_out(r, "skip  .github/workflows/taksha-ci.yml: .github/workflows/ci.yml already does this", "no Dockerfile", "Nothing to add")

    @needs_go
    def test_rejected_changes_nothing(self):
        self.clone_on_branch(GO_SERVICE, "feature/ci")
        self.want_code(self.tak("calc", "pipeline"), 3)
        self.want_code(self.tak("calc", "reject"), 0)
        self.assertFalse(self.exists("calc/.github/workflows/taksha-ci.yml"))

    @needs_go
    def test_status_shows_failure_log(self):
        self.clone_on_branch(GO_SERVICE, "feature/ci")
        runs = ('[{"databaseId":7,"workflowName":"taksha-ci","status":"completed","conclusion":"failure","url":"https://github.com/acme/calc/actions/runs/7","headBranch":"feature/ci","event":"pull_request"},'
                '{"databaseId":6,"workflowName":"taksha-ci","status":"completed","conclusion":"success","url":"u6","headBranch":"feature/ci","event":"push"},'
                '{"databaseId":5,"workflowName":"taksha-release","status":"in_progress","conclusion":"","url":"u5","headBranch":"feature/ci","event":"push"}]')
        r = self.tak("calc", "pipeline", "status", extra={"FAKE_GH_RUNS": runs})
        self.want_code(r, 1)
        self.want_out(r, "Latest runs on feature/ci:", "FAIL taksha-ci", "...  taksha-release", "taksha-ci failed", "--- FAIL: TestAdd", "Hint: a test failed")
        self.not_out(r, "u6")
        self.assertIn("run list --branch feature/ci", self.gh_calls())


if __name__ == "__main__":
    unittest.main()
