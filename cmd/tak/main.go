// Command tak is the Taksha CLI: it takes a service from code to cloud,
// stopping at a human approval gate before every change that matters.
package main

import (
	"bufio"
	"bytes"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime/debug"
	"strings"

	"github.com/satyapanigrahy/taksha"
	"github.com/satyapanigrahy/taksha/internal/agent"
	"github.com/satyapanigrahy/taksha/internal/audit"
	"github.com/satyapanigrahy/taksha/internal/doctor"
	"github.com/satyapanigrahy/taksha/internal/gate"
	"github.com/satyapanigrahy/taksha/internal/gitflow"
	"github.com/satyapanigrahy/taksha/internal/naming"
	"github.com/satyapanigrahy/taksha/internal/project"
	"github.com/satyapanigrahy/taksha/internal/review"
	"github.com/satyapanigrahy/taksha/internal/run"
	"github.com/satyapanigrahy/taksha/internal/scaffold"
)

var version = "dev"

// init fills in the version for `go install …@v0.1.2` builds, which do not get
// the release ldflags but do record the module version in the binary.
func init() {
	if version != "dev" {
		return
	}
	if bi, ok := debug.ReadBuildInfo(); ok && bi.Main.Version != "" && bi.Main.Version != "(devel)" {
		version = strings.TrimPrefix(bi.Main.Version, "v")
	}
}

const usage = `tak: take a service from code to cloud, with your approval at every gate.

Usage:
  tak                 (or tak start) asks: new or existing service? Then shows the plan
  tak new [name] [--prompt "what to build"] [--agent claude|gemini|codex|copilot] [--group com.example] [--dir .] [--port 8080] [--branch feature/scaffold-<name>] [--github <owner>] [--skip-tests]
  tak change start (--repo <url> --base <branch> | --path <folder> [--base <branch>]) [--branch <name> | --ticket <id> --desc <text>] [--prompt "what to change"] [--agent <name>]
  tak change pr --base <branch> --title <text> [--body <text>] [--skip-tests]
  tak change merge <pr-number>
  tak pipeline [--base main] [--only ci,security,release] [--force]   add CI, security scan and image release workflows
  tak pipeline status [--branch <name>]   latest workflow runs, with the log of any failure
  tak deploy [--cloud aws|azure|gcp] [--name <service>] [--image <image>] [--region <region>] [--budget-email <you@x>]
                      Terraform plan, then the apply gate (plan summary and monthly cost), then a live check
  tak destroy [--cloud aws|azure|gcp]   remove it all, after the destroy gate (type the service name)
  tak approve         carry out the step waiting at a gate
  tak reject          cancel it
  tak test            build and test this repo (Maven, Gradle, npm, Go, Python, Rust, Make)
  tak integrations [aws|azure|gcp]   the cloud services tak can connect a service to
  tak doctor          check git, gh, build tools and cloud CLIs, and say how to fix gaps
  tak check                          after you approve: run the app's read-only connection check against the real resource
  tak agent "<goal>"                 AI loop that looks (read-only) and asks you; changes nothing
  tak serve [--addr 127.0.0.1:7777]   local web console: waiting gates with Approve/Reject, and the decision log
  tak status
  tak publish [--path .] [--github <owner>] [--base main]   push this feature branch to GitHub and open a PR,
                      after checking branch, uncommitted work, git identity, gh sign-in and the remote
                      (no remote: creates a private repo first, at the repo gate)
  tak update [--check] [--version v0.3.5]   install the latest release from GitHub over this tak
  tak version

Gated steps (branch, code, repo, pr, merge, apply, destroy) never act on the first run.
They show what they will do and wait. You decide with "tak approve" or
"tak reject" (in the guided tak on your own terminal, just answer y or n).
Destroy also asks you to type the service name.
--yes skips gates (except destroy) only when TAKSHA_ENV=dev.
`

func main() {
	if err := runCLI(os.Args[1:], os.Stdin, os.Stdout); err != nil {
		if errors.Is(err, gate.ErrPending) {
			os.Exit(3)
		}
		if errors.Is(err, gate.ErrDeclined) {
			fmt.Println("Stopped at your request. Nothing more was changed.")
			return
		}
		fmt.Fprintln(os.Stderr, "tak:", err)
		os.Exit(1)
	}
}

func runCLI(args []string, in io.Reader, out io.Writer) error {
	shared := bufio.NewReader(in)
	if len(args) == 0 && in == os.Stdin && interactive() {
		return cmdStart(shared, out)
	}
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" || args[0] == "help" {
		fmt.Fprint(out, usage)
		return nil
	}
	switch args[0] {
	case "start":
		return cmdStart(shared, out)
	case "new":
		return cmdNew(args[1:], shared, out)
	case "change":
		return cmdChange(args[1:], shared, out)
	case "pipeline":
		return cmdPipeline(args[1:], out)
	case "deploy":
		return cmdDeploy(args[1:], out)
	case "destroy":
		return cmdDestroy(args[1:], out)
	case "approve":
		return cmdApprove(shared, out)
	case "reject":
		return cmdReject(out)
	case "agent":
		return cmdAgent(args[1:], shared, out)
	case "check":
		return cmdCheck(args[1:], out)
	case "serve":
		return cmdServe(args[1:], out)
	case "test":
		return cmdTest(out)
	case "doctor":
		return cmdDoctor(out)
	case "integrations":
		return cmdIntegrations(args[1:], out)
	case "status":
		return cmdStatus(out)
	case "version":
		fmt.Fprintln(out, "tak", version)
		return nil
	case "publish":
		return cmdPublish(args[1:], shared, out)
	case "update":
		return cmdUpdate(args[1:], out)
	default:
		return fmt.Errorf("unknown command %q\n\n%s", args[0], usage)
	}
}

// common flags
type common struct {
	yes    bool
	dryRun bool
}

func (c *common) register(fs *flag.FlagSet) {
	fs.BoolVar(&c.yes, "yes", false, "auto-approve gates (only when TAKSHA_ENV=dev)")
	fs.BoolVar(&c.dryRun, "dry-run", false, "print commands without running them")
}

// approval is set only while `tak approve` re-runs the step it approved.
var approval *gate.Pending

// terminalPrompt is set by the guided start when a person is typing at a real
// terminal; gates then ask yes/no inline instead of waiting for `tak approve`.
var terminalPrompt func(gate.Request) (bool, error)

// gate builds the gate for this invocation. Pending requests and the audit
// log live in .taksha/ under the directory tak was started in.
func (c *common) gate(out io.Writer, args []string) (*gate.Gate, error) {
	if c.yes && os.Getenv("TAKSHA_ENV") != "dev" {
		return nil, errors.New("--yes is only allowed when TAKSHA_ENV=dev")
	}
	root, err := os.Getwd()
	if err != nil {
		return nil, err
	}
	g := &gate.Gate{Out: out, Root: root, Args: args, AutoApprove: c.yes}
	g.Prompt = terminalPrompt
	if approval != nil {
		g = g.WithApproval(approval)
	}
	return g, nil
}

// parse lets flags appear before or after positional arguments.
func parse(fs *flag.FlagSet, args []string) ([]string, error) {
	var pos []string
	for {
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		args = fs.Args()
		if len(args) == 0 {
			return pos, nil
		}
		pos = append(pos, args[0])
		args = args[1:]
	}
}

func cmdNew(args []string, in io.Reader, out io.Writer) error {
	full := append([]string{"new"}, args...)
	fs := flag.NewFlagSet("new", flag.ContinueOnError)
	fs.SetOutput(out)
	var c common
	c.register(fs)
	group := fs.String("group", "com.example", "Java group / base package")
	dir := fs.String("dir", ".", "parent directory for the new service")
	port := fs.Int("port", 8080, "HTTP port")
	owner := fs.String("github", "", "GitHub owner to create the repository under (optional)")
	tmpl := fs.String("template", "spring-boot", "service template")
	featBranch := fs.String("branch", "", "feature branch for the first code (default feature/scaffold-<name>)")
	skipTests := fs.Bool("skip-tests", false, "open the PR without running the tests first")
	prompt := fs.String("prompt", "", "describe the service; an AI coding agent builds it on the feature branch")
	agentName := fs.String("agent", "", "AI coding agent for --prompt: claude (default), gemini, codex, copilot, or a command line")
	local := fs.Bool("local", false, "keep the service on this computer; do not offer to publish it")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) > 1 || (len(pos) == 0 && *prompt == "") {
		return errors.New("usage: tak new <name> [flags], or tak new --prompt \"...\" to name it from the prompt")
	}
	var name string
	if len(pos) == 1 {
		name = pos[0]
	} else {
		if name = naming.Service(*prompt); name == "" {
			return errors.New("could not pick a service name from the prompt; give one: tak new <name> --prompt \"...\"")
		}
		fmt.Fprintln(out, "Service name from your prompt:", name)
	}
	dest := filepath.Join(*dir, name)
	agent.Select(*agentName)
	if *prompt != "" {
		if err := agent.Check(); err != nil {
			return err
		}
	}
	if *featBranch == "" {
		*featBranch = "feature/scaffold-" + name
	}
	if err := gitflow.ValidBranch(*featBranch); err != nil {
		return err
	}
	if err := run.Need("git"); err != nil {
		return err
	}
	r := &run.Runner{Dir: dest, Out: out, DryRun: c.dryRun}
	g, err := c.gate(out, full)
	if err != nil {
		return err
	}
	// With --github, an existing service folder (from an earlier `tak new`,
	// or the approved re-run) is published as it is instead of re-scaffolded.
	if _, err := os.Stat(filepath.Join(dest, ".git")); err == nil && (*owner != "" || *prompt != "") {
		fmt.Fprintf(out, "Using the existing service in %s.\n", dest)
	} else {
		files, err := scaffold.Render(taksha.Templates, "templates/"+*tmpl, dest, scaffold.Options{Name: name, Group: *group, Port: *port})
		if err != nil {
			return err
		}
		fmt.Fprintf(out, "Created %s from the %s template (%d files).\n", dest, *tmpl, len(files))
		// main only gets an empty root commit (a PR needs a base). The code
		// itself goes on a feature branch and reaches main through a PR.
		for _, step := range [][]string{
			{"git", "init", "-b", "main"},
			{"git", "commit", "--allow-empty", "-m", "Initial commit"},
			{"git", "switch", "-c", *featBranch},
			{"git", "add", "."},
			{"git", "commit", "-m", "Scaffold " + name + " with Taksha"},
		} {
			if err := r.Run(step[0], step[1:]...); err != nil {
				return err
			}
		}
	}
	if *prompt != "" {
		if err := codeWithAgent(g, r, out, dest, *prompt, *featBranch, true); err != nil {
			return err
		}
	}
	if *owner == "" {
		if *prompt != "" && !*skipTests {
			tr, err := runTests(dest, out, c.dryRun)
			if err != nil {
				return err
			}
			fmt.Fprintf(out, "\nYour code is ready on %s%s.\n", *featBranch, tr.summary())
		}
		fmt.Fprintf(out, "Local repository ready on branch %s (main has only an empty first commit).\n", *featBranch)
		login := ""
		if !*local && !c.dryRun {
			login = ghLogin()
		}
		later := "tak new " + name
		if *dir != "." {
			later += " --dir " + *dir
		}
		if login == "" {
			login = "<owner>"
		}
		fmt.Fprintf(out, "To publish it and open a PR into main, run: %s --github %s\n", later, login)
		return nil
	}
	if err := run.Need("gh"); err != nil {
		return err
	}
	branch := *featBranch
	if !c.dryRun {
		cur, err := r.Output("git", "rev-parse", "--abbrev-ref", "HEAD")
		if err != nil {
			return err
		}
		if err := gitflow.ValidBranch(cur); err != nil {
			return fmt.Errorf("%s is on %q: %w. Move the code to a feature branch first (git switch -c feature/scaffold-%s)", dest, cur, err, name)
		}
		branch = cur
	}
	repo := *owner + "/" + name

	// 1. Repository: created once. A re-run after `tak approve` finds origin and skips this.
	if _, err := r.Output("git", "remote", "get-url", "origin"); err != nil || c.dryRun {
		if err := g.Ask(gate.Request{
			Step:  "repo",
			Title: "Create a new private GitHub repository named " + repo,
			Details: []string{
				"gh repo create " + repo + " --private --source . --remote origin",
				"git push origin main   (only the empty first commit, as the PR base)",
				"Your code stays on " + branch + " until you approve the PR step",
			},
			Ref: repo,
		}); err != nil {
			return err
		}
		for _, step := range [][]string{
			{"gh", "repo", "create", repo, "--private", "--source", ".", "--remote", "origin"},
			{"git", "push", "origin", "main"},
		} {
			if err := r.Run(step[0], step[1:]...); err != nil {
				return err
			}
		}
		fmt.Fprintf(out, "Created github.com/%s.\n", repo)
	}

	// 2. Build and test locally on the feature branch.
	tr := testResult{Skipped: *skipTests}
	if *skipTests {
		fmt.Fprintln(out, "Skipping tests (--skip-tests).")
	} else if tr, err = runTests(dest, out, c.dryRun); err != nil {
		return err
	}
	fmt.Fprintf(out, "\nYour initial code is ready on %s%s.\n", branch, tr.summary())

	// 3. PR into main, then Taksha's review comment. Merging stays a separate, manual step.
	title := "Scaffold " + name + " with Taksha"
	if err := g.Ask(gate.Request{
		Step:    "pr",
		Title:   "Open a pull request from " + branch + " into main on " + repo,
		Details: append(tr.details(), "git push -u origin "+branch, "gh pr create --base main --head "+branch, "Post Taksha's review comment on the PR"),
		Ref:     repo + ":" + branch,
	}); err != nil {
		return err
	}
	if err := r.Run("git", "push", "-u", "origin", branch); err != nil {
		return err
	}
	url, err := createPR(r, out, "main", branch, title, "First code for "+name+", opened by Taksha.")
	if err != nil {
		return err
	}
	postReview(r, out, dest, url, branch, "main", tr)
	fmt.Fprintf(out, "Next: review the PR, then run `tak change merge <number>` in %s.\n", dest)
	fmt.Fprintf(out, "After that, add CI/CD to it: `tak pipeline` in %s (build, tests, security scan and image release).\n", dest)
	return nil
}

// testResult is what runTests learned, for the PR gate and the review comment.
type testResult struct {
	Cmd      string // "" if no tests ran
	Coverage string
	Skipped  bool
}

func (t testResult) summary() string {
	switch {
	case t.Skipped:
		return " (tests skipped)"
	case t.Cmd == "":
		return " (no tests found to run)"
	case t.Coverage != "":
		return ", tested locally: all tests passed, coverage " + t.Coverage
	default:
		return ", tested locally: all tests passed"
	}
}

func (t testResult) details() []string {
	switch {
	case t.Skipped:
		return []string{"Tests: skipped (--skip-tests)"}
	case t.Cmd == "":
		return []string{"Tests: none found to run"}
	}
	d := []string{"Tests: passed (" + t.Cmd + ")"}
	if t.Coverage != "" {
		d = append(d, "Coverage: "+t.Coverage)
	}
	return d
}

// createPR opens the PR and returns its URL.
func createPR(r *run.Runner, out io.Writer, base, head, title, body string) (string, error) {
	if !r.DryRun {
		// A branch whose PR is still open (say, a pipeline added after the PR)
		// only needs the push that just happened: the PR shows the new commits.
		if open, err := r.Output("gh", "pr", "list", "--head", head, "--base", base, "--state", "open", "--json", "url", "--jq", ".[0].url"); err == nil && strings.HasPrefix(open, "http") {
			fmt.Fprintf(out, "A PR from %s is already open, so it now has the new commits: %s\n", head, open)
			return open, nil
		}
	}
	fmt.Fprintf(out, "$ gh pr create --base %s --head %s --title %q\n", base, head, title)
	if r.DryRun {
		return "", nil
	}
	url, err := r.Output("gh", "pr", "create", "--base", base, "--head", head, "--title", title, "--body", body)
	if err != nil {
		return "", err
	}
	fmt.Fprintln(out, "Opened", url)
	return url, nil
}

// postReview adds Taksha's review comment to the PR. A failure here is
// reported but does not undo the PR.
func postReview(r *run.Runner, out io.Writer, dir, url, branch, base string, tr testResult) {
	if r.DryRun || url == "" {
		return
	}
	g := &run.Runner{Dir: dir, Out: out}
	ref := "origin/" + base
	if _, err := g.Output("git", "rev-parse", "--verify", ref); err != nil {
		ref = base
	}
	names, _ := g.Output("git", "diff", "--name-only", ref+"...HEAD")
	stat, _ := g.Output("git", "diff", "--shortstat", ref+"...HEAD")
	var files []string
	for _, f := range strings.Split(names, "\n") {
		if f != "" {
			files = append(files, f)
		}
	}
	root := dir
	if top, err := g.Output("git", "rev-parse", "--show-toplevel"); err == nil {
		root = top
	}
	body := review.Comment(review.Input{Dir: root, Branch: branch, Base: base, Files: files, Stat: strings.TrimSpace(stat),
		Tests: tr.Cmd, Skipped: tr.Skipped, Coverage: tr.Coverage})
	fmt.Fprintf(out, "$ gh pr comment %s (Taksha review)\n", url)
	if _, err := r.Output("gh", "pr", "comment", url, "--body", body); err != nil {
		fmt.Fprintln(out, "Could not post the review comment:", err)
		return
	}
	fmt.Fprintln(out, "Posted Taksha's review on the PR. A person still reviews and approves it.")
}

func cmdChange(args []string, in io.Reader, out io.Writer) error {
	if len(args) == 0 {
		return errors.New("usage: tak change start|pr|push|merge ...")
	}
	full := append([]string{"change"}, args...)
	sub, args := args[0], args[1:]
	fs := flag.NewFlagSet("change "+sub, flag.ContinueOnError)
	fs.SetOutput(out)
	var c common
	c.register(fs)
	repo := fs.String("repo", "", "repository URL to clone")
	path := fs.String("path", "", "a repository already on this computer (instead of --repo)")
	base := fs.String("base", "", "base branch (with --path: the folder's current branch)")
	branch := fs.String("branch", "", "new feature branch name")
	ticket := fs.String("ticket", "", "ticket id used to suggest a branch name")
	desc := fs.String("desc", "", "short description used to suggest a branch name")
	dir := fs.String("dir", "", "where to clone (default: repo name)")
	title := fs.String("title", "", "pull request title")
	body := fs.String("body", "Opened by Taksha. Review, comment, and approve when ready.", "pull request body")
	skipTests := fs.Bool("skip-tests", false, "open the PR without running the tests first")
	prompt := fs.String("prompt", "", "describe the change; an AI coding agent makes it on the new branch")
	agentName := fs.String("agent", "", "AI coding agent for --prompt: claude (default), gemini, codex, copilot, or a command line")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	g, err := c.gate(out, full)
	if err != nil {
		return err
	}
	f := &gitflow.Flow{R: &run.Runner{Out: out, DryRun: c.dryRun}, G: g}

	switch sub {
	case "start":
		if *path != "" {
			abs, err := filepath.Abs(*path)
			if err != nil {
				return err
			}
			if _, err := os.Stat(filepath.Join(abs, ".git")); err != nil {
				return fmt.Errorf("%s is not a git repository (no .git folder)", abs)
			}
			*path, *dir = abs, abs
			if *base == "" {
				*base = gitflow.CurrentBranch(abs)
			}
			if *base == "" || *base == "HEAD" {
				return errors.New("could not tell the folder's current branch; give --base")
			}
		} else if *repo == "" || *base == "" {
			return errors.New("give --repo and --base to clone a repository, or --path for one already on this computer")
		}
		agent.Select(*agentName)
		if *prompt != "" {
			if err := agent.Check(); err != nil {
				return err
			}
		}
		if *branch == "" {
			if *desc == "" && *prompt != "" {
				*desc = *prompt
			}
			if *desc == "" && *ticket == "" {
				return errors.New("give --branch, or --prompt, --desc or --ticket to get a suggested name")
			}
			*branch = gitflow.SuggestBranch(*ticket, *desc)
			fmt.Fprintln(out, "Suggested branch:", *branch)
		}
		if *dir == "" {
			*dir = strings.TrimSuffix(filepath.Base(*repo), ".git")
		}
		if err := run.Need("git"); err != nil {
			return err
		}
		if *path != "" {
			err = f.StartLocal(*path, *base, *branch)
		} else {
			err = f.Start(*repo, *base, *branch, *dir)
		}
		if err != nil {
			return err
		}
		publish := ""
		if *path != "" && !c.dryRun && !gitflow.HasRemote(*path) {
			publish = fmt.Sprintf("\n%s is not on GitHub yet, so there is no PR to open. To publish it as a private repo and open a PR (tak checks your GitHub sign-in and asks you first):\n  tak publish --path %s\n", *path, *path)
		}
		if *prompt == "" {
			if publish != "" {
				fmt.Fprintf(out, "Ready: make your changes in %s on %s and run `tak test`.%s", *dir, *branch, publish)
				return nil
			}
			fmt.Fprintf(out, "Ready: make your changes in %s, run the tests, then `tak change pr --base %s --title ...`.\n", *dir, *base)
			return nil
		}
		r := &run.Runner{Dir: *dir, Out: out, DryRun: c.dryRun}
		if err := codeWithAgent(g, r, out, *dir, *prompt, *branch, false); err != nil {
			return err
		}
		if !*skipTests {
			tr, err := runTests(*dir, out, c.dryRun)
			if err != nil {
				return err
			}
			fmt.Fprintf(out, "\nYour change is ready on %s%s.\n", *branch, tr.summary())
		}
		if publish != "" {
			fmt.Fprintf(out, "Look at the change with `git show` in %s.%s", *dir, publish)
			return nil
		}
		fmt.Fprintf(out, "Next: cd %s, look at the change (git show), then `tak change pr --base %s --title ...`.\n", *dir, *base)
		return nil
	case "pr":
		if *base == "" || *title == "" {
			return errors.New("--base and --title are required")
		}
		if err := run.Need("git", "gh"); err != nil {
			return err
		}
		if !c.dryRun {
			if cur := gitflow.CurrentBranch("."); cur != "" && gitflow.ValidBranch(cur) == nil {
				if why := gitflow.NothingToPR(".", *base, cur); why != "" {
					return errors.New(why)
				}
			}
		}
		tr := testResult{Skipped: *skipTests}
		if *skipTests {
			fmt.Fprintln(out, "Skipping tests (--skip-tests). Say so in the PR description.")
		} else if tr, err = runTests(".", out, c.dryRun); err != nil {
			return err
		}
		branch, err := f.PushForPR(*base, tr.details())
		if err != nil {
			return err
		}
		url, err := createPR(f.R, out, *base, branch, *title, *body)
		if err != nil {
			return err
		}
		postReview(f.R, out, ".", url, branch, *base, tr)
		return nil
	case "push":
		if err := run.Need("git"); err != nil {
			return err
		}
		tr := testResult{Skipped: *skipTests}
		if *skipTests {
			fmt.Fprintln(out, "Skipping tests (--skip-tests).")
		} else if tr, err = runTests(".", out, c.dryRun); err != nil {
			return err
		}
		branch, err := f.PushOnly(tr.details())
		if err != nil {
			return err
		}
		fmt.Fprintf(out, "Pushed %s. No pull request was opened; `tak change pr --base <branch> --title ...` opens one later.\n", branch)
		return nil
	case "merge":
		if len(pos) != 1 {
			return errors.New("usage: tak change merge <pr-number>")
		}
		if err := run.Need("gh"); err != nil {
			return err
		}
		if err := f.Merge(pos[0]); err != nil {
			return err
		}
		if !c.dryRun {
			afterMerge(f.R, out, pos[0])
		}
		return nil
	default:
		return fmt.Errorf("unknown change step %q (use start, pr, push or merge)", sub)
	}
}

// afterMerge brings this folder up to date once a PR is merged: when it is
// still on the PR's (now deleted) branch with nothing uncommitted, it moves
// to the PR's base and pulls, so the next change starts from what was merged.
func afterMerge(r *run.Runner, out io.Writer, pr string) {
	q := &run.Runner{Dir: r.Dir}
	head, _ := q.Output("gh", "pr", "view", pr, "--json", "headRefName", "--jq", ".headRefName")
	base, _ := q.Output("gh", "pr", "view", pr, "--json", "baseRefName", "--jq", ".baseRefName")
	cur, _ := q.Output("git", "rev-parse", "--abbrev-ref", "HEAD")
	fmt.Fprintf(out, "Merged PR %s.\n", pr)
	if base != "" && cur == head && cur != base {
		if st, err := q.Output("git", "status", "--porcelain", "--", ".", ":!.taksha"); err == nil && st == "" {
			if r.Run("git", "switch", base) == nil && r.Run("git", "pull", "--ff-only", "origin", base) == nil {
				fmt.Fprintf(out, "This folder is now on %s with the merged code (%s stays here until you delete it).\n", base, cur)
			}
		}
	}
	fmt.Fprintln(out, "Next: once the release workflow has built the image, `tak deploy` (it stops at the apply gate with the cost); for the next change, `tak`.")
}

func cmdApprove(in *bufio.Reader, out io.Writer) error {
	root, err := os.Getwd()
	if err != nil {
		return err
	}
	p, err := gate.Load(root)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "Approving %s: %s\n", p.Request.Step, p.Request.Title)
	typed := ""
	if p.Request.Confirm != "" {
		fmt.Fprintf(out, "This cannot be undone. Type %q to confirm: ", p.Request.Confirm)
		line, _ := in.ReadString('\n')
		typed = strings.TrimSpace(line)
	}
	p, err = gate.Approve(root, typed)
	if err != nil {
		return err
	}
	if err := os.Chdir(p.Dir); err != nil {
		return err
	}
	approval = p
	defer func() { approval = nil }()
	return runCLI(p.Args, in, out)
}

func cmdReject(out io.Writer) error {
	root, err := os.Getwd()
	if err != nil {
		return err
	}
	p, err := gate.Reject(root)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "Rejected %s: %s. Nothing was changed.\n", p.Request.Step, p.Request.Title)
	return nil
}

// runTests builds and tests the repo in the current directory. An unknown
// build setup is reported, not treated as a failure.
// testEnv is extra environment for the test run: set only by `tak check`.
var testEnv []string

func runTests(dir string, out io.Writer, dryRun bool) (testResult, error) {
	p, ok := project.Detect(dir)
	if !ok {
		fmt.Fprintln(out, "No known build tool found here, so no tests were run.")
		return testResult{}, nil
	}
	cmdline := strings.Join(p.Test, " ")
	fmt.Fprintf(out, "Detected a %s project. Running its tests:\n$ %s\n", p.Kind, cmdline)
	if err := run.Need(p.Test[0]); err != nil && !strings.HasPrefix(p.Test[0], "./") {
		return testResult{}, fmt.Errorf("%w; install it, or use --skip-tests", err)
	}
	if dryRun {
		return testResult{Cmd: cmdline}, nil
	}
	var buf bytes.Buffer
	cmd := exec.Command(p.Test[0], p.Test[1:]...)
	cmd.Dir = dir
	if len(testEnv) > 0 {
		cmd.Env = append(os.Environ(), testEnv...)
	}
	w := io.MultiWriter(out, &buf)
	cmd.Stdout, cmd.Stderr = w, w
	if err := cmd.Run(); err != nil {
		return testResult{}, fmt.Errorf("tests failed (%s); fix them before opening a PR", cmdline)
	}
	tr := testResult{Cmd: cmdline, Coverage: project.Coverage(dir, p, buf.String())}
	if tr.Coverage != "" {
		fmt.Fprintln(out, "Tests passed. Coverage:", tr.Coverage)
	} else {
		fmt.Fprintln(out, "Tests passed.")
	}
	return tr, nil
}

func cmdTest(out io.Writer) error {
	if _, ok := project.Detect("."); !ok {
		return errors.New("no known build tool found here (looked for Maven, Gradle, Go, npm/yarn/pnpm, Python, Rust and a Makefile test target)")
	}
	_, err := runTests(".", out, false)
	return err
}

func cmdStatus(out io.Writer) error {
	r := &run.Runner{Out: out}
	if b, err := r.Output("git", "rev-parse", "--abbrev-ref", "HEAD"); err == nil {
		fmt.Fprintln(out, "Branch:", b)
	} else {
		fmt.Fprintln(out, "Not inside a git repository.")
	}
	if pr, err := r.Output("gh", "pr", "view", "--json", "number,state,reviewDecision", "--jq", `"PR #\(.number): \(.state), review \(.reviewDecision)"`); err == nil && pr != "" {
		fmt.Fprintln(out, pr)
	}
	if p, ok := project.Detect("."); ok {
		fmt.Fprintf(out, "Project: %s (tests: %s)\n", p.Kind, strings.Join(p.Test, " "))
	}
	if p, err := gate.Load("."); err == nil {
		fmt.Fprintf(out, "Waiting for approval: %s: %s (run `tak approve` or `tak reject`)\n", p.Request.Step, p.Request.Title)
	}
	data, err := os.ReadFile(filepath.Join(audit.Dir, "log.jsonl"))
	if err != nil {
		fmt.Fprintln(out, "No gate decisions recorded here yet.")
		return nil
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) > 5 {
		lines = lines[len(lines)-5:]
	}
	fmt.Fprintln(out, "Last gate decisions:")
	for _, l := range lines {
		fmt.Fprintln(out, " ", l)
	}
	return nil
}

func cmdDoctor(out io.Writer) error {
	findTool("gh") // installed in a terminal opened earlier: still found
	dir, err := os.Getwd()
	if err != nil {
		return err
	}
	fmt.Fprintln(out, "tak doctor: checking what tak needs here.")
	if n := doctor.Report(out, doctor.Run(doctor.System(dir))); n > 0 {
		return fmt.Errorf("%d required check(s) failed", n)
	}
	return nil
}

// codeWithAgent stops at the code gate, then lets the AI coding agent turn the
// prompt into code in dir and commits the result on the feature branch. A
// re-run (after a later gate is approved) finds the commit and skips this.
func codeWithAgent(g *gate.Gate, r *run.Runner, out io.Writer, dir, prompt, branch string, newService bool) error {
	id := agent.ID(prompt)
	if !r.DryRun {
		if log, _ := r.Output("git", "log", "--format=%B", "-n", "50"); strings.Contains(log, agent.Trailer+": "+id) {
			fmt.Fprintf(out, "The code for this prompt is already on %s.\n", branch)
			return nil
		}
	}
	if err := agent.Check(); err != nil {
		return err
	}
	kind, testCmd := "", ""
	if p, ok := project.Detect(dir); ok {
		kind, testCmd = p.Kind, strings.Join(p.Test, " ")
	}
	if err := g.Ask(gate.Request{
		Step:  "code",
		Title: "Let " + agent.Name() + " write code for your prompt in " + dir + " on " + branch,
		Details: []string{
			"Prompt: " + agent.Subject(prompt),
			"The agent may only edit files in " + dir + "; it cannot push, open PRs or merge",
			"Taksha commits the result on " + branch + "; nothing leaves your machine at this step",
		},
		Ref: dir + ":" + id,
	}); err != nil {
		return err
	}
	if r.DryRun {
		fmt.Fprintf(out, "$ %s (coding agent) in %s\n", agent.Name(), dir)
		return nil
	}
	before, _ := r.Output("git", "rev-parse", "HEAD")
	fmt.Fprintf(out, "\n%s is writing the code. This can take a few minutes.\n", agent.Name())
	if err := agent.Run(dir, agent.Instructions(prompt, kind, branch, testCmd, newService), out); err != nil {
		return err
	}
	if cur, _ := r.Output("git", "rev-parse", "--abbrev-ref", "HEAD"); cur != branch {
		return fmt.Errorf("the agent left %s on %q instead of %s; check it before going on", dir, cur, branch)
	}
	if err := r.Run("git", "add", "-A"); err != nil {
		return err
	}
	dirty, _ := r.Output("git", "status", "--porcelain")
	after, _ := r.Output("git", "rev-parse", "HEAD")
	msg := []string{"commit", "-m", agent.Subject(prompt), "-m", prompt, "-m", agent.Trailer + ": " + id}
	switch {
	case dirty != "":
	case after != before: // the agent committed its own work; mark it
		msg = append(msg, "--allow-empty")
	default:
		return errors.New("the coding agent made no changes; try a clearer prompt")
	}
	if err := r.Run("git", msg...); err != nil {
		return err
	}
	stat, _ := r.Output("git", "diff", "--shortstat", before+"..HEAD")
	fmt.Fprintf(out, "Committed the agent's work on %s: %s\n", branch, strings.TrimSpace(stat))
	return nil
}
