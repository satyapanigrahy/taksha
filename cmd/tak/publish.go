package main

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/satyapanigrahy/taksha/internal/gate"
	"github.com/satyapanigrahy/taksha/internal/gitflow"
	"github.com/satyapanigrahy/taksha/internal/run"
)

// cmdPublish pushes the feature branch of a repository on this computer to
// GitHub and opens a PR, after the usual checks a person would make by hand:
// a feature branch, nothing uncommitted, a git identity, gh installed and
// signed in, and a reachable remote. A repository with no remote gets a new
// private GitHub repository first (repo gate). The PR goes through the pr gate.
func cmdPublish(args []string, in *bufio.Reader, out io.Writer) error {
	full := append([]string{"publish"}, args...)
	fs := flag.NewFlagSet("publish", flag.ContinueOnError)
	fs.SetOutput(out)
	var c common
	c.register(fs)
	path := fs.String("path", ".", "the repository folder")
	owner := fs.String("github", "", "account or organization for a new repository (default: the one you are signed in as)")
	base := fs.String("base", "", "branch the PR goes into (default: the remote's default branch, or main)")
	title := fs.String("title", "", "PR title (default: the last commit's subject)")
	skipTests := fs.Bool("skip-tests", false, "open the PR without running the tests first")
	if _, err := parse(fs, args); err != nil {
		return err
	}
	dir, err := filepath.Abs(*path)
	if err != nil {
		return err
	}
	if err := run.Need("git"); err != nil {
		return err
	}
	if err := os.Chdir(dir); err != nil {
		return fmt.Errorf("no folder %s: %w", dir, err)
	}
	r := &run.Runner{Dir: dir, Out: out, DryRun: c.dryRun}
	q := &run.Runner{Dir: dir, Out: out}
	ok := func(s string) { fmt.Fprintln(out, "  ok  "+s) }

	fmt.Fprintf(out, "Checking %s before pushing:\n", dir)
	if _, err := os.Stat(filepath.Join(dir, ".git")); err != nil {
		return fmt.Errorf("%s is not a git repository (no .git folder)", dir)
	}
	ok("git repository")
	branch, err := q.Output("git", "rev-parse", "--abbrev-ref", "HEAD")
	if err != nil {
		return errors.New("this repository has no commits yet; commit your code first (git add -A, then git commit -m \"...\")")
	}
	if err := gitflow.ValidBranch(branch); err != nil {
		return fmt.Errorf("you are on %s. tak pushes feature branches only and changes main through PRs: create one with `git switch -c feature/<name>`, then run this again", branch)
	}
	ok("on feature branch " + branch)
	if st, _ := q.Output("git", "status", "--porcelain"); st != "" {
		n := len(strings.Split(st, "\n"))
		return fmt.Errorf("%d file(s) have uncommitted changes. Commit them first (git add -A, then git commit -m \"...\") or stash them, then run this again", n)
	}
	ok("nothing uncommitted")
	ident, err := q.Output("git", "var", "GIT_AUTHOR_IDENT")
	if err != nil {
		return errors.New("git does not know who you are. Run: git config --global user.name \"Your Name\" and git config --global user.email you@example.com")
	}
	if i := strings.Index(ident, ">"); i > 0 {
		ident = ident[:i+1]
	}
	ok("git identity " + ident)
	if err := run.Need("gh"); err != nil {
		return errors.New("publishing needs the GitHub CLI. Install it (Windows: winget install GitHub.cli; macOS: brew install gh; others: https://cli.github.com), open a new terminal so it is found, then run this again. Everything tak needs: `tak doctor`, or docs/prerequisites.md")
	}
	ok("GitHub CLI installed")
	login := ghLogin()
	if login == "" {
		if !personAtTerminal() {
			return errors.New("you are not signed in to GitHub. Run `gh auth login` (it opens your browser; tak never sees your password), then run this again")
		}
		fmt.Fprintln(out, "You are not signed in to GitHub. Starting GitHub's own sign-in (gh auth login): it opens your browser, and tak never sees your password.")
		if err := ghAuthLogin(); err != nil {
			return fmt.Errorf("GitHub sign-in did not finish (%v); run `gh auth login`, then this again", err)
		}
		if login = ghLogin(); login == "" {
			return errors.New("still not signed in to GitHub; run `gh auth login`, then this again")
		}
	}
	ok("signed in to GitHub as " + login)

	if _, err := q.Output("git", "remote", "get-url", "origin"); err != nil || c.dryRun {
		// No remote yet: a new private repository, then the PR into its base.
		if *base == "" {
			*base = "main"
		}
		if _, err := q.Output("git", "rev-parse", "--verify", "--quiet", "refs/heads/"+*base); err != nil && !c.dryRun {
			return fmt.Errorf("there is no local %s branch to use as the PR base. Give the base with --base <branch>", *base)
		}
		if *owner == "" {
			*owner = login
			if personAtTerminal() && in != nil {
				a := asker{in: in, out: out}
				if *owner, err = a.confirm(fmt.Sprintf("Publish under which account? (Enter for %s, or type an organization)", login), login); err != nil {
					return err
				}
			}
		}
		repo := *owner + "/" + filepath.Base(dir)
		if exec.Command("gh", "api", "repos/"+repo, "--silent").Run() == nil && !c.dryRun {
			return fmt.Errorf("github.com/%s already exists. If it is this project, connect it with `git remote add origin https://github.com/%s.git`, then run this again", repo, repo)
		}
		ok("no remote yet; github.com/" + repo + " is free")
		g, err := c.gate(out, full)
		if err != nil {
			return err
		}
		if err := g.Ask(gate.Request{
			Step:  "repo",
			Title: "Create a new private GitHub repository named " + repo,
			Details: []string{
				"gh repo create " + repo + " --private --source . --remote origin",
				"git push origin " + *base + "   (the PR base)",
				"Your work stays on " + branch + " until you approve the PR step",
			},
			Ref: repo,
		}); err != nil {
			return err
		}
		for _, step := range [][]string{
			{"gh", "repo", "create", repo, "--private", "--source", ".", "--remote", "origin"},
			{"git", "push", "origin", *base},
		} {
			if err := r.Run(step[0], step[1:]...); err != nil {
				return err
			}
		}
		fmt.Fprintf(out, "Created github.com/%s.\n", repo)
	} else {
		if _, err := q.Output("git", "ls-remote", "--heads", "origin"); err != nil {
			return fmt.Errorf("cannot reach the remote (origin): %v. Check the URL (git remote -v) and that %s can push to it", err, login)
		}
		ok("remote reachable")
		if *base == "" {
			*base = "main"
			if head, err := q.Output("git", "ls-remote", "--symref", "origin", "HEAD"); err == nil {
				if f := strings.Fields(head); len(f) >= 2 && f[0] == "ref:" {
					*base = strings.TrimPrefix(f[1], "refs/heads/")
				}
			}
		}
	}
	if n, err := q.Output("git", "rev-list", "--count", *base+".."+branch); err == nil && n == "0" {
		return fmt.Errorf("%s has no commits that %s does not already have; nothing to open a PR for", branch, *base)
	}
	if *title == "" {
		*title, _ = q.Output("git", "log", "-1", "--format=%s")
	}
	fmt.Fprintln(out)
	pr := []string{"pr", "--base", *base, "--title", *title, "--body", "Opened by Taksha from " + branch + "."}
	if *skipTests {
		pr = append(pr, "--skip-tests")
	}
	if c.dryRun {
		pr = append(pr, "--dry-run")
	}
	return cmdChange(pr, in, out)
}
