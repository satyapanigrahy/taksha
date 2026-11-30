package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/satyapanigrahy/taksha/internal/gate"
	"github.com/satyapanigrahy/taksha/internal/gitflow"
	"github.com/satyapanigrahy/taksha/internal/pipeline"
	"github.com/satyapanigrahy/taksha/internal/project"
	"github.com/satyapanigrahy/taksha/internal/run"
)

// cmdPipeline generates CI/CD workflows for the repo in the current folder
// and commits them on a feature branch, after the pipeline gate.
func cmdPipeline(args []string, out io.Writer) error {
	if len(args) > 0 && args[0] == "status" {
		return cmdPipelineStatus(args[1:], out)
	}
	full := append([]string{"pipeline"}, args...)
	fs := flag.NewFlagSet("pipeline", flag.ContinueOnError)
	fs.SetOutput(out)
	var c common
	c.register(fs)
	base := fs.String("base", "main", "branch that PRs go into and releases come from")
	branch := fs.String("branch", "feature/taksha-pipeline", "feature branch for the pipeline when you are on a protected branch")
	only := fs.String("only", "", "parts to generate, comma separated: ci, security, release (default all)")
	force := fs.Bool("force", false, "replace taksha-*.yml files, and add them even if another workflow does the same job")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) > 0 {
		return errors.New("usage: tak pipeline [--base main] [--only ci,security,release] [--force], or tak pipeline status")
	}
	dir, err := os.Getwd()
	if err != nil {
		return err
	}
	if _, err := os.Stat(filepath.Join(dir, ".git")); err != nil {
		return errors.New("run tak pipeline in the root of a git repository")
	}
	p, ok := project.Detect(dir)
	if !ok {
		return errors.New("could not tell how this repo is built (looked for Maven, Gradle, Go, npm, Python, Rust and a Makefile test target)")
	}
	set, err := pipeline.ParseOnly(*only)
	if err != nil {
		return err
	}
	files, err := pipeline.Generate(dir, p, *base, set, *force)
	if err != nil {
		return err
	}

	fmt.Fprintf(out, "Detected a %s project (tests: %s).\n", p.Kind, strings.Join(p.Test, " "))
	var write []pipeline.File
	h := sha256.New()
	for _, f := range files {
		if f.Skip != "" {
			fmt.Fprintf(out, "  skip  %s: %s\n", f.Path, f.Skip)
			continue
		}
		fmt.Fprintf(out, "  add   %s: %s\n", f.Path, f.Purpose)
		write = append(write, f)
		h.Write([]byte(f.Path + "\n" + f.Content))
	}
	if len(write) == 0 {
		fmt.Fprintln(out, "Nothing to add: the pipeline is already in place.")
		return nil
	}

	git := &run.Runner{Dir: dir, Out: out}
	cur, err := git.Output("git", "rev-parse", "--abbrev-ref", "HEAD")
	if err != nil {
		return err
	}
	target, create := cur, false
	if gitflow.Protected[cur] || cur == *base || cur == "HEAD" {
		target, create = *branch, true
	}
	if err := gitflow.ValidBranch(target); err != nil {
		return err
	}

	g, err := c.gate(out, full)
	if err != nil {
		return err
	}
	var details []string
	if create {
		details = append(details, "git switch -c "+target+" (you are on "+cur+", which is never worked on directly)")
	}
	var paths []string
	for _, f := range write {
		details = append(details, "write "+f.Path+": "+f.Purpose)
		paths = append(paths, f.Path)
	}
	details = append(details, "git commit the workflows on "+target+" (nothing is pushed)")
	if err := g.Ask(gate.Request{
		Step:    "pipeline",
		Title:   fmt.Sprintf("Add %d CI/CD workflow(s) on %s", len(write), target),
		Ref:     target + "@" + hex.EncodeToString(h.Sum(nil))[:12],
		Details: details,
	}); err != nil {
		return err
	}

	r := &run.Runner{Dir: dir, Out: out, DryRun: c.dryRun}
	if create {
		if _, err := git.Output("git", "rev-parse", "--verify", "--quiet", "refs/heads/"+target); err == nil {
			err = r.Run("git", "switch", target)
			if err != nil {
				return err
			}
		} else if err := r.Run("git", "switch", "-c", target); err != nil {
			return err
		}
	}
	for _, f := range write {
		fmt.Fprintf(out, "write %s\n", f.Path)
		if c.dryRun {
			continue
		}
		if err := os.MkdirAll(filepath.Join(dir, pipeline.Dir), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(dir, f.Path), []byte(f.Content), 0o644); err != nil {
			return err
		}
	}
	if err := r.Run("git", append([]string{"add", "--"}, paths...)...); err != nil {
		return err
	}
	msg := "Add Taksha CI/CD pipeline\n\n"
	for _, f := range write {
		msg += "- " + f.Path + ": " + f.Purpose + "\n"
	}
	if err := r.Run("git", "commit", "-m", msg); err != nil {
		return err
	}
	fmt.Fprintf(out, "\nCommitted the pipeline on %s. Nothing was pushed.\n", target)
	fmt.Fprintf(out, "Next: tak change pr --base %s --title \"Add CI/CD pipeline\"   (stops at the pr gate)\n", *base)
	fmt.Fprintln(out, "After the PR is open: tak pipeline status   (shows the runs and why any failed)")
	return nil
}

type ghRun struct {
	ID         int64  `json:"databaseId"`
	Workflow   string `json:"workflowName"`
	Status     string `json:"status"`
	Conclusion string `json:"conclusion"`
	URL        string `json:"url"`
	Branch     string `json:"headBranch"`
	Event      string `json:"event"`
}

// cmdPipelineStatus shows the latest workflow runs for a branch and, for
// each failed workflow, the end of the failing step's log. It only reads.
func cmdPipelineStatus(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("pipeline status", flag.ContinueOnError)
	fs.SetOutput(out)
	branch := fs.String("branch", "", "branch to report on (default: the current branch)")
	limit := fs.Int("limit", 10, "how many recent runs to look at")
	lines := fs.Int("lines", 30, "log lines to show for each failure")
	if _, err := parse(fs, args); err != nil {
		return err
	}
	if err := run.Need("gh"); err != nil {
		return errors.New("tak pipeline status needs the GitHub CLI: https://cli.github.com, then gh auth login")
	}
	r := &run.Runner{Out: out}
	if *branch == "" {
		b, err := r.Output("git", "rev-parse", "--abbrev-ref", "HEAD")
		if err != nil {
			return errors.New("run it inside a git repository, or pass --branch")
		}
		*branch = b
	}
	raw, err := r.Output("gh", "run", "list", "--branch", *branch, "--limit", fmt.Sprint(*limit),
		"--json", "databaseId,workflowName,status,conclusion,url,headBranch,event")
	if err != nil {
		return err
	}
	var runs []ghRun
	if err := json.Unmarshal([]byte(raw), &runs); err != nil {
		return fmt.Errorf("could not read gh run list output: %w", err)
	}
	if len(runs) == 0 {
		fmt.Fprintf(out, "No workflow runs on %s yet. Push the branch or open the PR to start them.\n", *branch)
		return nil
	}
	// gh lists newest first; keep the latest run of each workflow.
	seen := map[string]bool{}
	var latest []ghRun
	for _, x := range runs {
		if !seen[x.Workflow] {
			seen[x.Workflow] = true
			latest = append(latest, x)
		}
	}
	fmt.Fprintf(out, "Latest runs on %s:\n", *branch)
	failed := 0
	for _, x := range latest {
		state := x.Conclusion
		if x.Status != "completed" {
			state = x.Status
		}
		mark := "ok  "
		switch {
		case x.Status != "completed":
			mark = "... "
		case x.Conclusion == "failure" || x.Conclusion == "timed_out" || x.Conclusion == "startup_failure":
			mark, failed = "FAIL", failed+1
		case x.Conclusion == "skipped" || x.Conclusion == "cancelled" || x.Conclusion == "neutral":
			mark = "skip"
		}
		fmt.Fprintf(out, "  %s %-24s %-11s %s\n", mark, x.Workflow, state, x.URL)
	}
	for _, x := range latest {
		if x.Status != "completed" || !(x.Conclusion == "failure" || x.Conclusion == "timed_out") {
			continue
		}
		fmt.Fprintf(out, "\n== %s failed: last %d log lines of the failing step ==\n", x.Workflow, *lines)
		log, err := r.Output("gh", "run", "view", fmt.Sprint(x.ID), "--log-failed")
		if err != nil {
			fmt.Fprintf(out, "(could not read the log: %v)\n", err)
			continue
		}
		ls := strings.Split(log, "\n")
		if len(ls) > *lines {
			ls = ls[len(ls)-*lines:]
		}
		fmt.Fprintln(out, strings.Join(ls, "\n"))
		if hint := failureHint(log); hint != "" {
			fmt.Fprintln(out, "Hint: "+hint)
		}
	}
	if failed > 0 {
		return fmt.Errorf("%d workflow(s) failed on %s", failed, *branch)
	}
	return nil
}

// failureHint recognises a few common CI failures and says what to do.
func failureHint(log string) string {
	l := strings.ToLower(log)
	switch {
	case strings.Contains(l, "tests run:") && strings.Contains(l, "failures:") || strings.Contains(l, "--- fail") || strings.Contains(l, "failed tests"):
		return "a test failed; run `tak test` locally to reproduce it, fix it on this branch and push again."
	case strings.Contains(l, "denied: permission_denied") || strings.Contains(l, "403 forbidden"):
		return "the workflow could not push the image; check Settings > Actions > General > Workflow permissions allows read and write, or the package's access settings."
	case strings.Contains(l, "advanced security must be enabled") || strings.Contains(l, "code scanning is not enabled"):
		return "code scanning needs a public repo or GitHub Advanced Security; delete taksha-security.yml or make the repo public."
	case strings.Contains(l, "could not resolve dependencies") || strings.Contains(l, "npm err! code e404") || strings.Contains(l, "no matching distribution"):
		return "a dependency could not be downloaded; check its name and version, and any private registry credentials."
	case strings.Contains(l, "gofmt") || strings.Contains(l, "spotless") || strings.Contains(l, "prettier") || strings.Contains(l, "lint"):
		return "a format or lint check failed; run the formatter locally and commit the result."
	}
	return ""
}
