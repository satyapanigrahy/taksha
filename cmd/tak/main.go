// Command tak is the Taksha CLI: it takes a service from code to cloud,
// stopping at a human approval gate before every change that matters.
package main

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/satyapanigrahy/taksha"
	"github.com/satyapanigrahy/taksha/internal/audit"
	"github.com/satyapanigrahy/taksha/internal/gate"
	"github.com/satyapanigrahy/taksha/internal/gitflow"
	"github.com/satyapanigrahy/taksha/internal/run"
	"github.com/satyapanigrahy/taksha/internal/scaffold"
)

var version = "0.1.0-dev"

const usage = `tak: take a service from code to cloud, with your approval at every gate.

Usage:
  tak new <name> [--group com.example] [--dir .] [--port 8080] [--github <owner>]
  tak change start --repo <url> --base <branch> [--branch <name> | --ticket <id> --desc <text>]
  tak change pr --base <branch> --title <text> [--body <text>]
  tak change merge <pr-number>
  tak pipeline        (phase 2)
  tak deploy          (phase 3)
  tak status
  tak version

Approve a gate by typing "approve" (or your own word via TAKSHA_APPROVE_WORD).
Anything else stops the step. Destroy asks you to type the service name.
--yes skips gates (except destroy) only when TAKSHA_ENV=dev.
`

func main() {
	if err := runCLI(os.Args[1:], os.Stdin, os.Stdout); err != nil {
		if errors.Is(err, gate.ErrDeclined) {
			os.Exit(3)
		}
		fmt.Fprintln(os.Stderr, "tak:", err)
		os.Exit(1)
	}
}

func runCLI(args []string, in io.Reader, out io.Writer) error {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" || args[0] == "help" {
		fmt.Fprint(out, usage)
		return nil
	}
	shared := bufio.NewReader(in)
	switch args[0] {
	case "new":
		return cmdNew(args[1:], shared, out)
	case "change":
		return cmdChange(args[1:], shared, out)
	case "pipeline":
		fmt.Fprintln(out, "tak pipeline arrives in phase 2: generate GitHub Actions for new services, run and report for existing ones.")
		return nil
	case "deploy":
		fmt.Fprintln(out, "tak deploy arrives in phase 3: AWS ECS Fargate, Azure Container Apps or GCP Cloud Run via Terraform.")
		return nil
	case "status":
		return cmdStatus(out)
	case "version":
		fmt.Fprintln(out, "tak", version)
		return nil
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

func (c *common) gate(in io.Reader, out io.Writer, root string) (*gate.Gate, error) {
	if c.yes && os.Getenv("TAKSHA_ENV") != "dev" {
		return nil, errors.New("--yes is only allowed when TAKSHA_ENV=dev")
	}
	return &gate.Gate{In: in, Out: out, Root: root, AutoApprove: c.yes}, nil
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
	fs := flag.NewFlagSet("new", flag.ContinueOnError)
	fs.SetOutput(out)
	var c common
	c.register(fs)
	group := fs.String("group", "com.example", "Java group / base package")
	dir := fs.String("dir", ".", "parent directory for the new service")
	port := fs.Int("port", 8080, "HTTP port")
	owner := fs.String("github", "", "GitHub owner to create the repository under (optional)")
	tmpl := fs.String("template", "spring-boot", "service template")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return errors.New("usage: tak new <name> [flags]")
	}
	name := pos[0]
	dest := filepath.Join(*dir, name)
	files, err := scaffold.Render(taksha.Templates, "templates/"+*tmpl, dest, scaffold.Options{Name: name, Group: *group, Port: *port})
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "Created %s from the %s template (%d files).\n", dest, *tmpl, len(files))

	r := &run.Runner{Dir: dest, Out: out, DryRun: c.dryRun}
	if err := run.Need("git"); err != nil {
		return err
	}
	for _, step := range [][]string{
		{"git", "init", "-b", "main"},
		{"git", "add", "."},
		{"git", "commit", "-m", "Scaffold " + name + " with Taksha"},
	} {
		if err := r.Run(step[0], step[1:]...); err != nil {
			return err
		}
	}
	if *owner == "" {
		fmt.Fprintln(out, "Local repository ready. Re-run with --github <owner> to publish it, or push it yourself.")
		return nil
	}
	if err := run.Need("gh"); err != nil {
		return err
	}
	g, err := c.gate(in, out, dest)
	if err != nil {
		return err
	}
	full := *owner + "/" + name
	if err := g.Ask(gate.Request{
		Step:    "repo",
		Title:   "Create private GitHub repository " + full + " and push main",
		Details: []string{"gh repo create " + full + " --private --source . --push"},
	}); err != nil {
		return err
	}
	return r.Run("gh", "repo", "create", full, "--private", "--source", ".", "--push")
}

func cmdChange(args []string, in io.Reader, out io.Writer) error {
	if len(args) == 0 {
		return errors.New("usage: tak change start|pr|merge ...")
	}
	sub, args := args[0], args[1:]
	fs := flag.NewFlagSet("change "+sub, flag.ContinueOnError)
	fs.SetOutput(out)
	var c common
	c.register(fs)
	repo := fs.String("repo", "", "repository URL to clone")
	base := fs.String("base", "", "base branch")
	branch := fs.String("branch", "", "new feature branch name")
	ticket := fs.String("ticket", "", "ticket id used to suggest a branch name")
	desc := fs.String("desc", "", "short description used to suggest a branch name")
	dir := fs.String("dir", "", "where to clone (default: repo name)")
	title := fs.String("title", "", "pull request title")
	body := fs.String("body", "Opened by Taksha. Review, comment, and approve when ready.", "pull request body")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	root, _ := os.Getwd()
	g, err := c.gate(in, out, root)
	if err != nil {
		return err
	}
	f := &gitflow.Flow{R: &run.Runner{Out: out, DryRun: c.dryRun}, G: g}

	switch sub {
	case "start":
		if *repo == "" || *base == "" {
			return errors.New("--repo and --base are required")
		}
		if *branch == "" {
			if *desc == "" {
				return errors.New("give --branch, or --desc (and optionally --ticket) to get a suggested name")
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
		g.Root = *dir
		if err := f.Start(*repo, *base, *branch, *dir); err != nil {
			return err
		}
		fmt.Fprintf(out, "Ready: make your changes in %s, run the tests, then `tak change pr --base %s --title ...`.\n", *dir, *base)
		return nil
	case "pr":
		if *base == "" || *title == "" {
			return errors.New("--base and --title are required")
		}
		if err := run.Need("git", "gh"); err != nil {
			return err
		}
		return f.OpenPR(*base, *title, *body)
	case "merge":
		if len(pos) != 1 {
			return errors.New("usage: tak change merge <pr-number>")
		}
		if err := run.Need("gh"); err != nil {
			return err
		}
		return f.Merge(pos[0])
	default:
		return fmt.Errorf("unknown change step %q (use start, pr or merge)", sub)
	}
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
