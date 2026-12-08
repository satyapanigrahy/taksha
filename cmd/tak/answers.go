package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/satyapanigrahy/taksha/internal/gitflow"
)

// maxTries bounds how often one question is asked again after a wrong
// answer, so piped or scripted input can never loop forever.
const maxTries = 5

// askValid asks q until check accepts the answer. A wrong answer is
// explained and asked again; it is never saved, so `tak` does not replay it.
func (a asker) askValid(q, def string, check func(string) error) (string, error) {
	for try := 1; ; try++ {
		v, err := a.ask(q, def)
		if err != nil {
			return "", err
		}
		cerr := check(v)
		if cerr == nil {
			return v, nil
		}
		if a.mem != nil {
			a.mem.forget(q)
			delete(a.mem.saved, q) // a saved answer that is no longer valid is asked again
		}
		if try >= maxTries {
			return "", cerr
		}
		fmt.Fprintf(a.out, "  %s. Please try again (Ctrl+C to stop).\n", cerr)
	}
}

// pick asks until the answer is one of the options (any letter case) and
// returns it in lower case.
func (a asker) pick(q, def string, options ...string) (string, error) {
	v, err := a.askValid(q, def, func(v string) error {
		for _, o := range options {
			if strings.EqualFold(v, o) {
				return nil
			}
		}
		if v == "" {
			return fmt.Errorf("an answer is needed: %s", strings.Join(options, " or "))
		}
		return fmt.Errorf("%q is not one of the choices (%s)", v, strings.Join(options, ", "))
	})
	return strings.ToLower(v), err
}

// yesNo asks a y/n question that is never saved. Only y, yes, n or no count:
// a typo is asked again rather than taken as an answer.
func (a asker) yesNo(q, def string) (bool, error) {
	for try := 1; ; try++ {
		v, err := a.confirm(q, def)
		if err != nil {
			return false, err
		}
		switch strings.ToLower(v) {
		case "y", "yes":
			return true, nil
		case "n", "no":
			return false, nil
		}
		if try >= maxTries {
			return false, errors.New("no clear y or n given")
		}
		if v == "" {
			fmt.Fprintln(a.out, "  Please answer y or n.")
		} else {
			fmt.Fprintf(a.out, "  %q is not y or n. Please answer y or n.\n", v)
		}
	}
}

// typeToConfirm asks the person to type want exactly (destroy). n cancels;
// a mismatch is asked again.
func (a asker) typeToConfirm(want string) (bool, error) {
	for try := 1; ; try++ {
		v, err := a.confirm(fmt.Sprintf("Type %q to confirm, or n to cancel", want), "")
		if err != nil {
			return false, err
		}
		if v == want {
			return true, nil
		}
		if strings.EqualFold(v, "n") || strings.EqualFold(v, "no") || try >= maxTries {
			return false, nil
		}
		fmt.Fprintf(a.out, "  That does not match %q exactly.\n", want)
	}
}

var (
	serviceRe = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_-]{0,62}$`)
	groupRe   = regexp.MustCompile(`^[a-z][a-z0-9_]*(\.[a-z][a-z0-9_]*)*$`)
	ownerRe   = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9-]{0,38})$`)
)

func checkServiceName(v string) error {
	switch {
	case v == "":
		return errors.New("a service name is needed, like orders-api")
	case strings.ContainsAny(v, " \t"):
		return fmt.Errorf("%q has spaces; use one word with dashes, like orders-api", v)
	case !serviceRe.MatchString(v):
		return fmt.Errorf("%q is not a usable name: start with a letter and use only letters, digits, - and _ (up to 63)", v)
	}
	if fi, err := os.Stat(v); err == nil && fi.IsDir() {
		return fmt.Errorf("a folder named %s already exists here; pick another name, or choose 2 (existing service) to work on it", v)
	}
	return nil
}

func checkGroup(v string) error {
	if !groupRe.MatchString(v) {
		return fmt.Errorf("%q is not a Java group: use lower-case words separated by dots, like com.example", v)
	}
	return nil
}

func checkPort(v string) error {
	n, err := strconv.Atoi(v)
	if err != nil || n < 1 || n > 65535 {
		return fmt.Errorf("%q is not a port: use a number from 1 to 65535, like 8080", v)
	}
	return nil
}

func checkOwner(v string) error {
	if v == "" || v == "-" || ownerRe.MatchString(v) {
		return nil
	}
	return fmt.Errorf("%q is not a GitHub account or organization name (letters, digits and -)", v)
}

// checkNewBranch accepts a valid feature branch that does not exist yet in
// dir (when dir is a repository on this computer).
func checkNewBranch(dir string) func(string) error {
	return func(v string) error {
		if v == "" {
			return errors.New("a branch name is needed, like feature/add-retry")
		}
		if err := gitflow.ValidBranch(v); err != nil {
			return err
		}
		if dir != "" && branchExists(dir, v) {
			return fmt.Errorf("branch %s already exists in %s; pick a new name", v, filepath.Base(dir))
		}
		return nil
	}
}

func branchExists(dir, branch string) bool {
	cmd := exec.Command("git", "rev-parse", "--verify", "--quiet", "refs/heads/"+branch)
	cmd.Dir = dir
	return cmd.Run() == nil
}

// remoteBranches lists the branches of repo (a URL), or explains why it
// cannot be reached.
func remoteBranches(repo string) ([]string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", "ls-remote", "--heads", repo)
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	b, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("cannot reach %s. Check the URL and that you have access (for a private repo, sign in with `gh auth login`)", repo)
	}
	var out []string
	for _, line := range strings.Split(string(b), "\n") {
		if f := strings.Fields(line); len(f) == 2 {
			out = append(out, strings.TrimPrefix(f[1], "refs/heads/"))
		}
	}
	return out, nil
}

// checkBase accepts a branch that exists: in dir for a folder, or among the
// remote's branches for a URL.
func checkBase(dir string, remote []string) func(string) error {
	return func(v string) error {
		if v == "" {
			return errors.New("a base branch is needed, like main")
		}
		if dir != "" {
			if !branchExists(dir, v) {
				return fmt.Errorf("there is no branch %s in %s", v, filepath.Base(dir))
			}
			return nil
		}
		if remote != nil && !contains(remote, v) {
			if len(remote) == 0 {
				return errors.New("the repository has no branches yet")
			}
			return fmt.Errorf("the repository has no branch %s (it has: %s)", v, strings.Join(firstN(remote, 8), ", "))
		}
		return nil
	}
}

func firstN(s []string, n int) []string {
	if len(s) > n {
		return append(s[:n:n], "...")
	}
	return s
}

// choose is pick for a question that is never saved (like the continue
// prompt): it loops until the answer is one of the options.
func (a asker) choose(q, def string, options ...string) (string, error) {
	for try := 1; ; try++ {
		v, err := a.confirm(q, def)
		if err != nil {
			return "", err
		}
		for _, o := range options {
			if strings.EqualFold(v, o) {
				return strings.ToLower(v), nil
			}
		}
		if try >= maxTries {
			return "", fmt.Errorf("%q is not one of the choices", v)
		}
		fmt.Fprintf(a.out, "  %q is not one of the choices (%s). Please try again.\n", v, strings.Join(options, ", "))
	}
}

var ticketRe = regexp.MustCompile(`^[A-Za-z0-9#_.-]{1,40}$`)

// checkTicket accepts nothing, a Jira key or link, or a short ticket id. A
// sentence is refused: it belongs in the next question.
func checkTicket(v string) error {
	if v == "" || isRepoURL(v) || ticketRe.MatchString(v) {
		return nil
	}
	return errors.New("that looks like a description, not a ticket id. Press Enter here, then type it at the next question")
}

// localBranchNames lists the local branches of dir.
func localBranchNames(dir string) []string {
	cmd := exec.Command("git", "for-each-ref", "--format=%(refname:short)", "refs/heads")
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		return nil
	}
	return strings.Fields(string(out))
}

// closestBranch returns the existing branch that v is probably a typo of
// (one or two edits away, case aside), or "".
func closestBranch(v string, branches []string) string {
	best, bestD := "", 3
	for _, b := range branches {
		if d := editDistance(strings.ToLower(v), strings.ToLower(b)); d < bestD && (d == 1 || d == 2 && len(b) >= 4) {
			best, bestD = b, d
		}
	}
	return best
}

func editDistance(a, b string) int {
	prev := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		cur := make([]int, len(b)+1)
		cur[0] = i
		for j := 1; j <= len(b); j++ {
			c := 1
			if a[i-1] == b[j-1] {
				c = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+c)
		}
		prev = cur
	}
	return prev[len(b)]
}

// integrationBranch is the branch new work starts from: the remote's default
// when it exists locally, else main, master or develop; "" when none exists.
func integrationBranch(dir string, local []string) string {
	cmd := exec.Command("git", "symbolic-ref", "--short", "refs/remotes/origin/HEAD")
	cmd.Dir = dir
	if out, err := cmd.Output(); err == nil {
		if b := strings.TrimPrefix(strings.TrimSpace(string(out)), "origin/"); contains(local, b) {
			return b
		}
	}
	for _, b := range []string{"main", "master", "develop"} {
		if contains(local, b) {
			return b
		}
	}
	return ""
}
