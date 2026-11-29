// Package gitflow wraps the git and gh steps Taksha takes on a repository.
// It never pushes to a protected base branch and never merges without a gate.
package gitflow

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/satyapanigrahy/taksha/internal/gate"
	"github.com/satyapanigrahy/taksha/internal/run"
)

var branchRe = regexp.MustCompile(`^[A-Za-z0-9._/-]+$`)

// Protected lists branch names Taksha refuses to push to directly.
var Protected = map[string]bool{"main": true, "master": true, "develop": true, "release": true}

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

// SuggestBranch builds feature/<ticket>-<desc> from free text.
func SuggestBranch(ticket, desc string) string {
	slug := strings.Trim(regexp.MustCompile(`[^a-z0-9]+`).ReplaceAllString(strings.ToLower(desc), "-"), "-")
	if len(slug) > 40 {
		slug = strings.Trim(slug[:40], "-")
	}
	if ticket != "" {
		return "feature/" + strings.ToLower(ticket) + "-" + slug
	}
	return "feature/" + slug
}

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

// OpenPR pushes the current branch and opens a pull request against base.
// PushForPR stops at the pr gate, then pushes the current feature branch.
// It returns the branch so the caller can open the PR.
func (f *Flow) PushForPR(base string, details []string) (string, error) {
	branch, err := f.R.Output("git", "rev-parse", "--abbrev-ref", "HEAD")
	if err != nil {
		return "", err
	}
	if err := ValidBranch(branch); err != nil && !f.R.DryRun {
		return "", err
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
