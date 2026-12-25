// Package gitflow wraps the git and gh steps Taksha takes on a repository.
// It never pushes to a protected base branch and never merges without a gate.
package gitflow

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/satyapanigrahy/taksha/internal/gate"
	"github.com/satyapanigrahy/taksha/internal/naming"
	"github.com/satyapanigrahy/taksha/internal/run"
)

var branchRe = regexp.MustCompile(`^[A-Za-z0-9._/-]+$`)

// Protected lists branch names Taksha refuses to push to directly.
var Protected = map[string]bool{"main": true, "master": true, "develop": true, "dev": true, "development": true, "release": true}

// ValidBranch reports whether name is a safe, non-protected branch name.
func ValidBranch(name string) error {
	if name == "" || !branchRe.MatchString(name) || strings.Contains(name, "..") || strings.HasPrefix(name, "-") {
		return fmt.Errorf("invalid branch name %q", name)
	}
	if Protected[name] {
		return fmt.Errorf("refusing to work directly on protected branch %q; pick a feature branch", name)
	}
	return nil
}

// ValidPR is the hook for a pull request: the branch must be a safe feature
// branch, the base must be a plain branch name, and they must differ.
func ValidPR(head, base string) error {
	if err := ValidBranch(head); err != nil {
		return err
	}
	if base == "" || !branchRe.MatchString(base) || strings.Contains(base, "..") || strings.HasPrefix(base, "-") {
		return fmt.Errorf("invalid base branch %q", base)
	}
	if head == base {
		return fmt.Errorf("a pull request needs two different branches; %q is both the source and the target", head)
	}
	return nil
}

// SuggestBranch builds feature/<ticket>-<key words> from free text.
func SuggestBranch(ticket, desc string) string { return naming.Branch(ticket, desc) }

// Flow drives one repository.
type Flow struct {
	R *run.Runner
	G *gate.Gate
}

// Start clones repo at base into dir and creates branch, after a gate.
func (f *Flow) Start(repo, base, branch, dir string) error {
	if err := ValidBranch(branch); err != nil {
		return err
	}
	// Already done (a later gate in the same command was approved): reuse it.
	if !f.R.DryRun {
		probe := &run.Runner{Dir: dir, Out: f.R.Out}
		if cur, err := probe.Output("git", "rev-parse", "--abbrev-ref", "HEAD"); err == nil && cur == branch {
			fmt.Fprintf(f.R.Out, "Using %s, already on %s.\n", dir, branch)
			return nil
		}
	}
	if err := f.G.Ask(gate.Request{
		Step:  "branch",
		Title: fmt.Sprintf("Clone %s at %s and create branch %s", repo, base, branch),
		Ref:   repo + "@" + branch,
		Details: []string{
			"git clone --branch " + base + " " + repo + " " + dir,
			"git switch -c " + branch,
		},
	}); err != nil {
		return err
	}
	if err := f.R.Run("git", "clone", "--branch", base, repo, dir); err != nil {
		return err
	}
	f.R.Dir = dir
	return f.R.Run("git", "switch", "-c", branch)
}

// StartLocal creates branch from base in a repository already on this
// computer, after a gate. Uncommitted work stops it, so nothing is lost.
func (f *Flow) StartLocal(dir, base, branch string) error {
	if err := ValidBranch(branch); err != nil {
		return err
	}
	probe := &run.Runner{Dir: dir, Out: f.R.Out}
	if !f.R.DryRun {
		if cur, err := probe.Output("git", "rev-parse", "--abbrev-ref", "HEAD"); err != nil {
			return fmt.Errorf("%s is not a git repository: %w", dir, err)
		} else if cur == branch {
			fmt.Fprintf(f.R.Out, "Using %s, already on %s.\n", dir, branch)
			f.R.Dir = dir
			return nil
		}
		if st, err := probe.Output("git", "status", "--porcelain"); err != nil {
			return err
		} else if st != "" {
			return fmt.Errorf("%s has uncommitted changes; commit or stash them first, then run this again", dir)
		}
	}
	if err := f.G.Ask(gate.Request{
		Step:    "branch",
		Title:   fmt.Sprintf("Create branch %s from %s in %s", branch, base, dir),
		Ref:     dir + "@" + branch,
		Details: []string{"cd " + dir, "git switch -c " + branch + " " + base},
	}); err != nil {
		return err
	}
	f.R.Dir = dir
	return f.R.Run("git", "switch", "-c", branch, base)
}

// CurrentBranch is the branch checked out in dir, or "".
func CurrentBranch(dir string) string {
	cur, err := (&run.Runner{Dir: dir}).Output("git", "rev-parse", "--abbrev-ref", "HEAD")
	if err != nil {
		return ""
	}
	return cur
}

// HasRemote reports whether dir has an origin to push to.
func HasRemote(dir string) bool {
	_, err := (&run.Runner{Dir: dir}).Output("git", "remote", "get-url", "origin")
	return err == nil
}

// NothingToPR explains why branch has nothing for a pull request into base,
// or returns "" when it has. It compares with the base on GitHub (fetched
// first, so a stale local base does not hide it) and counts a branch whose
// files match the base, such as one already squash-merged, as nothing new.
func NothingToPR(dir, base, branch string) string {
	q := &run.Runner{Dir: dir}
	q.Output("git", "fetch", "-q", "origin", base)
	ref := "origin/" + base
	if _, err := q.Output("git", "rev-parse", "--verify", "-q", ref); err != nil {
		ref = base
		if _, err := q.Output("git", "rev-parse", "--verify", "-q", ref); err != nil {
			return "" // no base to compare with; let gh decide
		}
	}
	n, err := q.Output("git", "rev-list", "--count", ref+".."+branch)
	if err != nil {
		return ""
	}
	if n != "0" {
		if _, err := q.Output("git", "diff", "--quiet", ref, branch, "--", ".", ":!.taksha"); err != nil {
			return "" // there are changes
		}
	}
	msg := fmt.Sprintf("There is nothing to open a pull request for: %s has no changes compared with %s", branch, base)
	if n != "0" {
		msg += " (its changes are already in " + base + ")"
	}
	if st, err := q.Output("git", "status", "--porcelain", "--", ".", ":!.taksha"); err == nil && st != "" {
		return msg + ".\nYou have changes that are not committed yet. Commit them on " + branch + " (git add -A, then git commit -m \"...\"), then run this again."
	}
	return msg + ".\nMake your change on " + branch + " and commit it (git add -A, then git commit -m \"...\"), then run this again. Nothing was pushed."
}

// OpenPR pushes the current branch and opens a pull request against base.
// PushForPR stops at the pr gate, then pushes the current feature branch.
// It returns the branch so the caller can open the PR.
func (f *Flow) PushForPR(base string, details []string) (string, error) {
	branch, err := f.R.Output("git", "rev-parse", "--abbrev-ref", "HEAD")
	if err != nil {
		return "", err
	}
	if !f.R.DryRun {
		if err := ValidPR(branch, base); err != nil {
			return "", err
		}
	}
	if err := f.G.Ask(gate.Request{
		Step:    "pr",
		Title:   "Open a pull request from " + branch + " into " + base,
		Details: append(details, "git push -u origin "+branch, "gh pr create --base "+base, "Post Taksha's review comment on the PR"),
		Ref:     branch + "->" + base,
	}); err != nil {
		return "", err
	}
	return branch, f.R.Run("git", "push", "-u", "origin", branch)
}

// PushOnly pushes the current feature branch without opening a PR, after the
// push gate. A protected branch (main, dev...) is refused before the gate.
func (f *Flow) PushOnly(details []string) (string, error) {
	branch, err := f.R.Output("git", "rev-parse", "--abbrev-ref", "HEAD")
	if err != nil {
		return "", err
	}
	if !f.R.DryRun {
		if err := ValidBranch(branch); err != nil {
			return "", err
		}
	}
	if err := f.G.Ask(gate.Request{
		Step:    "push",
		Title:   "Push branch " + branch + " to origin (no pull request)",
		Details: append(details, "git push -u origin "+branch),
		Ref:     "push:" + branch,
	}); err != nil {
		return "", err
	}
	return branch, f.R.Run("git", "push", "-u", "origin", branch)
}

// Merge squash-merges pr only after checks pass and the gate approves.
func (f *Flow) Merge(pr string) error {
	if err := f.R.Run("gh", "pr", "checks", pr); err != nil {
		return fmt.Errorf("checks are not green for PR %s; fix them before merging: %w", pr, err)
	}
	if err := f.G.Ask(gate.Request{
		Step:    "merge",
		Title:   "Squash-merge PR " + pr,
		Details: []string{"All required checks passed", "gh pr merge " + pr + " --squash --delete-branch"},
		Ref:     pr,
	}); err != nil {
		return err
	}
	return f.R.Run("gh", "pr", "merge", pr, "--squash", "--delete-branch")
}
