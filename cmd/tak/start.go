package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/satyapanigrahy/taksha/internal/gate"
	"github.com/satyapanigrahy/taksha/internal/gitflow"
)

// cmdStart asks what you want to do, shows the plan, then runs the matching
// command. Gates still apply: nothing changes until `tak approve`.
func cmdStart(in *bufio.Reader, out io.Writer) error {
	a := asker{in: in, out: out}
	if interactive() {
		// A person is typing: answer each gate here instead of `tak approve`.
		terminalPrompt = func(r gate.Request) (bool, error) {
			if r.Confirm != "" {
				typed, err := a.ask(fmt.Sprintf("Type %q to confirm", r.Confirm), "")
				return typed == r.Confirm, err
			}
			ans, err := a.ask("Approve this step? (y/n)", "")
			return strings.HasPrefix(strings.ToLower(ans), "y"), err
		}
		defer func() { terminalPrompt = nil }()
	}
	fmt.Fprintln(out, "Taksha: what are we working on?")
	fmt.Fprintln(out, "  1) A new service")
	fmt.Fprintln(out, "  2) An existing service")
	choice, err := a.ask("Choose 1 or 2", "")
	if err != nil {
		return err
	}
	var args []string
	var plan []string
	switch choice {
	case "1", "new":
		args, plan, err = askNew(a)
	case "2", "existing":
		args, plan, err = askExisting(a)
	default:
		return fmt.Errorf("please choose 1 or 2, not %q", choice)
	}
	if err != nil {
		return err
	}

	fmt.Fprintln(out, "\nHere is what tak will do:")
	for i, p := range plan {
		fmt.Fprintf(out, "  %d. %s\n", i+1, p)
	}
	fmt.Fprintln(out, "Command: tak "+quoteArgs(args))
	ok, err := a.ask("Go ahead? (y/n)", "y")
	if err != nil {
		return err
	}
	if !strings.HasPrefix(strings.ToLower(ok), "y") {
		fmt.Fprintln(out, "Stopped. Nothing was changed.")
		return nil
	}
	fmt.Fprintln(out)
	return runCLI(args, in, out)
}

func askNew(a asker) ([]string, []string, error) {
	name, err := a.ask("Service name (e.g. orders-api)", "")
	if err != nil {
		return nil, nil, err
	}
	if name == "" || strings.ContainsAny(name, ` /\`) {
		return nil, nil, errors.New("the service name must be one word, like orders-api")
	}
	group, err := a.ask("Java group", "com.example")
	if err != nil {
		return nil, nil, err
	}
	port, err := a.ask("HTTP port", "8080")
	if err != nil {
		return nil, nil, err
	}
	if _, err := strconv.Atoi(port); err != nil {
		return nil, nil, fmt.Errorf("port must be a number, not %q", port)
	}
	branch, err := a.ask("Feature branch for the first code", "feature/scaffold-"+name)
	if err != nil {
		return nil, nil, err
	}
	if err := gitflow.ValidBranch(branch); err != nil {
		return nil, nil, err
	}
	owner, err := a.ask("GitHub owner for a private repo (leave empty to skip)", "")
	if err != nil {
		return nil, nil, err
	}
	args := []string{"new", name, "--group", group, "--port", port, "--branch", branch}
	plan := []string{
		fmt.Sprintf("Create %s with a Spring Boot 3 / Java 21 service (package %s, port %s)", filepath.Join(".", name), group, port),
		"Give main only an empty first commit, and commit the code on " + branch,
	}
	if owner != "" {
		args = append(args, "--github", owner)
		plan = append(plan,
			fmt.Sprintf("Ask you before creating the private repo github.com/%s/%s", owner, name),
			"Build and run the tests locally, with coverage",
			fmt.Sprintf("Ask you before opening a PR from %s into main, then post Taksha's review on it", branch),
			"Merging stays with you: review the PR, then `tak change merge <number>`")
	} else {
		plan = append(plan, "Nothing is pushed; run it again with a GitHub owner when you want the repo and the PR")
	}
	return args, plan, nil
}

func askExisting(a asker) ([]string, []string, error) {
	repo, err := a.ask("Repository URL (e.g. https://github.com/you/orders-api)", "")
	if err != nil {
		return nil, nil, err
	}
	if repo == "" {
		return nil, nil, errors.New("a repository URL is needed")
	}
	base, err := a.ask("Base branch to start from", "main")
	if err != nil {
		return nil, nil, err
	}
	desc, err := a.ask("What will you change? (a few words)", "")
	if err != nil {
		return nil, nil, err
	}
	ticket, err := a.ask("Ticket id (optional)", "")
	if err != nil {
		return nil, nil, err
	}
	suggested := ""
	if desc != "" {
		suggested = gitflow.SuggestBranch(ticket, desc)
	}
	branch, err := a.ask("New branch name", suggested)
	if err != nil {
		return nil, nil, err
	}
	if err := gitflow.ValidBranch(branch); err != nil {
		return nil, nil, err
	}
	dir := strings.TrimSuffix(filepath.Base(repo), ".git")
	if _, err := os.Stat(dir); err == nil {
		dir += "-" + filepath.Base(branch)
	}
	args := []string{"change", "start", "--repo", repo, "--base", base, "--branch", branch, "--dir", dir}
	plan := []string{
		fmt.Sprintf("Stop at the branch gate; after `tak approve`, clone %s into %s", repo, dir),
		fmt.Sprintf("Create branch %s from %s", branch, base),
		"Then you make the change, run `tak test` and `tak change pr`",
	}
	return args, plan, nil
}

type asker struct {
	in  *bufio.Reader
	out io.Writer
}

// ask prints a question, reads one line and returns def when it is empty.
func (a asker) ask(q, def string) (string, error) {
	if def != "" {
		fmt.Fprintf(a.out, "%s [%s]: ", q, def)
	} else {
		fmt.Fprintf(a.out, "%s: ", q)
	}
	line, err := a.in.ReadString('\n')
	if err != nil && !(errors.Is(err, io.EOF) && line != "") {
		if errors.Is(err, io.EOF) {
			return "", errors.New("no answer given (input ended)")
		}
		return "", err
	}
	line = strings.TrimSpace(line)
	if line == "" {
		return def, nil
	}
	return line, nil
}

func quoteArgs(args []string) string {
	q := make([]string, len(args))
	for i, s := range args {
		if strings.ContainsAny(s, " \t\"'") {
			s = strconv.Quote(s)
		}
		q[i] = s
	}
	return strings.Join(q, " ")
}

// interactive reports whether stdin is a terminal a person can type into.
func interactive() bool {
	fi, err := os.Stdin.Stat()
	return err == nil && fi.Mode()&os.ModeCharDevice != 0
}
