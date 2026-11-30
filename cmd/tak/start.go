package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/satyapanigrahy/taksha/internal/agent"
	"github.com/satyapanigrahy/taksha/internal/audit"
	"github.com/satyapanigrahy/taksha/internal/gate"
	"github.com/satyapanigrahy/taksha/internal/gitflow"
	"github.com/satyapanigrahy/taksha/internal/naming"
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
	var args, plan, then []string
	resumed := false
	if last, ok := loadLastStart(); ok {
		fmt.Fprintf(out, "Last time (%s) this did not finish:\n  tak %s\n", last.Saved.Local().Format("2 Jan 15:04"), quoteArgs(last.Args))
		yes, err := a.ask("Continue where you left off? (y/n)", "y")
		if err != nil {
			return err
		}
		if strings.HasPrefix(strings.ToLower(yes), "y") {
			args, plan, then, resumed = last.Args, last.Plan, last.Then, true
		} else {
			clearLastStart()
		}
	}
	if !resumed {
		fmt.Fprintln(out, "Taksha: what are we working on?")
		fmt.Fprintln(out, "  1) A new service")
		fmt.Fprintln(out, "  2) An existing service")
		choice, err := a.ask("Choose 1 or 2", "")
		if err != nil {
			return err
		}
		switch choice {
		case "1", "new":
			args, plan, err = askNew(a)
		case "2", "existing":
			args, plan, then, err = askExisting(a)
		default:
			return fmt.Errorf("please choose 1 or 2, not %q", choice)
		}
		if err != nil {
			return err
		}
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
		clearLastStart()
		return nil
	}
	fmt.Fprintln(out)
	saveLastStart(lastStart{Args: args, Plan: plan, Then: then})
	err = runCLI(args, in, out)
	if err == nil && then != nil {
		// The change is coded and tested: go on to the PR from inside the clone.
		if err = os.Chdir(then[0]); err == nil {
			fmt.Fprintln(out)
			err = runCLI(then[1:], in, out)
		}
	}
	if err == nil || errors.Is(err, gate.ErrDeclined) || errors.Is(err, gate.ErrPending) {
		// Finished, the person said no, or `tak approve` takes it from here.
		clearLastStart()
	} else {
		fmt.Fprintln(out, "\nThis run did not finish. Fix the problem above, then run `tak` again here to continue where you left off.")
	}
	return err
}

// lastStart is the guided run saved in .taksha/start.json, so a run that
// failed part-way (say, the coding agent was not signed in) can continue
// without answering every question again.
type lastStart struct {
	Args  []string  `json:"args"`
	Plan  []string  `json:"plan"`
	Then  []string  `json:"then,omitempty"`
	Saved time.Time `json:"saved"`
}

var lastStartPath string // absolute, set on first use: runs may chdir

func startFile() string {
	if lastStartPath == "" {
		wd, _ := os.Getwd()
		lastStartPath = filepath.Join(wd, audit.Dir, "start.json")
	}
	return lastStartPath
}

func loadLastStart() (lastStart, bool) {
	var l lastStart
	b, err := os.ReadFile(startFile())
	if err != nil || json.Unmarshal(b, &l) != nil || len(l.Args) == 0 || time.Since(l.Saved) > 7*24*time.Hour {
		return l, false
	}
	return l, true
}

func saveLastStart(l lastStart) {
	l.Saved = time.Now().UTC()
	b, _ := json.MarshalIndent(l, "", "  ")
	_ = os.MkdirAll(filepath.Dir(startFile()), 0o755)
	_ = os.WriteFile(startFile(), b, 0o600)
}

func clearLastStart() { _ = os.Remove(startFile()) }

func askNew(a asker) ([]string, []string, error) {
	fmt.Fprintln(a.out, "Describe the service you want. An AI coding agent builds it on a feature branch;")
	fmt.Fprintln(a.out, "nothing is pushed until you approve. Leave empty for the plain starter template.")
	prompt, err := a.ask("Your prompt", "")
	if err != nil {
		return nil, nil, err
	}
	agentChoice := ""
	if prompt != "" {
		if agentChoice, err = askAgent(a); err != nil {
			return nil, nil, err
		}
	}
	nameQ, suggested := "Service name (e.g. orders-api)", naming.Service(prompt)
	if suggested != "" {
		nameQ = "Service name (suggested from your prompt, Enter to accept)"
	}
	name, err := a.ask(nameQ, suggested)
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
	if prompt != "" {
		args = append(args, "--prompt", prompt, "--agent", agentChoice)
		plan = append(plan, fmt.Sprintf("Ask you, then let %s build your prompt on %s and commit it", agent.Name(), branch))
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

func askExisting(a asker) ([]string, []string, []string, error) {
	repo, err := a.ask("Repository URL (e.g. https://github.com/you/orders-api)", "")
	if err != nil {
		return nil, nil, nil, err
	}
	if repo == "" {
		return nil, nil, nil, errors.New("a repository URL is needed")
	}
	base, err := a.ask("Base branch to start from", "main")
	if err != nil {
		return nil, nil, nil, err
	}
	fmt.Fprintln(a.out, "Describe the change you want. An AI coding agent makes it on a new branch;")
	fmt.Fprintln(a.out, "nothing is pushed until you approve. Leave empty to make the change yourself.")
	desc, err := a.ask("Your prompt", "")
	if err != nil {
		return nil, nil, nil, err
	}
	agentChoice := ""
	if desc != "" {
		if agentChoice, err = askAgent(a); err != nil {
			return nil, nil, nil, err
		}
	}
	ticket, err := a.ask("Ticket id (optional)", "")
	if err != nil {
		return nil, nil, nil, err
	}
	branchQ, suggested := "New branch name", gitflow.SuggestBranch(ticket, desc)
	if suggested != "" {
		branchQ = "New branch name (suggested, Enter to accept)"
	}
	branch, err := a.ask(branchQ, suggested)
	if err != nil {
		return nil, nil, nil, err
	}
	if err := gitflow.ValidBranch(branch); err != nil {
		return nil, nil, nil, err
	}
	dir := strings.TrimSuffix(filepath.Base(repo), ".git")
	if _, err := os.Stat(dir); err == nil {
		dir += "-" + filepath.Base(branch)
	}
	args := []string{"change", "start", "--repo", repo, "--base", base, "--branch", branch, "--dir", dir}
	plan := []string{
		fmt.Sprintf("Ask you, then clone %s into %s", repo, dir),
		fmt.Sprintf("Create branch %s from %s", branch, base),
	}
	if desc == "" {
		plan = append(plan, "Then you make the change, run `tak test` and `tak change pr`")
		return args, plan, nil, nil
	}
	args = append(args, "--prompt", desc, "--agent", agentChoice)
	plan = append(plan,
		fmt.Sprintf("Ask you, then let %s make your change and commit it on %s", agent.Name(), branch),
		"Build and run the tests locally, with coverage",
		fmt.Sprintf("Ask you before opening a PR from %s into %s, then post Taksha's review on it", branch, base),
		"Merging stays with you: review the PR, then `tak change merge <number>`")
	then := []string{dir, "change", "pr", "--base", base, "--title", agent.Subject(desc), "--body", "Opened by Taksha from this prompt:\n\n" + desc}
	return args, plan, then, nil
}

// askAgent lets the person pick the AI coding agent, marking which ones are
// installed. It refuses, before anything changes, if the pick is missing.
func askAgent(a asker) (string, error) {
	has := map[string]bool{}
	for _, n := range agent.Installed(exec.LookPath) {
		has[n] = true
	}
	choices := []string{}
	fmt.Fprintln(a.out, "Which AI coding agent should write the code?")
	for _, p := range agent.Presets {
		mark := "not installed"
		if has[p.Name] {
			mark = "installed"
		}
		choices = append(choices, p.Name)
		fmt.Fprintf(a.out, "  %d) %-8s %s (%s)\n", len(choices), p.Name, p.Label, mark)
	}
	def := agent.Current()
	if custom := strings.TrimSpace(os.Getenv(agent.Env)); custom != "" && !contains(choices, custom) {
		choices = append(choices, custom)
		fmt.Fprintf(a.out, "  %d) %s (from %s)\n", len(choices), def, agent.Env)
		def = custom
	} else if !has[def] {
		for _, p := range agent.Presets {
			if has[p.Name] {
				def = p.Name
				break
			}
		}
	}
	fmt.Fprintln(a.out, "  Or type another agent's command line; {prompt} is replaced by your prompt.")
	pick, err := a.ask("Agent", def)
	if err != nil {
		return "", err
	}
	if n, err := strconv.Atoi(pick); err == nil {
		if n < 1 || n > len(choices) {
			return "", fmt.Errorf("pick a number from 1 to %d", len(choices))
		}
		pick = choices[n-1]
	}
	agent.Select(pick)
	if err := agent.Check(); err != nil {
		return "", err
	}
	return pick, nil
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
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
