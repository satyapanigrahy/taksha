// Package e2e runs the real tak binary end to end: real git against local
// repositories, and a fake `gh` that records what it was asked to do.
// Nothing here touches the network or GitHub.
package e2e

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

var takBin string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "tak-e2e-bin")
	if err != nil {
		panic(err)
	}
	if ext := os.Getenv("TAK_BIN"); ext != "" {
		takBin = ext
		code := m.Run()
		os.RemoveAll(dir)
		os.Exit(code)
	}
	takBin = filepath.Join(dir, "tak")
	if runtime.GOOS == "windows" {
		takBin += ".exe"
	}
	build := exec.Command("go", "build", "-o", takBin, "../../cmd/tak")
	build.Stdout, build.Stderr = os.Stdout, os.Stderr
	if err := build.Run(); err != nil {
		fmt.Fprintln(os.Stderr, "building tak failed:", err)
		os.Exit(1)
	}
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

// env is one isolated sandbox: a work dir, a fake gh on PATH, git identity.
type env struct {
	t     *testing.T
	root  string
	ghLog string
	vars  []string
}

// fakeAgent stands in for Claude Code: it records the prompt and writes a file.
const fakeAgent = `#!/bin/sh
echo "$*" >> "$FAKE_AGENT_LOG"
case "$*" in *"planning brain of tak"*) n=$(cat "$FAKE_AGENT_LOG.n" 2>/dev/null || echo 0); n=$((n+1)); echo $n > "$FAKE_AGENT_LOG.n"; sed -n "${n}p" "$FAKE_AGENT_REPLIES"; exit 0 ;; esac
case "$*" in *"planning step of a tool that connects"*) printf '%s' "$FAKE_AGENT_PLAN"; exit 0 ;; esac
[ -n "$FAKE_AGENT_NOOP" ] && exit 0
echo "built by the agent" > AGENT_NOTES.md
`

const fakeGH = `#!/bin/sh
# Fake gh: records every call, succeeds unless told otherwise.
echo "$*" >> "$FAKE_GH_LOG"
case "$*" in
  "pr view "*headRefName*) [ -n "$FAKE_GH_PR_HEAD" ] && echo "$FAKE_GH_PR_HEAD"; exit 0 ;;
  "pr view "*baseRefName*) echo main; exit 0 ;;
esac
case "$1 $2" in
  "pr checks") exit "${FAKE_GH_CHECKS_EXIT:-0}" ;;
  "pr create") echo "https://github.com/acme/orders/pull/1" ;;
  "pr list")   [ -n "$FAKE_GH_OPEN_PR" ] && echo "$FAKE_GH_OPEN_PR" ;;
  "pr view")   exit 1 ;;
  "repo create") git init -q --bare "$FAKE_GH_LOG.remote.git" && git remote add origin "$FAKE_GH_LOG.remote.git" ;;
  "run list")  if [ -n "$FAKE_GH_RUNS" ]; then printf '%s' "$FAKE_GH_RUNS"; else echo "[]"; fi ;;
  "api user")  if [ -n "$FAKE_GH_LOGIN" ]; then echo "$FAKE_GH_LOGIN"; elif [ -f "$FAKE_GH_LOG.signedin" ]; then echo signed-in-user; fi ;;
  "api repos/"*) [ -n "$FAKE_GH_REPO_EXISTS" ] || exit 1 ;;
  "auth login") touch "$FAKE_GH_LOG.signedin" ;;
  "run view")  printf 'build\tTests run: 3, Failures: 1, Errors: 0\nbuild\t--- FAIL: TestAdd\n' ;;
esac
exit 0
`

func newEnv(t *testing.T) *env {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("e2e tests use a POSIX shell fake for gh")
	}
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	root := t.TempDir()
	bin := filepath.Join(root, "bin")
	must(t, os.MkdirAll(bin, 0o755))
	must(t, os.WriteFile(filepath.Join(bin, "gh"), []byte(fakeGH), 0o755))
	must(t, os.WriteFile(filepath.Join(bin, "fake-agent"), []byte(fakeAgent), 0o755))
	e := &env{t: t, root: root, ghLog: filepath.Join(root, "gh.log")}
	e.vars = append(os.Environ(),
		"PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"),
		"FAKE_GH_LOG="+e.ghLog,
		"FAKE_AGENT_LOG="+filepath.Join(root, "agent.log"),
		"TAKSHA_AGENT=fake-agent",
		"GIT_AUTHOR_NAME=e2e", "GIT_AUTHOR_EMAIL=e2e@example.com",
		"GIT_COMMITTER_NAME=e2e", "GIT_COMMITTER_EMAIL=e2e@example.com",
		"GIT_CONFIG_GLOBAL=/dev/null", "TAKSHA_ENV=", "TAKSHA_NO_UPDATE_CHECK=1",
		"JIRA_URL=", "JIRA_EMAIL=", "JIRA_API_TOKEN=", "JIRA_PAT=",
		// tests stand in for a person, even when run from an agent's shell
		"CLAUDECODE=", "GEMINI_CLI=", "CODEX_SANDBOX=", "TAKSHA_AGENT_RUN=",
	)
	return e
}

type result struct {
	out  string
	code int
}

// tak runs the binary in dir (relative to the sandbox root).
func (e *env) tak(dir string, args ...string) result {
	return e.run(dir, nil, takBin, args...)
}

func (e *env) takWith(dir string, extra []string, args ...string) result {
	return e.run(dir, extra, takBin, args...)
}

func (e *env) run(dir string, extra []string, name string, args ...string) result {
	e.t.Helper()
	cmd := exec.Command(name, args...)
	cmd.Dir = filepath.Join(e.root, dir)
	cmd.Env = append(append([]string{}, e.vars...), extra...)
	var buf bytes.Buffer
	cmd.Stdout, cmd.Stderr = &buf, &buf
	err := cmd.Run()
	code := 0
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		code = ee.ExitCode()
	} else if err != nil {
		e.t.Fatalf("running %s: %v", name, err)
	}
	return result{buf.String(), code}
}

func (e *env) git(dir string, args ...string) string {
	e.t.Helper()
	r := e.run(dir, nil, "git", args...)
	if r.code != 0 {
		e.t.Fatalf("git %v failed: %s", args, r.out)
	}
	return strings.TrimSpace(r.out)
}

// remote creates a bare repo with one commit on main and returns its path.
func (e *env) remote(name string) string {
	e.t.Helper()
	return e.remoteWith(name, map[string]string{"README.md": "# " + name + "\n"})
}

// remoteWith is remote with the given files in the first commit.
func (e *env) remoteWith(name string, files map[string]string) string {
	e.t.Helper()
	bare := filepath.Join(e.root, "remotes", name+".git")
	must(e.t, os.MkdirAll(bare, 0o755))
	e.git("remotes/"+name+".git", "init", "-q", "--bare", "-b", "main")
	seed := "seed-" + name
	must(e.t, os.MkdirAll(filepath.Join(e.root, seed), 0o755))
	e.git(seed, "init", "-q", "-b", "main")
	for f, body := range files {
		must(e.t, os.MkdirAll(filepath.Dir(filepath.Join(e.root, seed, f)), 0o755))
		must(e.t, os.WriteFile(filepath.Join(e.root, seed, f), []byte(body), 0o644))
	}
	e.git(seed, "add", ".")
	e.git(seed, "commit", "-q", "-m", "init")
	e.git(seed, "push", "-q", bare, "main")
	return bare
}

func (e *env) ghCalls() string {
	b, _ := os.ReadFile(e.ghLog)
	return string(b)
}

func (e *env) mkdir(dir string) {
	must(e.t, os.MkdirAll(filepath.Join(e.root, dir), 0o755))
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func wantCode(t *testing.T, r result, code int) {
	t.Helper()
	if r.code != code {
		t.Fatalf("exit code %d, want %d\n%s", r.code, code, r.out)
	}
}

func wantOut(t *testing.T, r result, parts ...string) {
	t.Helper()
	for _, p := range parts {
		if !strings.Contains(r.out, p) {
			t.Fatalf("output missing %q:\n%s", p, r.out)
		}
	}
}

func exists(e *env, p string) bool {
	_, err := os.Stat(filepath.Join(e.root, p))
	return err == nil
}

// ---------- basics ----------

func TestHelpAndVersion(t *testing.T) {
	e := newEnv(t)
	wantOut(t, e.tak("", "--help"), "tak approve", "tak reject")
	r := e.tak("", "version")
	wantCode(t, r, 0)
	wantOut(t, r, "tak ")
	wantCode(t, e.tak("", "nope"), 1)
}

// ---------- tak new ----------

func TestNewScaffoldsACommittedService(t *testing.T) {
	e := newEnv(t)
	r := e.tak("", "new", "orders-api", "--group", "io.satya")
	wantCode(t, r, 0)
	for _, f := range []string{
		"orders-api/pom.xml",
		"orders-api/Dockerfile",
		"orders-api/.github/workflows/ci.yml",
		"orders-api/src/main/java/io/satya/ordersapi/OrdersApiApplication.java",
		"orders-api/src/main/java/io/satya/ordersapi/HelloController.java",
	} {
		if !exists(e, f) {
			t.Errorf("missing %s", f)
		}
	}
	if log := e.git("orders-api", "log", "--oneline"); !strings.Contains(log, "Scaffold orders-api with Taksha") {
		t.Fatalf("no scaffold commit: %s", log)
	}
	if b := e.git("orders-api", "rev-parse", "--abbrev-ref", "HEAD"); b != "feature/scaffold-orders-api" {
		t.Fatalf("code must be on a feature branch, got %q", b)
	}
	if files := e.git("orders-api", "ls-tree", "-r", "--name-only", "main"); files != "" {
		t.Fatalf("main must hold no code, only an empty first commit; has:\n%s", files)
	}
	// Only a read-only lookup of the signed-in account, to suggest the publish command.
	if calls := strings.TrimSpace(strings.ReplaceAll(e.ghCalls(), "api user --jq .login", "")); calls != "" {
		t.Fatalf("plain tak new must not change anything on GitHub: %s", e.ghCalls())
	}
}

func TestNewRejectsBadInput(t *testing.T) {
	e := newEnv(t)
	for _, args := range [][]string{
		{"new", "Orders"},
		{"new", "x"},
		{"new", "bad_name"},
		{"new", "ok-name", "--group", "Not.Valid"},
		{"new"},
	} {
		if r := e.tak("", args...); r.code == 0 {
			t.Errorf("tak %v should fail:\n%s", args, r.out)
		}
	}
	wantCode(t, e.tak("", "new", "orders-api"), 0)
	r := e.tak("", "new", "orders-api")
	wantCode(t, r, 1)
	wantOut(t, r, "already exists")
}

func TestNewGithubAsksForRepoThenPRThenReviews(t *testing.T) {
	e := newEnv(t)
	args := []string{"new", "orders-api", "--github", "acme", "--skip-tests"}

	// 1. Repo gate: nothing on GitHub yet.
	r := e.tak("", args...)
	wantCode(t, r, 3)
	wantOut(t, r, "== Gate: repo ==", "Create a new private GitHub repository named acme/orders-api", "tak approve")
	if strings.Contains(e.ghCalls(), "repo create") {
		t.Fatal("repo must not be created before approval")
	}

	// 2. Approve: repo created, then it stops again at the PR gate.
	r = e.tak("", "approve")
	wantCode(t, r, 3)
	wantOut(t, r, "Created github.com/acme/orders-api", "Your initial code is ready on feature/scaffold-orders-api", "== Gate: pr ==")
	calls := e.ghCalls()
	if !strings.Contains(calls, "repo create acme/orders-api --private --source . --remote origin") {
		t.Fatalf("gh repo create not called as expected: %s", calls)
	}
	if strings.Contains(calls, "pr create") {
		t.Fatal("no PR before the pr gate is approved")
	}
	remote := e.ghLog + ".remote.git"
	out, err := exec.Command("git", "--git-dir", remote, "ls-tree", "-r", "--name-only", "main").CombinedOutput()
	if err != nil || strings.TrimSpace(string(out)) != "" {
		t.Fatalf("remote main must stay empty: %v %s", err, out)
	}

	// 3. Approve again: branch pushed, PR opened, review comment posted. No merge.
	r = e.tak("", "approve")
	wantCode(t, r, 0)
	wantOut(t, r, "Posted Taksha's review", "tak change merge")
	calls = e.ghCalls()
	if strings.Count(calls, "repo create") != 1 {
		t.Fatalf("repo must be created exactly once: %s", calls)
	}
	for _, want := range []string{"pr create --base main --head feature/scaffold-orders-api", "pr comment https://github.com/acme/orders/pull/1 --body ### Taksha review"} {
		if !strings.Contains(calls, want) {
			t.Fatalf("missing gh call %q:\n%s", want, calls)
		}
	}
	if strings.Contains(calls, "pr merge") {
		t.Fatal("merging must stay a separate, manual step")
	}
	if _, err := exec.Command("git", "--git-dir", remote, "rev-parse", "--verify", "feature/scaffold-orders-api").CombinedOutput(); err != nil {
		t.Fatal("feature branch not pushed")
	}
}

func TestNewGithubRejectAtPRGate(t *testing.T) {
	e := newEnv(t)
	wantCode(t, e.tak("", "new", "orders-api", "--github", "acme", "--skip-tests"), 3)
	wantCode(t, e.tak("", "approve"), 3)
	r := e.tak("", "reject")
	wantCode(t, r, 0)
	if strings.Contains(e.ghCalls(), "pr create") {
		t.Fatal("reject at the pr gate must not open a PR")
	}
}

func TestNewGithubAfterPlainNew(t *testing.T) {
	e := newEnv(t)
	wantCode(t, e.tak("", "new", "orders-api"), 0)
	wantCode(t, e.tak("", "new", "orders-api", "--github", "acme", "--skip-tests"), 3)
	wantCode(t, e.tak("", "approve"), 3)
	if !strings.Contains(e.ghCalls(), "repo create acme/orders-api") {
		t.Fatalf("publishing an existing service should work: %s", e.ghCalls())
	}
}

// ---------- branch gate ----------

func TestChangeStartGateApproveClonesAndBranches(t *testing.T) {
	e := newEnv(t)
	repo := e.remote("orders")
	r := e.tak("", "change", "start", "--repo", repo, "--base", "main", "--ticket", "PAY-42", "--desc", "Add retry")
	wantCode(t, r, 3)
	wantOut(t, r, "Suggested branch: feature/pay-42-add-retry", "== Gate: branch ==")
	if exists(e, "orders") {
		t.Fatal("nothing may be cloned before approval")
	}
	wantOut(t, e.tak("", "status"), "Waiting for approval: branch")

	wantCode(t, e.tak("", "approve"), 0)
	if got := e.git("orders", "rev-parse", "--abbrev-ref", "HEAD"); got != "feature/pay-42-add-retry" {
		t.Fatalf("branch = %q", got)
	}
}

func TestRejectCancelsAndNothingHappens(t *testing.T) {
	e := newEnv(t)
	repo := e.remote("orders")
	wantCode(t, e.tak("", "change", "start", "--repo", repo, "--base", "main", "--branch", "feature/x"), 3)
	r := e.tak("", "reject")
	wantCode(t, r, 0)
	wantOut(t, r, "Nothing was changed")
	if exists(e, "orders") {
		t.Fatal("reject must not clone")
	}
	wantCode(t, e.tak("", "approve"), 1)
}

func TestApprovalIsOneShot(t *testing.T) {
	e := newEnv(t)
	repo := e.remote("orders")
	wantCode(t, e.tak("", "change", "start", "--repo", repo, "--base", "main", "--branch", "feature/x"), 3)
	wantCode(t, e.tak("", "approve"), 0)
	r := e.tak("", "approve")
	wantCode(t, r, 1)
	wantOut(t, r, "nothing is waiting for approval")
}

func TestExpiredApprovalIsRefused(t *testing.T) {
	e := newEnv(t)
	repo := e.remote("orders")
	wantCode(t, e.tak("", "change", "start", "--repo", repo, "--base", "main", "--branch", "feature/x"), 3)
	p := filepath.Join(e.root, ".taksha", "pending.json")
	b, err := os.ReadFile(p)
	must(t, err)
	var pending map[string]any
	must(t, json.Unmarshal(b, &pending))
	pending["created"] = time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)
	b, _ = json.Marshal(pending)
	must(t, os.WriteFile(p, b, 0o600))
	r := e.tak("", "approve")
	wantCode(t, r, 1)
	wantOut(t, r, "expired")
	if exists(e, "orders") {
		t.Fatal("an expired approval must not clone")
	}
}

func TestProtectedBranchesRefused(t *testing.T) {
	e := newEnv(t)
	repo := e.remote("orders")
	for _, b := range []string{"main", "master", "develop", "-x", "a..b"} {
		r := e.tak("", "change", "start", "--repo", repo, "--base", "main", "--branch", b)
		if r.code == 0 || r.code == 3 {
			t.Errorf("branch %q should be refused before any gate:\n%s", b, r.out)
		}
	}
}

// ---------- --yes ----------

func TestYesNeedsDevEnv(t *testing.T) {
	e := newEnv(t)
	repo := e.remote("orders")
	r := e.tak("", "change", "start", "--repo", repo, "--base", "main", "--branch", "feature/x", "--yes")
	wantCode(t, r, 1)
	wantOut(t, r, "TAKSHA_ENV=dev")

	r = e.takWith("", []string{"TAKSHA_ENV=dev"}, "change", "start", "--repo", repo, "--base", "main", "--branch", "feature/x", "--yes")
	wantCode(t, r, 0)
	wantOut(t, r, "auto-approved")
	if !exists(e, "orders") {
		t.Fatal("--yes in dev should clone")
	}
}

// ---------- PR and merge gate ----------

func TestOpenPRPushesFeatureBranch(t *testing.T) {
	e := newEnv(t)
	repo := e.remote("orders")
	wantCode(t, e.tak("", "change", "start", "--repo", repo, "--base", "main", "--branch", "feature/greeting"), 3)
	wantCode(t, e.tak("", "approve"), 0)
	must(t, os.WriteFile(filepath.Join(e.root, "orders", "hello.txt"), []byte("hi\n"), 0o644))
	e.git("orders", "add", ".")
	e.git("orders", "commit", "-q", "-m", "greeting")

	r := e.tak("orders", "change", "pr", "--base", "main", "--title", "Friendlier greeting")
	wantCode(t, r, 3)
	wantOut(t, r, "== Gate: pr ==", "Open a pull request from feature/greeting into main")
	if strings.Contains(e.git("remotes/orders.git", "branch"), "feature/greeting") {
		t.Fatal("nothing may be pushed before the pr gate is approved")
	}
	r = e.tak("orders", "approve")
	wantCode(t, r, 0)
	if !strings.Contains(e.git("remotes/orders.git", "branch"), "feature/greeting") {
		t.Fatal("feature branch not pushed to the remote")
	}
	calls := e.ghCalls()
	if !strings.Contains(calls, "pr create --base main --head feature/greeting --title Friendlier greeting") {
		t.Fatalf("gh pr create not called: %s", calls)
	}
	if !strings.Contains(calls, "pr comment") || !strings.Contains(calls, "hello.txt") && !strings.Contains(calls, "1 file changed") {
		t.Fatalf("review comment not posted: %s", calls)
	}
}

func TestOpenPRRefusedOnProtectedBranch(t *testing.T) {
	e := newEnv(t)
	repo := e.remote("orders")
	e.git("", "clone", "-q", repo, "orders")
	r := e.tak("orders", "change", "pr", "--base", "main", "--title", "x")
	wantCode(t, r, 1)
	wantOut(t, r, "protected branch")
}

func TestMergeGate(t *testing.T) {
	e := newEnv(t)
	e.mkdir("svc")
	r := e.tak("svc", "change", "merge", "7")
	wantCode(t, r, 3)
	wantOut(t, r, "== Gate: merge ==", "Squash-merge PR 7")
	if strings.Contains(e.ghCalls(), "pr merge") {
		t.Fatal("must not merge before approval")
	}
	wantCode(t, e.tak("svc", "approve"), 0)
	if !strings.Contains(e.ghCalls(), "pr merge 7 --squash --delete-branch") {
		t.Fatalf("merge not run after approval: %s", e.ghCalls())
	}
}

func TestMergeMovesTheFolderToMain(t *testing.T) {
	e := newEnv(t)
	repo := e.remoteWith("calc", goService)
	e.git("", "clone", "-q", repo, "calc")
	e.git("calc", "switch", "-q", "-c", "feature/notes")
	must(t, os.WriteFile(filepath.Join(e.root, "calc", "NOTES.md"), []byte("notes"), 0o644))
	e.git("calc", "add", ".")
	e.git("calc", "commit", "-q", "-m", "Add notes")
	head := []string{"FAKE_GH_PR_HEAD=feature/notes"}
	wantCode(t, e.takWith("calc", head, "change", "merge", "7"), 3)
	r := e.takWith("calc", head, "approve")
	wantCode(t, r, 0)
	wantOut(t, r, "Merged PR 7.", "This folder is now on main", "Next: once the release workflow has built the image, `tak deploy`")
	if b := strings.TrimSpace(e.git("calc", "rev-parse", "--abbrev-ref", "HEAD")); b != "main" {
		t.Fatalf("folder should be on main after the merge, is on %q", b)
	}
}

func TestMergeRefusedWhenChecksFail(t *testing.T) {
	e := newEnv(t)
	e.mkdir("svc")
	r := e.takWith("svc", []string{"FAKE_GH_CHECKS_EXIT=1"}, "change", "merge", "7")
	wantCode(t, r, 1)
	wantOut(t, r, "checks are not green")
	if exists(e, "svc/.taksha/pending.json") {
		t.Fatal("no gate should be opened when checks fail")
	}
}

func TestApprovalCoversOnlyItsFolder(t *testing.T) {
	e := newEnv(t)
	e.mkdir("a")
	e.mkdir("b")
	wantCode(t, e.tak("a", "change", "merge", "7"), 3)
	r := e.tak("b", "approve")
	wantCode(t, r, 1)
	wantOut(t, r, "nothing is waiting")
}

// ---------- audit log ----------

func TestAuditLogRecordsEveryDecision(t *testing.T) {
	e := newEnv(t)
	e.mkdir("svc")
	wantCode(t, e.tak("svc", "change", "merge", "7"), 3)
	wantCode(t, e.tak("svc", "approve"), 0)
	wantCode(t, e.tak("svc", "change", "merge", "8"), 3)
	wantCode(t, e.tak("svc", "reject"), 0)

	b, err := os.ReadFile(filepath.Join(e.root, "svc", ".taksha", "log.jsonl"))
	must(t, err)
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	if len(lines) != 2 {
		t.Fatalf("want 2 decisions, got %d:\n%s", len(lines), b)
	}
	var first, second map[string]any
	must(t, json.Unmarshal([]byte(lines[0]), &first))
	must(t, json.Unmarshal([]byte(lines[1]), &second))
	if first["ref"] != "7" || first["approved"] != true || second["ref"] != "8" || second["approved"] != false {
		t.Fatalf("unexpected log:\n%s", b)
	}
	wantOut(t, e.tak("svc", "status"), "Last gate decisions")
}

// ---------- any-language repos ----------

var goService = map[string]string{
	"go.mod":       "module example.com/calc\n\ngo 1.22\n",
	"calc.go":      "package calc\n\nfunc Add(a, b int) int { return a + b }\n",
	"calc_test.go": "package calc\n\nimport \"testing\"\n\nfunc TestAdd(t *testing.T) {\n\tif Add(2, 2) != 4 {\n\t\tt.Fatal(\"2+2\")\n\t}\n}\n",
}

func cloneOnBranch(e *env, files map[string]string, branch string) {
	e.t.Helper()
	repo := e.remoteWith("calc", files)
	wantCode(e.t, e.tak("", "change", "start", "--repo", repo, "--base", "main", "--branch", branch), 3)
	wantCode(e.t, e.tak("", "approve"), 0)
}

func TestTakTestDetectsAndRunsGoTests(t *testing.T) {
	e := newEnv(t)
	cloneOnBranch(e, goService, "feature/x")
	r := e.tak("calc", "test")
	wantCode(t, r, 0)
	wantOut(t, r, "Detected a go project", "Tests passed")
	wantOut(t, e.tak("calc", "status"), "Project: go (tests: go test -cover ./...)")
}

func TestTakTestUnknownProject(t *testing.T) {
	e := newEnv(t)
	e.mkdir("empty")
	r := e.tak("empty", "test")
	wantCode(t, r, 1)
	wantOut(t, r, "no known build tool")
}

func TestPRRefusedWhenTestsFail(t *testing.T) {
	e := newEnv(t)
	cloneOnBranch(e, goService, "feature/break")
	must(t, os.WriteFile(filepath.Join(e.root, "calc", "calc.go"), []byte("package calc\n\nfunc Add(a, b int) int { return a - b }\n"), 0o644))
	e.git("calc", "commit", "-q", "-am", "oops")

	r := e.tak("calc", "change", "pr", "--base", "main", "--title", "Broken")
	wantCode(t, r, 1)
	wantOut(t, r, "tests failed")
	if strings.Contains(e.git("remotes/calc.git", "branch"), "feature/break") {
		t.Fatal("a branch with failing tests must not be pushed")
	}
	if strings.Contains(e.ghCalls(), "pr create") {
		t.Fatal("no PR may be opened when tests fail")
	}

	r = e.tak("calc", "change", "pr", "--base", "main", "--title", "Broken", "--skip-tests")
	wantCode(t, r, 3)
	wantOut(t, r, "Skipping tests", "Tests: skipped")
}

func TestPRRunsTestsThenOpens(t *testing.T) {
	e := newEnv(t)
	cloneOnBranch(e, goService, "feature/ok")
	must(t, os.WriteFile(filepath.Join(e.root, "calc", "NOTES.md"), []byte("notes\n"), 0o644))
	e.git("calc", "add", ".")
	e.git("calc", "commit", "-q", "-m", "notes")
	r := e.tak("calc", "change", "pr", "--base", "main", "--title", "Notes")
	wantCode(t, r, 3)
	wantOut(t, r, "Tests passed. Coverage:", "Tests: passed (go test -cover ./...)", "Coverage: ")
	wantCode(t, e.tak("calc", "approve"), 0)
	calls := e.ghCalls()
	if !strings.Contains(calls, "pr create --base main --head feature/ok --title Notes") || !strings.Contains(calls, "Coverage:") {
		t.Fatalf("PR or review with coverage missing: %s", calls)
	}
}

func TestDoctorReadyInConfiguredRepo(t *testing.T) {
	e := newEnv(t)
	cloneOnBranch(e, goService, "feature/doc")
	e.git("calc", "config", "user.name", "e2e")
	e.git("calc", "config", "user.email", "e2e@example.com")
	must(t, os.WriteFile(filepath.Join(e.root, "calc", ".gitignore"), []byte(".taksha/\n"), 0o644))
	r := e.tak("calc", "doctor")
	wantCode(t, r, 0)
	wantOut(t, r, "ok    git:", "ok    gh sign-in", "ok    build tool (go)", "ok    .taksha ignored by git", "Ready.")
}

func TestDoctorExplainsWhatIsMissing(t *testing.T) {
	e := newEnv(t)
	cloneOnBranch(e, goService, "feature/doc")
	r := e.tak("calc", "doctor")
	wantCode(t, r, 1)
	wantOut(t, r, "FAIL  git identity", "FAIL  .taksha ignored by git", "add `.taksha/` to .gitignore", "required check(s) failed")
	if strings.Contains(r.out, "FAIL  gh") {
		t.Fatalf("gh is on PATH (fake) and signed in:\n%s", r.out)
	}
}

// takIn runs tak with the given text on stdin, as if a person typed it.
func (e *env) takIn(dir, input string, args ...string) result {
	e.t.Helper()
	return e.runIn(dir, nil, input, args...)
}

// runIn is takIn with extra environment variables.
func (e *env) runIn(dir string, extra []string, input string, args ...string) result {
	e.t.Helper()
	name := takBin
	if len(args) > 0 && args[0] == "script" {
		name, args = "script", args[1:]
	}
	cmd := exec.Command(name, args...)
	cmd.Dir = filepath.Join(e.root, dir)
	cmd.Env = append(append([]string{}, e.vars...), extra...)
	cmd.Stdin = strings.NewReader(input)
	var buf bytes.Buffer
	cmd.Stdout, cmd.Stderr = &buf, &buf
	err := cmd.Run()
	code := 0
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		code = ee.ExitCode()
	} else if err != nil {
		e.t.Fatalf("running tak: %v", err)
	}
	return result{buf.String(), code}
}

func TestStartNewServiceAsksThenScaffolds(t *testing.T) {
	e := newEnv(t)
	// new, name, default group, port 9090, default branch, no GitHub owner, go ahead
	r := e.takIn("", "1\n\nbilling-api\n\n9090\n\n\n\n", "start")
	wantCode(t, r, 0)
	wantOut(t, r, "what are we working on?", "sign in first with `gh auth login`", "Here is what tak will do:",
		"Command: tak new billing-api --group com.example --port 9090 --branch feature/scaffold-billing-api", "Created billing-api")
	if !exists(e, "billing-api/pom.xml") {
		t.Fatal("service was not scaffolded")
	}
}

func TestStartExistingServiceStopsAtGateThenApproves(t *testing.T) {
	e := newEnv(t)
	repo := e.remote("orders")
	// existing, repo, default base, description, ticket, accept suggested branch, go ahead
	r := e.takIn("", "2\n"+repo+"\n\nPAY-42\nAdd retry\n\n\ny\n", "start")
	wantCode(t, r, 3)
	wantOut(t, r, "New branch name (suggested, Enter to accept) [feature/pay-42-add-retry]", "== Gate: branch ==")
	if exists(e, "orders") {
		t.Fatal("nothing may be cloned before approval")
	}
	r = e.tak("", "approve")
	wantCode(t, r, 3)
	wantOut(t, r, "== Gate: code ==", "Prompt: PAY-42: Add retry")
	r = e.tak("", "approve")
	wantCode(t, r, 0)
	wantOut(t, r, "Committed the agent's work")
	if got := e.git("orders", "rev-parse", "--abbrev-ref", "HEAD"); got != "feature/pay-42-add-retry" {
		t.Fatalf("branch = %q", got)
	}
}

func TestStartContinuesARunThatFailed(t *testing.T) {
	e := newEnv(t)
	must(t, os.WriteFile(filepath.Join(e.root, "billing-api"), []byte("in the way"), 0o644))
	r := e.takIn("", "1\n\nbilling-api\n\n9090\n\n\n\n", "start")
	wantCode(t, r, 1)
	wantOut(t, r, "did not finish", "run `tak` again here to continue")
	must(t, os.Remove(filepath.Join(e.root, "billing-api")))

	// No questions again: continue, then go ahead.
	r = e.takIn("", "\n\n", "start")
	wantCode(t, r, 0)
	wantOut(t, r, "this did not finish", "tak new billing-api --group com.example --port 9090", "Continue where you left off?", "Created billing-api")
	if strings.Contains(r.out, "what are we working on?") {
		t.Fatalf("must not ask again:\n%s", r.out)
	}
	// Finished: the next run starts fresh.
	r = e.takIn("", "1\n\nbilling-api-2\n\n\n\n\nn\n", "start")
	wantOut(t, r, "what are we working on?")
	if strings.Contains(r.out, "left off") {
		t.Fatal("a finished run must not be offered again")
	}
}

func TestStartRemembersEachAnswer(t *testing.T) {
	e := newEnv(t)
	// new, no prompt, name, then the window closes (input ends) at the group question.
	r := e.takIn("", "1\n\nbilling-api\n", "start")
	wantCode(t, r, 1)
	wantOut(t, r, "Your answers so far are saved")

	// Continue: the three answers are reused, only the rest is asked.
	r = e.takIn("", "y\n\n9090\n\n\n\n", "start")
	wantCode(t, r, 0)
	wantOut(t, r, "you stopped part-way", "Service name", "billing-api",
		"Choose 1 or 2, or describe what you want: 1 (saved)", "billing-api (saved)", "HTTP port [8080]",
		"Command: tak new billing-api --group com.example --port 9090", "Created billing-api")
	if strings.Contains(r.out, "what are we working on?") {
		t.Fatalf("the first question must not be asked again:\n%s", r.out)
	}
}

func TestStartContinueCanChangeAnswers(t *testing.T) {
	e := newEnv(t)
	r := e.takIn("", "1\n\nbilling-api\n", "start")
	wantCode(t, r, 1)
	// e = change answers: every question again, last answer as the default; rename the service.
	r = e.takIn("", "e\n\n\nledger-api\n\n\n\n\n\n", "start")
	wantCode(t, r, 0)
	wantOut(t, r, "Choose 1 or 2, or describe what you want [1]", "[billing-api]", "Created ledger-api")
}

func TestNewSuggestsThePublishCommandForYourAccount(t *testing.T) {
	e := newEnv(t)
	r := e.takWith("", []string{"FAKE_GH_LOGIN=satya"}, "new", "orders-api")
	wantCode(t, r, 0)
	wantOut(t, r, "To publish it and open a PR into main, run: tak new orders-api --github satya")
	r = e.tak("", "new", "billing-api", "--local")
	wantOut(t, r, "tak new billing-api --github <owner>")
}

func TestStartDefaultsOwnerToYourGitHubAccount(t *testing.T) {
	e := newEnv(t)
	e.vars = append(e.vars, "FAKE_GH_LOGIN=satya")
	// new, no prompt, name, group, port, branch, owner (Enter = satya), go ahead
	r := e.takIn("", "1\n\nbilling-api\n\n\n\n\n\n", "start")
	wantCode(t, r, 3) // stops at the repo gate
	wantOut(t, r, "Signed in to GitHub as satya", "(Enter for your account, - to keep it local) [satya]", "github.com/satya/billing-api", "== Gate: repo ==")
	// "-" keeps it local, and it is not offered again.
	e2 := newEnv(t)
	e2.vars = append(e2.vars, "FAKE_GH_LOGIN=satya")
	r = e2.takIn("", "1\n\nledger-api\n\n\n\n-\n\n", "start")
	wantCode(t, r, 0)
	wantOut(t, r, "--local", "stays on this computer", "Created ledger-api")
	if strings.Contains(r.out, "Gate: repo") {
		t.Fatal("keeping it local must not ask to publish")
	}
}

func TestStartSayNoChangesNothing(t *testing.T) {
	e := newEnv(t)
	r := e.takIn("", "1\n\nbilling-api\n\n\n\n\nn\n", "start")
	wantCode(t, r, 0)
	wantOut(t, r, "Stopped. Nothing was changed.")
	if exists(e, "billing-api") {
		t.Fatal("answering n must not create anything")
	}
}

func TestStartRefusesProtectedBranch(t *testing.T) {
	e := newEnv(t)
	repo := e.remote("orders")
	r := e.takIn("", "2\n"+repo+"\n\n\n\nmain\n", "start")
	wantCode(t, r, 1)
	wantOut(t, r, "protected branch")
}

func TestPlainTakWithoutTerminalPrintsHelp(t *testing.T) {
	e := newEnv(t)
	r := e.takIn("", "")
	wantCode(t, r, 0)
	wantOut(t, r, "Usage:")
}

func TestNewRefusesMainAsFeatureBranch(t *testing.T) {
	e := newEnv(t)
	r := e.tak("", "new", "orders-api", "--branch", "main")
	wantCode(t, r, 1)
	wantOut(t, r, "protected branch")
	if exists(e, "orders-api") {
		t.Fatal("nothing may be created")
	}
}

// TestStartInTerminalAsksAtEachGate runs tak under a real pseudo-terminal
// (via util-linux `script`), so gates ask yes/no inline instead of waiting
// for `tak approve`.
func TestStartInTerminalAsksAtEachGate(t *testing.T) {
	e := newEnv(t)
	if runtime.GOOS != "linux" {
		t.Skip("uses util-linux script for a pseudo-terminal")
	}
	if _, err := exec.LookPath("script"); err != nil {
		t.Skip("script not installed")
	}
	repo := e.remote("orders")
	// existing, repo, base, prompt, ticket, branch, go ahead, then y at the branch, code and pr gates
	input := "2\n" + repo + "\n\n\nAdd retry\n\n\ny\ny\ny\npr\ny\n"
	r := e.takIn("", input, "script", "-qec", takBin+" start", "/dev/null")
	wantOut(t, r, "== Gate: branch ==", "== Gate: code ==", "Committed the agent's work", "== Gate: pr ==", "Posted Taksha's review")
	if !strings.Contains(e.ghCalls(), "pr create --base main --head feature/add-retry --title Add retry") {
		t.Fatalf("PR not opened from the prompt: %s\n%s", e.ghCalls(), r.out)
	}
	if strings.Contains(e.ghCalls(), "pr merge") {
		t.Fatal("merge must stay manual")
	}
	if got := e.git("orders", "rev-parse", "--abbrev-ref", "HEAD"); got != "feature/add-retry" {
		t.Fatalf("branch = %q\n%s", got, r.out)
	}
	if exists(e, ".taksha/pending.json") || exists(e, "orders/.taksha/pending.json") {
		t.Fatal("a terminal approval must not leave a pending request")
	}
	log, _ := os.ReadFile(filepath.Join(e.root, ".taksha", "log.jsonl"))
	if !strings.Contains(string(log), "(terminal)") {
		t.Fatalf("terminal approval not audited: %s", log)
	}
}

func (e *env) agentRuns() int {
	b, _ := os.ReadFile(filepath.Join(e.root, "agent.log"))
	return strings.Count(string(b), "Rules:")
}

func TestNewWithPromptStopsAtCodeGateThenAgentCodes(t *testing.T) {
	e := newEnv(t)
	r := e.tak("", "new", "orders-api", "--prompt", "An orders API with create and list endpoints", "--skip-tests")
	wantCode(t, r, 3)
	wantOut(t, r, "== Gate: code ==", "Let fake-agent write code", "Prompt: An orders API")
	if e.agentRuns() != 0 {
		t.Fatal("the agent must not run before approval")
	}
	r = e.tak("", "approve")
	wantCode(t, r, 0)
	wantOut(t, r, "Committed the agent's work on feature/scaffold-orders-api")
	if e.agentRuns() != 1 || !exists(e, "orders-api/AGENT_NOTES.md") {
		t.Fatalf("agent did not run once: %d", e.agentRuns())
	}
	log := e.git("orders-api", "log", "-1", "--format=%B")
	if !strings.Contains(log, "Taksha-Prompt: ") || !strings.Contains(log, "An orders API") {
		t.Fatalf("commit lacks the prompt trailer: %s", log)
	}
	if files := e.git("orders-api", "ls-tree", "-r", "--name-only", "main"); files != "" {
		t.Fatalf("main must stay empty: %s", files)
	}
	b, _ := os.ReadFile(filepath.Join(e.root, "agent.log"))
	if !strings.Contains(string(b), "Do not run git commit, git push, gh") {
		t.Fatalf("agent did not get the rules: %s", b)
	}
}

func TestNewWithPromptAndGithubRunsAgentOnce(t *testing.T) {
	e := newEnv(t)
	wantCode(t, e.tak("", "new", "orders-api", "--prompt", "Orders API", "--github", "acme", "--skip-tests"), 3) // code gate
	r := e.tak("", "approve")
	wantCode(t, r, 3) // repo gate
	wantOut(t, r, "== Gate: repo ==")
	r = e.tak("", "approve")
	wantCode(t, r, 3) // pr gate
	wantOut(t, r, "The code for this prompt is already on", "== Gate: pr ==")
	wantCode(t, e.tak("", "approve"), 0)
	if e.agentRuns() != 1 {
		t.Fatalf("agent must run exactly once, ran %d times", e.agentRuns())
	}
	if !strings.Contains(e.ghCalls(), "pr create --base main --head feature/scaffold-orders-api") {
		t.Fatalf("no PR: %s", e.ghCalls())
	}
}

func TestChangeStartWithPromptCodesAndTests(t *testing.T) {
	e := newEnv(t)
	repo := e.remoteWith("calc", goService)
	args := []string{"change", "start", "--repo", repo, "--base", "main", "--branch", "feature/notes", "--prompt", "Add release notes"}
	wantCode(t, e.tak("", args...), 3) // branch gate
	r := e.tak("", "approve")
	wantCode(t, r, 3) // code gate
	wantOut(t, r, "== Gate: code ==")
	r = e.tak("", "approve")
	wantCode(t, r, 0)
	wantOut(t, r, "Committed the agent's work on feature/notes", "Tests passed", "Your change is ready on feature/notes", "tak change pr")
	if !exists(e, "calc/AGENT_NOTES.md") || e.agentRuns() != 1 {
		t.Fatal("agent did not make the change")
	}
}

func TestPromptAgentMissingOrIdle(t *testing.T) {
	e := newEnv(t)
	r := e.takWith("", []string{"TAKSHA_AGENT=no-such-agent"}, "new", "a-api", "--prompt", "x", "--skip-tests")
	wantCode(t, r, 1)
	wantOut(t, r, "no-such-agent")

	wantCode(t, e.tak("", "new", "b-api", "--prompt", "do nothing", "--skip-tests"), 3)
	r = e.takWith("", []string{"FAKE_AGENT_NOOP=1"}, "approve")
	wantCode(t, r, 1)
	wantOut(t, r, "made no changes")
}

// ---------- names from the prompt ----------

func TestNewNamesServiceFromPrompt(t *testing.T) {
	e := newEnv(t)
	r := e.tak("", "new", "--prompt", "Build an employee service that stores leave requests", "--skip-tests")
	wantCode(t, r, 3)
	wantOut(t, r, "Service name from your prompt: employee-service", "== Gate: code ==")
	r = e.tak("", "approve")
	wantCode(t, r, 0)
	wantOut(t, r, "Committed the agent's work on feature/scaffold-employee-service")
	if !exists(e, "employee-service/pom.xml") {
		t.Fatal("service was not created under the suggested name")
	}
}

func TestNewWithoutNameOrPromptIsRefused(t *testing.T) {
	e := newEnv(t)
	r := e.tak("", "new")
	wantCode(t, r, 1)
	wantOut(t, r, "usage: tak new <name>")
}

func TestStartNewSuggestsNameFromPrompt(t *testing.T) {
	e := newEnv(t)
	// new, prompt, accept suggested name, group, port, branch, no owner, go ahead
	r := e.takIn("", "1\nCreate a REST API for customer orders\n\n\n\n\n\n\n\n", "start")
	wantCode(t, r, 3) // stops at the code gate
	wantOut(t, r, "Service name (suggested from your prompt, Enter to accept) [customer-orders-api]",
		"Feature branch for the first code [feature/scaffold-customer-orders-api]",
		"Command: tak new customer-orders-api")
}

func TestStartExistingSuggestsShortBranchFromLongPrompt(t *testing.T) {
	e := newEnv(t)
	repo := e.remote("orders")
	r := e.takIn("", "2\n"+repo+"\n\n\nAdd an endpoint that returns the list of employees in a department with paging\n\n\ny\n", "start")
	wantCode(t, r, 3)
	wantOut(t, r, "[feature/add-endpoint-returns-list-employees]", "== Gate: branch ==")
}

func TestChangeStartBranchFromTicketAlone(t *testing.T) {
	e := newEnv(t)
	repo := e.remote("orders")
	r := e.tak("", "change", "start", "--repo", repo, "--base", "main", "--ticket", "EMP-7")
	wantCode(t, r, 3)
	wantOut(t, r, "Suggested branch: feature/emp-7", "== Gate: branch ==")
}

// ---------- choosing the AI agent ----------

func TestAgentFlagRunsPresetAgent(t *testing.T) {
	e := newEnv(t)
	// A fake GitHub Copilot CLI on PATH, recording how it is called.
	must(t, os.WriteFile(filepath.Join(e.root, "bin", "copilot"), []byte(fakeAgent), 0o755))
	r := e.tak("", "new", "orders-api", "--prompt", "Orders API", "--agent", "copilot", "--skip-tests")
	wantCode(t, r, 3)
	wantOut(t, r, "Let copilot write code")
	wantCode(t, e.tak("", "approve"), 0)
	b, _ := os.ReadFile(filepath.Join(e.root, "agent.log"))
	if !strings.HasPrefix(string(b), "--allow-all-tools --deny-tool shell(git) --deny-tool shell(gh) -p ") || !strings.Contains(string(b), "Orders API") {
		t.Fatalf("copilot was not called with its preset flags: %s", b)
	}
}

func TestAgentFlagMissingAgentExplainsInstall(t *testing.T) {
	e := newEnv(t)
	if _, err := exec.LookPath("codex"); err == nil {
		t.Skip("codex is installed on this machine")
	}
	r := e.tak("", "new", "orders-api", "--prompt", "Orders API", "--agent", "codex")
	wantCode(t, r, 1)
	wantOut(t, r, "Codex CLI (OpenAI, ChatGPT) is not installed", "npm install -g @openai/codex", "gemini", "copilot")
	if exists(e, "orders-api") {
		t.Fatal("nothing may be created when the agent is missing")
	}
}

func TestStartLetsYouPickTheAgent(t *testing.T) {
	e := newEnv(t)
	must(t, os.WriteFile(filepath.Join(e.root, "bin", "copilot"), []byte(fakeAgent), 0o755))
	// new, prompt, agent 4 (copilot), name, group, port, branch, owner, go ahead
	r := e.takIn("", "1\nOrders API\n4\norders-api\n\n\n\n\n\n", "start")
	wantCode(t, r, 3)
	wantOut(t, r, "Which AI coding agent should write the code?", "4) copilot  GitHub Copilot CLI (installed)",
		"5) fake-agent (from TAKSHA_AGENT)", "--agent copilot", "Let copilot write code")
}

// ---------- deploy ----------

const fakeTerraform = `#!/bin/sh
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
`

const fakeAWS = `#!/bin/sh
echo "$*" >> "$FAKE_AWS_LOG"
case "$1 $2" in
  "sts get-caller-identity") [ -n "$FAKE_AWS_SIGNED_OUT" ] && exit 255; echo 123456789012 ;;
  "ecs list-tasks") echo arn:aws:ecs:us-east-1:123456789012:task/calc/abc ;;
  "ecs describe-tasks") echo eni-0abc ;;
  "ec2 describe-network-interfaces") echo 127.0.0.1 ;;
esac
`

const fakeAz = `#!/bin/sh
echo "$*" >> "$FAKE_AZ_LOG"
case "$1 $2" in
  "account show") [ -n "$FAKE_AZ_SIGNED_OUT" ] && exit 1; echo 00000000-1111-2222-3333-444444444444 ;;
esac
`

const fakeGcloud = `#!/bin/sh
echo "$*" >> "$FAKE_GCLOUD_LOG"
case "$*" in
  "config get-value project") echo "${FAKE_GCP_PROJECT-my-proj}" ;;
  "auth application-default print-access-token") [ -n "$FAKE_GCP_NO_ADC" ] && exit 1; echo ya29.token ;;
esac
`

// cloud adds fake terraform, aws, az and gcloud CLIs and an app answering on a local port.
func (e *env) cloud() (port string) {
	e.t.Helper()
	bin := filepath.Join(e.root, "bin")
	must(e.t, os.WriteFile(filepath.Join(bin, "terraform"), []byte(fakeTerraform), 0o755))
	must(e.t, os.WriteFile(filepath.Join(bin, "aws"), []byte(fakeAWS), 0o755))
	must(e.t, os.WriteFile(filepath.Join(bin, "az"), []byte(fakeAz), 0o755))
	must(e.t, os.WriteFile(filepath.Join(bin, "gcloud"), []byte(fakeGcloud), 0o755))
	app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		w.Write([]byte("ok"))
	}))
	e.t.Cleanup(app.Close)
	port = app.URL[strings.LastIndex(app.URL, ":")+1:]
	e.vars = append(e.vars, "FAKE_TF_LOG="+filepath.Join(e.root, "tf.log"), "FAKE_AWS_LOG="+filepath.Join(e.root, "aws.log"),
		"FAKE_AZ_LOG="+filepath.Join(e.root, "az.log"), "FAKE_GCLOUD_LOG="+filepath.Join(e.root, "gcloud.log"),
		"FAKE_APP_PORT="+port, "TAKSHA_DEPLOY_WAIT=2")
	return port
}

func (e *env) log(name string) string {
	b, _ := os.ReadFile(filepath.Join(e.root, name))
	return string(b)
}

func TestDeployStopsAtApplyGateThenAppliesTheApprovedPlan(t *testing.T) {
	e := newEnv(t)
	port := e.cloud()
	cloneOnBranch(e, goService, "feature/x")
	r := e.tak("calc", "deploy", "--image", "ghcr.io/acme/calc:latest", "--port", port)
	wantCode(t, r, 3)
	wantOut(t, r, "Wrote Terraform to deploy/aws/. Commit it on feature/x and open a PR", "== Gate: apply ==", "Deploy calc to AWS (us-east-1): 2 to add",
		"AWS account 123456789012", "about $13 a month", "+ aws_ecs_service.app", "tak destroy")
	if strings.Contains(e.log("tf.log"), "apply") {
		t.Fatal("nothing may be applied before approval")
	}
	if !exists(e, "calc/deploy/aws/main.tf") || !exists(e, "calc/deploy/aws/.gitignore") {
		t.Fatal("Terraform was not written")
	}
	r = e.tak("calc", "approve")
	wantCode(t, r, 0)
	wantOut(t, r, "Applying the plan you approved", "Deployed calc", "Live: http://127.0.0.1:"+port+"/ answered 200")
	tf := e.log("tf.log")
	if strings.Count("\n"+tf, "\nplan ") != 1 || strings.Count("\n"+tf, "\napply ") != 1 {
		t.Fatalf("must apply exactly the approved plan, without planning again:\n%s", tf)
	}
	if !strings.Contains(tf, "-var service=calc") || !strings.Contains(tf, "-var image=ghcr.io/acme/calc:latest") {
		t.Fatalf("vars not passed:\n%s", tf)
	}
	// A second deploy with nothing to change goes straight to the live check.
	r = e.tak("calc", "deploy", "--image", "ghcr.io/acme/calc:latest", "--port", port)
	wantCode(t, r, 0)
	wantOut(t, r, "Nothing to change", "Live:")
}

func TestDeployOnMainSaysToBranchFirst(t *testing.T) {
	e := newEnv(t)
	port := e.cloud()
	repo := e.remoteWith("calc", goService)
	e.git("", "clone", "-q", repo, "calc")
	r := e.tak("calc", "deploy", "--image", "ghcr.io/acme/calc:latest", "--port", port)
	wantCode(t, r, 3)
	wantOut(t, r, "`git switch -c feature/deploy-aws`, commit it, then `tak change pr`")
}

func TestDeployNeedsSignedInAWS(t *testing.T) {
	e := newEnv(t)
	e.cloud()
	e.vars = append(e.vars, "FAKE_AWS_SIGNED_OUT=1")
	cloneOnBranch(e, goService, "feature/x")
	r := e.tak("calc", "deploy", "--image", "x")
	wantCode(t, r, 1)
	wantOut(t, r, "not signed in", "aws configure")
	if exists(e, "calc/deploy") {
		t.Fatal("nothing may be written when AWS is not ready")
	}
}

func TestDeployWithoutGitHubRemoteAsksForImage(t *testing.T) {
	e := newEnv(t)
	e.cloud()
	cloneOnBranch(e, goService, "feature/x")
	r := e.tak("calc", "deploy")
	wantCode(t, r, 1)
	wantOut(t, r, "pass --image")
}

func TestDeployToGCPUsesTheProjectAndChecksTheURL(t *testing.T) {
	e := newEnv(t)
	port := e.cloud()
	cloneOnBranch(e, goService, "feature/x")
	r := e.tak("calc", "deploy", "--cloud", "gcp", "--image", "ghcr.io/acme/calc:latest", "--port", port, "--budget-email", "a@b.c")
	wantCode(t, r, 3)
	wantOut(t, r, "Wrote Terraform to deploy/gcp/", "--budget-email is for AWS only", "Deploy calc to GCP (us-central1): 2 to add",
		"GCP project my-proj, region us-central1, on Cloud Run", "scales to zero")
	tf := e.log("tf.log")
	if !strings.Contains(tf, "-var project=my-proj") || !strings.Contains(tf, "-var region=us-central1") || strings.Contains(tf, "budget_email") {
		t.Fatalf("vars:\n%s", tf)
	}
	if !exists(e, "calc/deploy/gcp/main.tf") {
		t.Fatal("GCP Terraform was not written")
	}
	r = e.tak("calc", "approve")
	wantCode(t, r, 0)
	wantOut(t, r, "Deployed calc", "Live: http://127.0.0.1:"+port+"/ answered 200", "tak destroy --cloud gcp")
	if e.log("aws.log") != "" {
		t.Fatalf("GCP deploy must not call aws: %s", e.log("aws.log"))
	}
}

func TestDeployToGCPNeedsProjectAndApplicationDefaultLogin(t *testing.T) {
	e := newEnv(t)
	e.cloud()
	cloneOnBranch(e, goService, "feature/x")
	e.vars = append(e.vars, "FAKE_GCP_PROJECT=")
	r := e.tak("calc", "deploy", "--cloud", "gcp", "--image", "x")
	wantCode(t, r, 1)
	wantOut(t, r, "no GCP project is set", "gcloud config set project")
	e.vars = append(e.vars, "FAKE_GCP_PROJECT=p", "FAKE_GCP_NO_ADC=1")
	r = e.tak("calc", "deploy", "--cloud", "gcp", "--image", "x")
	wantCode(t, r, 1)
	wantOut(t, r, "gcloud auth application-default login")
	if exists(e, "calc/deploy") {
		t.Fatal("nothing may be written when GCP is not ready")
	}
}

func TestDeployToAzureThenDestroy(t *testing.T) {
	e := newEnv(t)
	port := e.cloud()
	cloneOnBranch(e, goService, "feature/x")
	e.vars = append(e.vars, "FAKE_AZ_SIGNED_OUT=1")
	r := e.tak("calc", "deploy", "--cloud", "azure", "--image", "x")
	wantCode(t, r, 1)
	wantOut(t, r, "not signed in", "az login")
	e.vars = append(e.vars, "FAKE_AZ_SIGNED_OUT=")

	r = e.tak("calc", "deploy", "--cloud", "Azure", "--image", "img", "--port", port, "--region", "westeurope")
	wantCode(t, r, 3)
	wantOut(t, r, "Deploy calc to Azure (westeurope)", "Azure subscription 00000000-1111", "Container Apps")
	wantCode(t, e.tak("calc", "approve"), 0)
	if !strings.Contains(e.log("tf.log"), "-var subscription_id=00000000-1111-2222-3333-444444444444") {
		t.Fatalf("subscription not passed:\n%s", e.log("tf.log"))
	}

	r = e.tak("calc", "destroy", "--cloud", "azure")
	wantCode(t, r, 3)
	wantOut(t, r, "Destroy calc on Azure")
	r = e.takIn("calc", "calc\n", "approve")
	wantCode(t, r, 0)
	wantOut(t, r, "Destroyed calc", "on Azure")
	if exists(e, "calc/deploy/azure/terraform.tfstate") {
		t.Fatal("state should be gone")
	}
}

func TestDeployRejectsUnknownCloud(t *testing.T) {
	e := newEnv(t)
	e.cloud()
	cloneOnBranch(e, goService, "feature/x")
	r := e.tak("calc", "deploy", "--cloud", "oracle", "--image", "x")
	wantCode(t, r, 1)
	wantOut(t, r, "choose one of aws, azure, gcp")
}

func TestDestroyNeedsTheServiceNameTyped(t *testing.T) {
	e := newEnv(t)
	port := e.cloud()
	cloneOnBranch(e, goService, "feature/x")
	wantOut(t, e.tak("calc", "destroy"), "Nothing deployed")
	wantCode(t, e.tak("calc", "deploy", "--image", "img", "--port", port), 3)
	wantCode(t, e.tak("calc", "approve"), 0)

	r := e.tak("calc", "destroy")
	wantCode(t, r, 3)
	wantOut(t, r, "== Gate: destroy ==", "Destroy calc on AWS (us-east-1): 2 resource(s)", "- aws_ecs_cluster.this")
	r = e.takIn("calc", "oops\n", "approve")
	wantCode(t, r, 1)
	if !exists(e, "calc/deploy/aws/terraform.tfstate") {
		t.Fatal("a wrong name must not destroy anything")
	}
	r = e.takIn("calc", "calc\n", "approve")
	wantCode(t, r, 0)
	wantOut(t, r, "Destroyed calc")
	if exists(e, "calc/deploy/aws/terraform.tfstate") {
		t.Fatal("state should be gone")
	}
}

// ---------- pipeline ----------

func TestPipelineOnMainMovesToFeatureBranchAfterGate(t *testing.T) {
	e := newEnv(t)
	files := map[string]string{"Dockerfile": "FROM scratch\n", ".gitignore": ".taksha/\n"}
	for k, v := range goService {
		files[k] = v
	}
	repo := e.remoteWith("calc", files)
	e.git("", "clone", "-q", repo, "calc")
	r := e.tak("calc", "pipeline")
	wantCode(t, r, 3)
	wantOut(t, r, "Detected a go project", "add   .github/workflows/taksha-ci.yml", "add   .github/workflows/taksha-release.yml",
		"== Gate: pipeline ==", "git switch -c feature/taksha-pipeline")
	if exists(e, "calc/.github/workflows/taksha-ci.yml") {
		t.Fatal("nothing may be written before approval")
	}
	r = e.tak("calc", "approve")
	wantCode(t, r, 0)
	wantOut(t, r, "Committed the pipeline on feature/taksha-pipeline", "tak change pr --base main")
	if got := e.git("calc", "rev-parse", "--abbrev-ref", "HEAD"); got != "feature/taksha-pipeline" {
		t.Fatalf("branch = %q", got)
	}
	if files := e.git("calc", "ls-tree", "-r", "--name-only", "main"); strings.Contains(files, "taksha-") {
		t.Fatalf("main must not get the workflows: %s", files)
	}
	committed := e.git("calc", "show", "--name-only", "--format=", "HEAD")
	for _, f := range []string{"taksha-ci.yml", "taksha-security.yml", "taksha-release.yml"} {
		if !strings.Contains(committed, f) {
			t.Fatalf("%s not committed: %s", f, committed)
		}
	}
	if strings.Contains(committed, ".taksha") {
		t.Fatalf("approval files must never be committed: %s", committed)
	}
	// Running again finds nothing to add.
	wantOut(t, e.tak("calc", "pipeline"), "Nothing to add")
}

func TestPipelineSkipsWhatTheRepoAlreadyHas(t *testing.T) {
	e := newEnv(t)
	files := map[string]string{".github/workflows/ci.yml": "jobs:\n  t:\n    steps:\n      - run: go test ./...\n"}
	for k, v := range goService {
		files[k] = v
	}
	cloneOnBranch(e, files, "feature/ci")
	r := e.tak("calc", "pipeline", "--only", "ci,release")
	wantCode(t, r, 0)
	wantOut(t, r, "skip  .github/workflows/taksha-ci.yml: .github/workflows/ci.yml already does this", "no Dockerfile", "Nothing to add")
}

func TestPipelineRejectedChangesNothing(t *testing.T) {
	e := newEnv(t)
	cloneOnBranch(e, goService, "feature/ci")
	wantCode(t, e.tak("calc", "pipeline"), 3)
	wantCode(t, e.tak("calc", "reject"), 0)
	if exists(e, "calc/.github/workflows/taksha-ci.yml") {
		t.Fatal("reject must not write anything")
	}
}

func TestPipelineStatusShowsFailureLog(t *testing.T) {
	e := newEnv(t)
	cloneOnBranch(e, goService, "feature/ci")
	runs := `[{"databaseId":7,"workflowName":"taksha-ci","status":"completed","conclusion":"failure","url":"https://github.com/acme/calc/actions/runs/7","headBranch":"feature/ci","event":"pull_request"},` +
		`{"databaseId":6,"workflowName":"taksha-ci","status":"completed","conclusion":"success","url":"u6","headBranch":"feature/ci","event":"push"},` +
		`{"databaseId":5,"workflowName":"taksha-release","status":"in_progress","conclusion":"","url":"u5","headBranch":"feature/ci","event":"push"}]`
	e.vars = append(e.vars, "FAKE_GH_RUNS="+runs)
	r := e.tak("calc", "pipeline", "status")
	wantCode(t, r, 1)
	wantOut(t, r, "Latest runs on feature/ci:", "FAIL taksha-ci", "...  taksha-release", "taksha-ci failed", "--- FAIL: TestAdd", "Hint: a test failed")
	if strings.Contains(r.out, "u6") {
		t.Fatalf("only the latest run of each workflow is shown:\n%s", r.out)
	}
	if !strings.Contains(e.ghCalls(), "run list --branch feature/ci") {
		t.Fatalf("gh calls: %s", e.ghCalls())
	}
}

// ---------- serve ----------

func TestServeOnlyForAPersonOnThisComputer(t *testing.T) {
	e := newEnv(t)
	r := e.tak("", "serve", "--addr", "0.0.0.0:7777")
	wantCode(t, r, 1)
	wantOut(t, r, "this computer only")
	r = e.tak("", "serve", "--no-open")
	wantCode(t, r, 1)
	wantOut(t, r, "in your own terminal")
}

// localRepo makes a git repository at dir (relative to the sandbox root)
// with files committed on branch, and no remote.
func (e *env) localRepo(dir, branch string, files map[string]string) {
	e.t.Helper()
	e.mkdir(dir)
	e.git(dir, "init", "-q", "-b", branch)
	for f, body := range files {
		must(e.t, os.MkdirAll(filepath.Dir(filepath.Join(e.root, dir, f)), 0o755))
		must(e.t, os.WriteFile(filepath.Join(e.root, dir, f), []byte(body), 0o644))
	}
	e.git(dir, "add", ".")
	e.git(dir, "commit", "-q", "-m", "init")
}

func TestChangeStartInALocalFolder(t *testing.T) {
	e := newEnv(t)
	e.localRepo("work/calc", "feature/scaffold-calc", goService)
	must(t, os.WriteFile(filepath.Join(e.root, "work/calc/scratch.txt"), []byte("wip"), 0o644))
	r := e.tak("", "change", "start", "--path", "work/calc", "--branch", "feature/notes", "--prompt", "Add release notes")
	if r.code == 0 || !strings.Contains(r.out, "uncommitted changes") {
		t.Fatalf("uncommitted work must stop it: %d %s", r.code, r.out)
	}
	must(t, os.Remove(filepath.Join(e.root, "work/calc/scratch.txt")))

	r = e.tak("", "change", "start", "--path", "work/calc", "--branch", "feature/notes", "--prompt", "Add release notes")
	wantCode(t, r, 3)
	wantOut(t, r, "== Gate: branch ==", "Create branch feature/notes from feature/scaffold-calc in "+filepath.Join(e.root, "work/calc"))
	if got := e.git("work/calc", "rev-parse", "--abbrev-ref", "HEAD"); got != "feature/scaffold-calc" {
		t.Fatalf("nothing may change before approval, on %q", got)
	}
	wantCode(t, e.tak("", "approve"), 3) // code gate
	r = e.tak("", "approve")
	wantCode(t, r, 0)
	wantOut(t, r, "Committed the agent's work on feature/notes", "Tests passed", "is not on GitHub yet",
		"tak publish --path "+filepath.Join(e.root, "work/calc"))
	if got := e.git("work/calc", "rev-parse", "--abbrev-ref", "HEAD"); got != "feature/notes" || !exists(e, "work/calc/AGENT_NOTES.md") {
		t.Fatalf("branch %q, agent change missing", got)
	}
	if strings.Contains(e.ghCalls(), "pr create") {
		t.Fatal("no PR without a remote")
	}
}

func TestStartFindsAnExistingServiceByName(t *testing.T) {
	e := newEnv(t)
	e.localRepo("home/code/employee-service", "feature/scaffold-employee-service", map[string]string{"README.md": "# employee-service\n"})
	e.localRepo("home/node_modules/employee-service", "main", map[string]string{"x": "y"}) // never searched
	home := []string{"HOME=" + filepath.Join(e.root, "home"), "USERPROFILE=" + filepath.Join(e.root, "home")}
	e.vars = append(e.vars, home...)
	// existing, name, search home (Enter), use it, base (Enter = current branch),
	// no prompt, ticket, accept branch, go ahead
	r := e.takIn("", "2\nemployee-service\n\ny\n1\n\nEMP-7\n\n\ny\n", "start")
	wantCode(t, r, 3)
	dir := filepath.Join(e.root, "home/code/employee-service")
	wantOut(t, r, "only reads folder names", "Searching your home folder", "Found "+dir+". Use it?",
		"Base branch to start from [feature/scaffold-employee-service]", "--path "+dir, "== Gate: branch ==")
	r = e.tak("", "approve")
	wantCode(t, r, 0)
	wantOut(t, r, "is not on GitHub yet")
	if got := e.git("home/code/employee-service", "rev-parse", "--abbrev-ref", "HEAD"); got != "feature/emp-7" {
		t.Fatalf("branch = %q", got)
	}

	// Not in the home folder: tak asks before searching everywhere.
	r = e.takIn("", "2\nno-such-service\n\nn\n", "start")
	if r.code == 0 {
		t.Fatal("should stop")
	}
	wantOut(t, r, "Not in your home folder", "Search everywhere? (y/n)", "no-such-service is not in your home folder; give its folder path instead", "Where is the service?")
}

func TestStartPushesALocalBranchAndSignsIn(t *testing.T) {
	e := newEnv(t)
	if runtime.GOOS != "linux" {
		t.Skip("uses util-linux script for a pseudo-terminal")
	}
	if _, err := exec.LookPath("script"); err != nil {
		t.Skip("script not installed")
	}
	e.git("", "init", "-q", "-b", "main", "svc")
	e.git("svc", "commit", "-q", "--allow-empty", "-m", "Initial commit")
	e.git("svc", "switch", "-q", "-c", "feature/scaffold-svc")
	must(t, os.WriteFile(filepath.Join(e.root, "svc", "README.md"), []byte("# svc\n"), 0o644))
	e.git("svc", "add", ".")
	e.git("svc", "commit", "-q", "-m", "Scaffold svc")
	dir := filepath.Join(e.root, "svc")
	// existing, folder, 2 = push to GitHub, go ahead, (gh sign-in), Enter for
	// the account, y repo gate, y pr gate
	input := "2\n" + dir + "\n2\ny\n\ny\ny\n"
	r := e.takIn("", input, "script", "-qec", takBin+" start", "/dev/null")
	wantOut(t, r, "What do you want to do with svc?", "Push my branch (feature/scaffold-svc) to GitHub",
		"Command: tak publish --path "+dir, "ok  on feature branch feature/scaffold-svc", "ok  nothing uncommitted",
		"not signed in to GitHub", "tak never sees your password", "ok  signed in to GitHub as signed-in-user",
		"github.com/signed-in-user/svc is free", "== Gate: repo ==", "== Gate: pr ==")
	calls := e.ghCalls()
	for _, want := range []string{"auth login", "repo create signed-in-user/svc --private", "pr create --base main --head feature/scaffold-svc --title Scaffold svc"} {
		if !strings.Contains(calls, want) {
			t.Fatalf("gh calls lack %q:\n%s\n%s", want, calls, r.out)
		}
	}
	if e.agentRuns() != 0 {
		t.Fatal("pushing must not run the coding agent")
	}
}

func TestPublishChecksBeforePushing(t *testing.T) {
	e := newEnv(t)
	e.localRepo("svc", "main", map[string]string{"README.md": "x"})
	r := e.tak("", "publish", "--path", "svc")
	if r.code == 0 || !strings.Contains(r.out, "you are on main") {
		t.Fatalf("main must be refused: %s", r.out)
	}
	e.git("svc", "switch", "-q", "-c", "feature/x")
	must(t, os.WriteFile(filepath.Join(e.root, "svc", "new.txt"), []byte("wip"), 0o644))
	r = e.tak("", "publish", "--path", "svc")
	if r.code == 0 || !strings.Contains(r.out, "1 file(s) have uncommitted changes") {
		t.Fatalf("dirty tree must be refused: %s", r.out)
	}
	e.git("svc", "add", ".")
	e.git("svc", "commit", "-q", "-m", "Add new")
	r = e.tak("", "publish", "--path", "svc")
	if r.code == 0 || !strings.Contains(r.out, "not signed in to GitHub") || !strings.Contains(r.out, "gh auth login") {
		t.Fatalf("signed-out must be explained: %s", r.out)
	}
	r = e.takWith("", []string{"FAKE_GH_LOGIN=octo", "FAKE_GH_REPO_EXISTS=1"}, "publish", "--path", "svc")
	if r.code == 0 || !strings.Contains(r.out, "github.com/octo/svc already exists") {
		t.Fatalf("taken name must be refused: %s", r.out)
	}
	if strings.Contains(e.ghCalls(), "repo create") || strings.Contains(e.ghCalls(), "pr create") {
		t.Fatalf("nothing may be created: %s", e.ghCalls())
	}
}

func TestPublishBranchOfAClonedRepoOpensPR(t *testing.T) {
	e := newEnv(t)
	repo := e.remoteWith("calc", goService)
	e.git("", "clone", "-q", repo, "calc")
	e.git("calc", "switch", "-q", "-c", "feature/notes")
	must(t, os.WriteFile(filepath.Join(e.root, "calc", "NOTES.md"), []byte("notes"), 0o644))
	e.git("calc", "add", ".")
	e.git("calc", "commit", "-q", "-m", "Add notes")
	login := []string{"FAKE_GH_LOGIN=octo"}
	r := e.takWith("", login, "publish", "--path", "calc")
	wantCode(t, r, 3)
	wantOut(t, r, "ok  remote reachable", "Tests passed", "== Gate: pr ==")
	if strings.Contains(e.ghCalls(), "repo create") {
		t.Fatal("an existing remote needs no new repo")
	}
	r = e.takWith("calc", login, "approve")
	wantCode(t, r, 0)
	if !strings.Contains(e.ghCalls(), "pr create --base main --head feature/notes --title Add notes") {
		t.Fatalf("PR not opened: %s\n%s", e.ghCalls(), r.out)
	}
}

func TestChangePRPushesToTheOpenPR(t *testing.T) {
	e := newEnv(t)
	repo := e.remoteWith("calc", goService)
	e.git("", "clone", "-q", repo, "calc")
	e.git("calc", "switch", "-q", "-c", "feature/notes")
	must(t, os.WriteFile(filepath.Join(e.root, "calc", "NOTES.md"), []byte("notes"), 0o644))
	e.git("calc", "add", ".")
	e.git("calc", "commit", "-q", "-m", "Add notes")
	open := []string{"FAKE_GH_OPEN_PR=https://github.com/acme/calc/pull/4"}
	r := e.takWith("calc", open, "change", "pr", "--base", "main", "--title", "More notes")
	wantCode(t, r, 3)
	r = e.takWith("calc", open, "approve")
	wantCode(t, r, 0)
	wantOut(t, r, "A PR from feature/notes is already open, so it now has the new commits: https://github.com/acme/calc/pull/4")
	if strings.Contains(r.out, "$ gh pr create") {
		t.Fatalf("must not say it creates a PR:\n%s", r.out)
	}
	if strings.Contains(e.ghCalls(), "pr create") {
		t.Fatalf("an open PR must not get a second one: %s", e.ghCalls())
	}
}

func TestStartPublishNoPushesNothing(t *testing.T) {
	e := newEnv(t)
	if runtime.GOOS != "linux" {
		t.Skip("uses util-linux script for a pseudo-terminal")
	}
	if _, err := exec.LookPath("script"); err != nil {
		t.Skip("script not installed")
	}
	e.localRepo("svc", "feature/scaffold-svc", map[string]string{"README.md": "x"})
	input := "2\n" + filepath.Join(e.root, "svc") + "\n1\n\nSVC-2\n\n\ny\ny\nn\n"
	r := e.takIn("", input, "script", "-qec", takBin+" start", "/dev/null")
	wantOut(t, r, "Publish it now", "Nothing was pushed")
	if strings.Contains(e.ghCalls(), "repo create") || strings.Contains(e.ghCalls(), "auth login") {
		t.Fatalf("no must push nothing: %s", e.ghCalls())
	}
}

func TestUpdateInstallsTheLatestReleaseFromGitHub(t *testing.T) {
	e := newEnv(t)
	// A fake release, laid out like GitHub's: /latest redirects to the tag,
	// files under /download/<tag>/.
	newTak := []byte("#!/bin/sh\necho tak 9.9.9\n")
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	must(t, tw.WriteHeader(&tar.Header{Name: "tak", Mode: 0o755, Size: int64(len(newTak)), Typeflag: tar.TypeReg}))
	tw.Write(newTak)
	tw.Close()
	gz.Close()
	archive := buf.Bytes()
	asset := fmt.Sprintf("tak_%s_%s.tar.gz", runtime.GOOS, runtime.GOARCH)
	sum := sha256.Sum256(archive)
	good := hex.EncodeToString(sum[:])
	var sums atomic.Value // the handler runs on the server's goroutines
	sums.Store(good)
	mux := http.NewServeMux()
	mux.HandleFunc("/rel/latest", func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/rel/tag/v9.9.9", http.StatusFound) })
	mux.HandleFunc("/rel/download/v9.9.9/checksums.txt", func(w http.ResponseWriter, r *http.Request) { fmt.Fprintf(w, "%s  %s\n", sums.Load(), asset) })
	mux.HandleFunc("/rel/download/v9.9.9/"+asset, func(w http.ResponseWriter, r *http.Request) { w.Write(archive) })
	srv := httptest.NewServer(mux)
	defer srv.Close()

	bin := filepath.Join(e.root, "bin2", "tak")
	e.mkdir("bin2")
	b, err := os.ReadFile(takBin)
	must(t, err)
	must(t, os.WriteFile(bin, b, 0o755))
	url := []string{"TAK_DOWNLOAD_URL=" + srv.URL + "/rel"}

	r := e.run("", url, bin, "update", "--check")
	wantCode(t, r, 0)
	wantOut(t, r, "tak 9.9.9 is available")

	sums.Store(strings.Repeat("0", 64)) // a tampered download is refused
	r = e.run("", url, bin, "update")
	if r.code == 0 || !strings.Contains(r.out, "checksum mismatch") {
		t.Fatalf("tampered release installed: %d %s", r.code, r.out)
	}
	sums.Store(good)

	r = e.run("", url, bin, "update")
	wantCode(t, r, 0)
	wantOut(t, r, "Downloading tak 9.9.9 from GitHub", "Updated "+bin)
	r = e.run("", nil, bin, "version")
	wantOut(t, r, "tak 9.9.9")
}

func TestStartReadsTheJiraTicketAsThePrompt(t *testing.T) {
	e := newEnv(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if u, p, _ := r.BasicAuth(); u != "me@example.com" || p != "tok" || r.URL.Path != "/rest/api/2/issue/EMP-7" {
			w.WriteHeader(404)
			return
		}
		w.Write([]byte(`{"fields":{"summary":"Add search by department","description":"GET /employees?department=x returns a page"}}`))
	}))
	defer srv.Close()
	e.vars = append(e.vars, "JIRA_URL="+srv.URL, "JIRA_EMAIL=me@example.com", "JIRA_API_TOKEN=tok")
	repo := e.remote("orders")
	// existing, repo, base, ticket, nothing to add, agent, branch, go ahead
	r := e.takIn("", "2\n"+repo+"\n\nemp-7\n\n\n\ny\n", "start")
	wantCode(t, r, 3)
	wantOut(t, r, "EMP-7: Add search by department", "[feature/emp-7-add-search-department]",
		"Implement Jira EMP-7: Add search by department. Details from the ticket: GET /employees?department=x", "== Gate: branch ==")
	if strings.Contains(r.out, "tok") {
		t.Fatal("the Jira token must never be printed")
	}
}

func TestStartAsksAgainOnWrongAnswers(t *testing.T) {
	e := newEnv(t)
	e.mkdir("taken")
	// menu: 3 (no), then 1; prompt empty; name: empty, "my service", "taken"
	// (folder exists), then ok; group: Com.Example, then default; port: abc,
	// 70000, then 9090; branch: main, then default; owner: "bad owner!", then -;
	// go ahead: maybe, then y
	in := "3\n1\n\n\nmy service\ntaken\nbilling-api\nCom.Example\n\nabc\n70000\n9090\nmain\n\nbad owner!\n-\nmaybe\ny\n"
	r := e.takIn("", in, "start")
	wantCode(t, r, 0)
	wantOut(t, r,
		`"3" is not one of the choices`,
		"a service name is needed",
		`"my service" has spaces`,
		"a folder named taken already exists here",
		`"Com.Example" is not a Java group`,
		`"abc" is not a port`, `"70000" is not a port`,
		`refusing to work directly on protected branch "main"`,
		`"bad owner!" is not a GitHub account`,
		`"maybe" is not y or n`,
		"Command: tak new billing-api --group com.example --port 9090 --branch feature/scaffold-billing-api --local",
		"Created billing-api")
	saved, _ := os.ReadFile(filepath.Join(e.root, ".taksha", "start.json"))
	if strings.Contains(string(saved), "my service") || strings.Contains(string(saved), "abc") {
		t.Fatalf("wrong answers must not be saved: %s", saved)
	}
}

func TestStartExistingAsksAgainOnWrongAnswers(t *testing.T) {
	e := newEnv(t)
	e.localRepo("svc", "feature/scaffold-svc", map[string]string{"README.md": "x"})
	e.git("svc", "branch", "feature/taken")
	dir := filepath.Join(e.root, "svc")
	// where: empty, an unreachable URL, then the folder; what: 9, then 1;
	// base: nope, then default; ticket: a sentence, then empty; requirements
	// empty; branch: feature/taken (exists), then feature/new; go ahead
	in := "2\n\nhttps://127.0.0.1:1/x/y.git\n" + dir + "\n9\n1\nnope\nn\nn\n\nadd a search endpoint\n\n\nfeature/taken\nfeature/new\ny\n"
	r := e.takIn("", in, "start")
	wantCode(t, r, 3)
	wantOut(t, r,
		"tak needs to know which service",
		"cannot reach https://127.0.0.1:1/x/y.git",
		`"9" is not one of the choices`,
		"There is no branch nope. Create nope as your new work branch, starting from feature/scaffold-svc?",
		"that looks like a description, not a ticket id",
		"branch feature/taken already exists in svc",
		"--path "+dir+" --base feature/scaffold-svc --branch feature/new",
		"== Gate: branch ==")
}

// pushableRepo makes svc: main with an empty first commit, and a feature
// branch with one commit, no remote.
func (e *env) pushableRepo(name string) string {
	e.git("", "init", "-q", "-b", "main", name)
	e.git(name, "commit", "-q", "--allow-empty", "-m", "Initial commit")
	e.git(name, "switch", "-q", "-c", "feature/scaffold-"+name)
	must(e.t, os.WriteFile(filepath.Join(e.root, name, "README.md"), []byte("# "+name+"\n"), 0o644))
	e.git(name, "add", ".")
	e.git(name, "commit", "-q", "-m", "Scaffold "+name)
	return filepath.Join(e.root, name)
}

func needScript(t *testing.T) {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Skip("uses util-linux script for a pseudo-terminal")
	}
	if _, err := exec.LookPath("script"); err != nil {
		t.Skip("script not installed")
	}
}

func TestPublishByHandAsksAtEachGate(t *testing.T) {
	e := newEnv(t)
	needScript(t)
	dir := e.pushableRepo("svc")
	e.vars = append(e.vars, "FAKE_GH_LOGIN=octo")
	// Enter for the account, y repo gate, y pr gate
	r := e.takIn("", "\ny\ny\n", "script", "-qec", takBin+" publish --path "+dir, "/dev/null")
	wantOut(t, r, "== Gate: repo ==", "== Gate: pr ==", "Approve this step? (y/n)")
	if strings.Contains(r.out, "Run `tak approve`") {
		t.Fatalf("a person at the terminal is asked here, not sent to tak approve:\n%s", r.out)
	}
	calls := e.ghCalls()
	for _, want := range []string{"repo create octo/svc --private", "pr create --base main --head feature/scaffold-svc"} {
		if !strings.Contains(calls, want) {
			t.Fatalf("gh calls lack %q:\n%s\n%s", want, calls, r.out)
		}
	}
}

func TestPublishInsideAnAgentStillWaitsForApprove(t *testing.T) {
	e := newEnv(t)
	needScript(t)
	dir := e.pushableRepo("svc")
	e.vars = append(e.vars, "FAKE_GH_LOGIN=octo", "CLAUDECODE=1")
	r := e.takIn("", "\ny\ny\n", "script", "-qec", takBin+" publish --path "+dir, "/dev/null")
	wantOut(t, r, "== Gate: repo ==", "tak approve")
	if strings.Contains(r.out, "Approve this step?") || strings.Contains(e.ghCalls(), "repo create") {
		t.Fatalf("an agent's tak must never answer its own gate:\n%s\n%s", r.out, e.ghCalls())
	}
}

func TestStartRefusesARepoWithNoCommits(t *testing.T) {
	e := newEnv(t)
	needScript(t)
	e.git("", "init", "-q", "-b", "main", "empty-svc")
	dir := e.pushableRepo("svc")
	input := "2\n" + filepath.Join(e.root, "empty-svc") + "\n" + dir + "\n2\nn\n"
	r := e.takIn("", input, "script", "-qec", takBin+" start", "/dev/null")
	wantOut(t, r, "empty-svc has no commits yet", "Push my branch (feature/scaffold-svc)")
	if strings.Contains(r.out, "Push my branch ()") {
		t.Fatalf("an empty repo must not reach the menu:\n%s", r.out)
	}
}

func TestChangePRWithNoChangesSaysSoBeforeTheGate(t *testing.T) {
	e := newEnv(t)
	repo := e.remoteWith("calc", goService)
	e.git("", "clone", "-q", repo, "calc")
	e.git("calc", "switch", "-q", "-c", "feature/nothing")
	r := e.tak("calc", "change", "pr", "--base", "main", "--title", "Nothing")
	wantCode(t, r, 1)
	wantOut(t, r, "There is nothing to open a pull request for: feature/nothing has no changes compared with main", "Nothing was pushed")
	if strings.Contains(r.out, "Gate: pr") || strings.Contains(r.out, "git push") || strings.Contains(e.ghCalls(), "pr create") {
		t.Fatalf("no changes must stop before the gate and push nothing:\n%s\n%s", r.out, e.ghCalls())
	}

	// Edited but not committed: say to commit first.
	must(t, os.WriteFile(filepath.Join(e.root, "calc", "NOTES.md"), []byte("notes"), 0o644))
	r = e.tak("calc", "change", "pr", "--base", "main", "--title", "Nothing")
	wantCode(t, r, 1)
	wantOut(t, r, "You have changes that are not committed yet. Commit them on feature/nothing")
}

func TestChangePRAfterItsChangesAreInMainSaysSo(t *testing.T) {
	e := newEnv(t)
	repo := e.remoteWith("calc", goService)
	e.git("", "clone", "-q", repo, "calc")
	e.git("calc", "switch", "-q", "-c", "feature/notes")
	must(t, os.WriteFile(filepath.Join(e.root, "calc", "NOTES.md"), []byte("notes"), 0o644))
	e.git("calc", "add", ".")
	e.git("calc", "commit", "-q", "-m", "Add notes")
	// The same change lands on main by another commit, as a squash merge does.
	e.git("", "clone", "-q", repo, "other")
	must(t, os.WriteFile(filepath.Join(e.root, "other", "NOTES.md"), []byte("notes"), 0o644))
	e.git("other", "add", ".")
	e.git("other", "commit", "-q", "-m", "Add notes (#1)")
	e.git("other", "push", "-q", "origin", "main")
	r := e.tak("calc", "change", "pr", "--base", "main", "--title", "Notes again")
	wantCode(t, r, 1)
	wantOut(t, r, "feature/notes has no changes compared with main (its changes are already in main)")
}

const planJSON = `Sure: {"intent":"new","unsure":false,"note":"a new orders service","items":[` +
	`{"group":"aws","kind":"postgres","name":"orders-db","detail":"small, private"},` +
	`{"group":"aws","kind":"sqs","name":"orders-events","detail":"standard queue"},` +
	`{"group":"repo","kind":"files","name":"orders-api","detail":"Spring Boot service"}],` +
	`"needs":["read access to the database secret","network access from the service to the database"]}`

func TestStartPromptShowsConnectOnlySummary(t *testing.T) {
	e := newEnv(t)
	plan := []string{"FAKE_AGENT_PLAN=" + planJSON}
	r := e.runIn("", plan, "Build an orders API with a postgres db and a queue\n\n\n\n\n\n\n\n\n", "start")
	wantCode(t, r, 3)
	wantOut(t, r, "tak only connects things that already exist. It never creates cloud resources.",
		"Connects to (on AWS): postgres orders-db, sqs orders-events",
		"Your cloud team must grant: read access to the database secret; network access from the service to the database",
		"Command: tak new orders-api")
	for _, bad := range []string{"Let tak create it", "I will create it myself", "Create these on AWS yourself", "Name or ARN"} {
		if strings.Contains(r.out, bad) {
			t.Fatalf("tak must never offer to create cloud resources (%q):\n%s", bad, r.out)
		}
	}
}

func TestStartDetailsNotReadyStopsWithNothingChanged(t *testing.T) {
	e := newEnv(t)
	dir := e.pushableRepo("svc")
	r := e.takIn("", "2\n"+dir+"\n1\n\n\ncreate a database connection to postgres\n\n\nn\n", "start")
	wantCode(t, r, 1)
	wantOut(t, r, "Do you have these?", "Nothing was changed. Ask your cloud team for these")
	if strings.Contains(r.out, "[RDS PostgreSQL] What is the resource called?") {
		t.Fatalf("must not ask the questions when the person does not have the details:\n%s", r.out)
	}
}

func TestStartPromptAgentGarbageChangesNothing(t *testing.T) {
	e := newEnv(t)
	r := e.runIn("", []string{"FAKE_AGENT_PLAN=not json"}, "Build something\n", "start")
	wantCode(t, r, 1)
	wantOut(t, r, "could not work out what this would create", "Nothing was changed")
}

func TestStartCreatesTypedBaseAsNewBranch(t *testing.T) {
	e := newEnv(t)
	e.localRepo("home/code/svc", "main", map[string]string{"README.md": "# svc\n"})
	e.vars = append(e.vars, "HOME="+filepath.Join(e.root, "home"), "USERPROFILE="+filepath.Join(e.root, "home"))
	dir := filepath.Join(e.root, "home/code/svc")
	// folder path, new feature, typed name is not a branch -> create it, ticket skipped, no prompt
	r := e.takIn("", "2\n"+dir+"\n1\nfeature/db-connection\n\n\n\ny\n", "start")
	wantCode(t, r, 3)
	wantOut(t, r, "There is no branch feature/db-connection. Create feature/db-connection as your new work branch, starting from main?",
		"--base main", "--branch feature/db-connection", "== Gate: branch ==")
	r = e.tak("", "approve")
	wantCode(t, r, 0)
	if got := e.git("home/code/svc", "rev-parse", "--abbrev-ref", "HEAD"); got != "feature/db-connection" {
		t.Fatalf("branch = %q", got)
	}
}

func TestStartBaseBranchGuidance(t *testing.T) {
	e := newEnv(t)
	e.localRepo("home/code/svc", "main", map[string]string{"README.md": "# svc\n"})
	e.vars = append(e.vars, "HOME="+filepath.Join(e.root, "home"), "USERPROFILE="+filepath.Join(e.root, "home"))
	dir := filepath.Join(e.root, "home/code/svc")
	// typo of main -> corrected; then a name git refuses, a protected name that
	// does not exist, and a bare name that gets the feature/ prefix.
	in := "2\n" + dir + "\n1\nmian\n\n\n\nfeature/x\ny\n"
	r := e.takIn("", in, "start")
	wantCode(t, r, 3)
	wantOut(t, r, "There is no branch mian. Did you mean main?", "--base main")
	in = "2\n" + dir + "\n1\nmy branch!\nn\nmaster\ndb-connection\n\n\n\n\ny\n"
	r = e.takIn("", in, "start")
	wantCode(t, r, 3)
	wantOut(t, r, "Use feature/my-branch as the new branch? (n keeps my branch!)", "git would not accept it as a new name",
		"master is a protected name", "Use feature/db-connection as the new branch?", "--branch feature/db-connection")
}

func TestStartNewBranchStartsFromMainNotFromAFeatureBranch(t *testing.T) {
	e := newEnv(t)
	dir := e.pushableRepo("svc") // main, with feature/scaffold-svc checked out
	// base prompt: a new name -> created from main, not from the checked-out feature branch
	r := e.takIn("", "2\n"+dir+"\n1\nfeature/db-connection\n\n\n\n\ny\n", "start")
	wantCode(t, r, 3)
	wantOut(t, r, "Create feature/db-connection as your new work branch, starting from main?",
		"--base main", "--branch feature/db-connection")
	if strings.Contains(r.out, "starting from feature/scaffold-svc") {
		t.Fatal("a new branch must not start from another feature branch")
	}
}

func TestStartAsksCatalogQuestionsBeforeTheAgent(t *testing.T) {
	e := newEnv(t)
	dir := e.pushableRepo("svc")
	// base, ticket, requirements, then: cloud, confirm, the 12 RDS PostgreSQL
	// questions (endpoint, database, user set), sign-in; agent; branch; go ahead
	in := "2\n" + dir + "\n1\n\n\ncreate a database connection to postgres\n" +
		"\n\n\n" + "\n\n\n\n\n\n\n\n" + "db.example.internal\nemp\napp\n\n\n" + "\n\ny\n"
	r := e.takIn("", in, "start")
	wantCode(t, r, 3)
	wantOut(t, r, "Which cloud is it on?", "connecting the service to RDS PostgreSQL on aws",
		"To connect to RDS PostgreSQL on aws I need: resource name, region, endpoint (host), database name, database user, name of the secret that holds the password.",
		"Do you have these?", "[RDS PostgreSQL] What is the resource called?",
		"Integration: RDS PostgreSQL on aws", "endpoint: db.example.internal; db_name: emp; db_user: app",
		"Spring dependencies: org.springframework.boot:spring-boot-starter-data-jpa",
		"never write real passwords", "== Gate: branch ==")
	// A plain change asks nothing extra.
	r = e.takIn("", "2\n"+dir+"\n1\n\n\nadd a retry to the controller\n\n\ny\n", "start")
	if strings.Contains(r.out, "connecting the service to") {
		t.Fatal("asked integration questions for a change that connects to nothing")
	}
}

func TestStartOffersEachIntegrationInTurn(t *testing.T) {
	e := newEnv(t)
	dir := e.pushableRepo("svc")
	r := e.takIn("", "2\n"+dir+"\n1\n\n\nconnect to postgres and a queue on aws\nn\nn\n", "start")
	wantOut(t, r, "connecting the service to RDS PostgreSQL on aws", "connecting the service to SQS queue on aws")
	if strings.Contains(r.out, "What is the resource called?") {
		t.Fatal("asked questions for an integration the person declined")
	}
}

func TestStartStopsOnIntegrationNotInCatalog(t *testing.T) {
	e := newEnv(t)
	dir := e.pushableRepo("svc")
	r := e.takIn("", "2\n"+dir+"\n1\n\n\nread orders from oracle and rabbitmq\n", "start")
	wantOut(t, r, "tak has no integration for oracle, rabbitmq yet.", "Nothing has been created", "tak integrations")
	if r.code == 0 || r.code == 3 || strings.Contains(r.out, "== Gate") {
		t.Fatalf("must stop before any gate, got %d", r.code)
	}
}

func TestIntegrationsListsCatalog(t *testing.T) {
	e := newEnv(t)
	r := e.tak("", "integrations", "azure")
	wantCode(t, r, 0)
	wantOut(t, r, "Service Bus queue", "Key Vault")
	if strings.Contains(r.out, "RDS PostgreSQL") {
		t.Fatal("azure listing shows AWS entries")
	}
}

func TestAgentLoopAsksCloudAndChangesNothing(t *testing.T) {
	e := newEnv(t)
	e.mkdir("svc")
	e.git("svc", "init", "-q", "-b", "main")
	must(t, os.WriteFile(filepath.Join(e.root, "svc", "app.yaml"), []byte("db: none\n"), 0o644))
	replies := filepath.Join(e.root, "replies.txt")
	must(t, os.WriteFile(replies, []byte(strings.Join([]string{
		`{"plan":["ask cloud","look at files"],"tools":["choose_cloud","list_files"]}`,
		`{"tool":"list_files","args":{"path":"."}}`,
		`{"tool":"choose_cloud"}`,
		`{"tool":"list_files","args":{"path":"."}}`,
		`{"done":"Cloud is aws; create the db first."}`,
	}, "\n")+"\n"), 0o644))
	cmd := exec.Command(takBin, "agent", "connect svc to postgres")
	cmd.Dir = filepath.Join(e.root, "svc")
	cmd.Env = append(append([]string{}, e.vars...), "FAKE_AGENT_REPLIES="+replies)
	cmd.Stdin = strings.NewReader("y\nAWS\ny\n")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("tak agent failed: %v\n%s", err, out)
	}
	for _, want := range []string{"Approve this plan?", "Which cloud is this on?", "Cloud is aws", "Nothing was changed"} {
		if !strings.Contains(string(out), want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}
	if st := e.git("svc", "status", "--porcelain"); strings.Contains(st, "AGENT_NOTES") {
		t.Errorf("agent must not change files: %s", st)
	}
	log, _ := os.ReadFile(filepath.Join(e.root, "svc", ".taksha", "agent-log.jsonl"))
	if !strings.Contains(string(log), `"kind":"done"`) {
		t.Errorf("audit log missing done entry: %s", log)
	}
}

func TestCheckRunsTheConnectionCheckOnlyAfterApproval(t *testing.T) {
	e := newEnv(t)
	e.mkdir("svc")
	e.git("svc", "init", "-q", "-b", "main")
	must(t, os.WriteFile(filepath.Join(e.root, "svc", "Makefile"), []byte("test:\n\t@echo db_check=[$$TAKSHA_DB_CHECK]\n"), 0o644))
	r := e.tak("svc", "check")
	wantCode(t, r, 3)
	wantOut(t, r, "== Gate: check ==", "reads one row", "tak never sees them")
	if strings.Contains(r.out, "db_check=") {
		t.Fatalf("nothing may run before approval:\n%s", r.out)
	}
	r = e.tak("svc", "approve")
	wantCode(t, r, 0)
	wantOut(t, r, "db_check=[1]", "The connection check passed.")
	// a plain `tak test` never switches the check on
	r = e.tak("svc", "test")
	wantOut(t, r, "db_check=[]")
}

func TestCheckFailureIsReported(t *testing.T) {
	e := newEnv(t)
	e.mkdir("svc")
	e.git("svc", "init", "-q", "-b", "main")
	must(t, os.WriteFile(filepath.Join(e.root, "svc", "Makefile"), []byte("test:\n\t@echo cannot reach db; exit 1\n"), 0o644))
	e.tak("svc", "check")
	r := e.tak("svc", "approve")
	wantCode(t, r, 1)
	wantOut(t, r, "the connection check failed")
}

func TestPushOnlyStopsAtPushGateThenPushesWithoutPR(t *testing.T) {
	e := newEnv(t)
	repo := e.remote("orders")
	wantCode(t, e.tak("", "change", "start", "--repo", repo, "--base", "main", "--branch", "feature/greeting"), 3)
	wantCode(t, e.tak("", "approve"), 0)
	must(t, os.WriteFile(filepath.Join(e.root, "orders", "hello.txt"), []byte("hi\n"), 0o644))
	e.git("orders", "add", ".")
	e.git("orders", "commit", "-q", "-m", "greeting")

	r := e.tak("orders", "change", "push", "--skip-tests")
	wantCode(t, r, 3)
	wantOut(t, r, "== Gate: push ==", "Push branch feature/greeting")
	if strings.Contains(e.git("remotes/orders.git", "branch"), "feature/greeting") {
		t.Fatal("nothing may be pushed before the push gate is approved")
	}
	wantCode(t, e.tak("orders", "approve"), 0)
	if !strings.Contains(e.git("remotes/orders.git", "branch"), "feature/greeting") {
		t.Fatal("branch not pushed")
	}
	if strings.Contains(e.ghCalls(), "pr create") {
		t.Fatal("push-only must not open a PR")
	}
}

func TestPushRefusedOnMainAndDev(t *testing.T) {
	e := newEnv(t)
	repo := e.remote("orders")
	e.git("", "clone", "-q", repo, "orders")
	r := e.tak("orders", "change", "push", "--skip-tests")
	wantCode(t, r, 1)
	wantOut(t, r, "protected branch")
	e.git("orders", "switch", "-q", "-c", "dev")
	r = e.tak("orders", "change", "push", "--skip-tests")
	wantCode(t, r, 1)
	wantOut(t, r, "protected branch")
}
