package main

import (
	"bufio"
	"context"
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
	"github.com/satyapanigrahy/taksha/internal/footprint"
	"github.com/satyapanigrahy/taksha/internal/gate"
	"github.com/satyapanigrahy/taksha/internal/gitflow"
	"github.com/satyapanigrahy/taksha/internal/jira"
	"github.com/satyapanigrahy/taksha/internal/locate"
	"github.com/satyapanigrahy/taksha/internal/naming"
	"github.com/satyapanigrahy/taksha/internal/update"
)

// cmdStart asks what you want to do, shows the plan, then runs the matching
// command. Gates still apply: nothing changes until `tak approve`.
func cmdStart(in *bufio.Reader, out io.Writer) (err error) {
	waitingOnYou := false
	a := asker{in: in, out: out, mem: &memory{}}
	if interactive() {
		if n := update.Notice(version); n != "" {
			fmt.Fprintln(out, n)
		}
		defer askGatesHere(a)()
	}
	var args, plan, then []string
	resumed := false
	root, _ := os.Getwd()
	defer func() {
		// Tracking stops once the run is over: finished, declined or handed to `tak approve`.
		if err == nil || errors.Is(err, gate.ErrDeclined) || errors.Is(err, gate.ErrPending) {
			if !waitingOnYou {
				footprint.Clear(root)
			}
		}
	}()
	if last, ok := loadLastStart(); ok {
		when := last.Saved.Local().Format("2 Jan 15:04")
		if len(last.Args) > 0 {
			fmt.Fprintf(out, "Last time (%s) this did not finish:\n  tak %s\n", when, quoteArgs(last.Args))
		} else {
			fmt.Fprintf(out, "Last time (%s) you stopped part-way. Your answers so far:\n", when)
		}
		for _, q := range last.Order {
			fmt.Fprintf(out, "  %s: %s\n", q, short(last.Answers[q]))
		}
		pick, err := a.choose("Continue where you left off? (y = continue, e = change answers, n = start over)", "y", "y", "yes", "e", "n", "no")
		if err != nil {
			return err
		}
		switch pick[:1] {
		case "y":
			a.mem.load(last, true)
			if len(last.Args) > 0 {
				args, plan, then, resumed = last.Args, last.Plan, last.Then, true
				a.mem.answers, a.mem.order = last.Answers, last.Order
			}
		case "e":
			a.mem.load(last, false) // every question again, with your last answer as the default
		default:
			clearLastStart()
		}
	}
	var extraPlan []string
	var fromRun *footprint.Run
	if !resumed {
		if r, found, done, rerr := resumeRun(a, root); found {
			if rerr != nil {
				return rerr
			}
			if !done {
				waitingOnYou = true
				return nil
			}
			fmt.Fprintln(out, "Everything it needed on AWS is in place. Carrying on with your request.")
			a.mem.seed(r.Prompt)
			fromRun = &r
		}
		answer, choice := "", ""
		if fromRun != nil {
			answer = fromRun.Prompt
			switch fromRun.Intent {
			case "new":
				choice = "1"
			case "change":
				choice = "2"
			default:
				if choice, err = a.pick("Choose 1 or 2", "", "1", "2", "new", "existing"); err != nil {
					return err
				}
			}
		} else {
			if _, saved := a.mem.saved["Choose 1 or 2, or describe what you want"]; !(saved && a.mem.reuse) {
				fmt.Fprintln(out, "Taksha: what are we working on?")
				fmt.Fprintln(out, "  Describe it in your own words. tak connects existing services to existing resources; it never creates cloud resources.")
				fmt.Fprintln(out, "  Or type 1 (a new service) or 2 (an existing service).")
			}
			answer, err = a.askValid("Choose 1 or 2, or describe what you want", "", func(v string) error {
				if v == "" {
					return errors.New("describe what you want, or type 1 or 2")
				}
				if _, err := strconv.Atoi(v); err == nil && v != "1" && v != "2" {
					return fmt.Errorf("%q is not one of the choices (1, 2, or describe what you want)", v)
				}
				return nil
			})
			if err != nil {
				return err
			}
			choice = strings.ToLower(answer)
		}
		if choice == "new" {
			choice = "1"
		} else if choice == "existing" {
			choice = "2"
		}
		if choice != "1" && choice != "2" {
			pp, err := planFromPrompt(a, root, answer)
			if err != nil {
				return err
			}
			if pp.stop {
				clearLastStart() // run.json takes over
				waitingOnYou = len(footprintWaiting(root)) > 0
				return nil
			}
			extraPlan = pp.extraPlan
			choice = pp.choice
			if choice == "" {
				if choice, err = a.pick("Choose 1 or 2", "", "1", "2", "new", "existing"); err != nil {
					return err
				}
			}
			a.mem.seed(answer)
		}
		switch choice {
		case "1", "new":
			args, plan, err = askNew(a)
		default:
			args, plan, then, err = askExisting(a)
		}
		if err != nil {
			if len(a.mem.answers) > 0 {
				fmt.Fprintln(out, "\nYour answers so far are saved. Run `tak` again here to continue from this question.")
			}
			return err
		}
		plan = append(plan, extraPlan...)
	}

	fmt.Fprintln(out, "\nHere is what tak will do:")
	for i, p := range plan {
		fmt.Fprintf(out, "  %d. %s\n", i+1, p)
	}
	fmt.Fprintln(out, "Command: tak "+quoteArgs(args))
	ok, err := a.yesNo("Go ahead? (y/n)", "y")
	if err != nil {
		return err
	}
	if !ok {
		fmt.Fprintln(out, "Stopped. Nothing was changed.")
		clearLastStart()
		return nil
	}
	fmt.Fprintln(out)
	a.mem.run = &lastStart{Args: args, Plan: plan, Then: then}
	a.mem.save()
	err = runCLI(args, in, out)
	if path := argAfter(args, "--path"); err == nil && then == nil && path != "" && interactive() && !gitflow.HasRemote(path) {
		// A folder that is not on GitHub yet: offer to publish it now.
		err = offerPublish(a, path, in, out)
	}
	if err == nil && then != nil {
		// The change is coded and tested: go on to the PR from inside the clone.
		if err = os.Chdir(then[0]); err == nil {
			fmt.Fprintln(out)
			if strings.Contains(strings.Join(then, " "), "Integration: ") {
				err = connectionCheck(in, out)
			}
			if err == nil {
				next := then[1:]
				if interactive() && len(next) > 1 && next[0] == "change" && next[1] == "pr" {
					var c string
					if c, err = a.pick("Open a pull request, or just push the branch? (pr/push)", "pr", "pr", "push"); err == nil && c == "push" {
						next = []string{"change", "push"}
					}
				}
				if err == nil {
					err = runCLI(next, in, out)
				}
			}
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

func argAfter(args []string, flag string) string {
	for i := 0; i+1 < len(args); i++ {
		if args[i] == flag {
			return args[i+1]
		}
	}
	return ""
}

// ghAuthLogin runs GitHub's own sign-in (browser or token, chosen in gh).
// tak never sees the password or token.
var ghAuthLogin = func() error {
	cmd := exec.Command("gh", "auth", "login")
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	return cmd.Run()
}

// offerPublish asks before publishing a local service to GitHub. It signs
// the person in with gh first if needed, asks which account or organization
// to use, then runs `tak new --github`, which asks again at the repo and pr
// gates. Saying no pushes nothing.
func offerPublish(a asker, path string, in *bufio.Reader, out io.Writer) error {
	fmt.Fprintf(out, "\n%s is not on GitHub yet.\n", filepath.Base(path))
	ok, err := a.yesNo("Publish it now as a private GitHub repo and open a PR into main? (y/n)", "n")
	if err != nil {
		return err
	}
	if !ok {
		fmt.Fprintln(out, "Nothing was pushed. Publish later with the command above.")
		return nil
	}
	fmt.Fprintln(out)
	return runCLI([]string{"publish", "--path", path}, in, out)
}

// lastStart is the guided run saved in .taksha/start.json: every answer as
// it is typed, then the command it builds. A run that stops part-way (the
// window was closed, the coding agent was not signed in) continues from the
// same spot without answering every question again.
type lastStart struct {
	Answers map[string]string `json:"answers,omitempty"`
	Order   []string          `json:"order,omitempty"`
	Args    []string          `json:"args,omitempty"`
	Plan    []string          `json:"plan,omitempty"`
	Then    []string          `json:"then,omitempty"`
	Saved   time.Time         `json:"saved"`
}

// memory records the answers of this guided run and replays the last one's.
type memory struct {
	saved   map[string]string // answers from the run being continued
	reuse   bool              // true: use saved answers without asking
	answers map[string]string
	order   []string
	run     *lastStart // the command, once the person said "go ahead"
}

func (m *memory) load(l lastStart, reuse bool) {
	m.saved, m.reuse = l.Answers, reuse
}

func (m *memory) keep(q, v string) {
	if m.answers == nil {
		m.answers = map[string]string{}
	}
	if _, seen := m.answers[q]; !seen {
		m.order = append(m.order, q)
	}
	m.answers[q] = v
	m.save()
}

func (m *memory) forget(q string) {
	delete(m.answers, q)
	for i, k := range m.order {
		if k == q {
			m.order = append(m.order[:i], m.order[i+1:]...)
			break
		}
	}
	m.save()
}

func (m *memory) save() {
	l := lastStart{Answers: m.answers, Order: m.order}
	if m.run != nil {
		l.Args, l.Plan, l.Then = m.run.Args, m.run.Plan, m.run.Then
	}
	saveLastStart(l)
}

func short(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if s == "" {
		return "(empty)"
	}
	if len(s) > 70 {
		return s[:67] + "..."
	}
	return s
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
	if err != nil || json.Unmarshal(b, &l) != nil || (len(l.Args) == 0 && len(l.Answers) == 0) || time.Since(l.Saved) > 7*24*time.Hour {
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
	name, err := a.askValid(nameQ, suggested, checkServiceName)
	if err != nil {
		return nil, nil, err
	}
	group, err := a.askValid("Java group", "com.example", checkGroup)
	if err != nil {
		return nil, nil, err
	}
	port, err := a.askValid("HTTP port", "8080", checkPort)
	if err != nil {
		return nil, nil, err
	}
	branch, err := a.askValid("Feature branch for the first code", "feature/scaffold-"+name, checkNewBranch(""))
	if err != nil {
		return nil, nil, err
	}
	ownerQ, login := "GitHub owner for a private repo (leave empty to keep it local)", ghLogin()
	if login == "" {
		fmt.Fprintln(a.out, "To publish to GitHub, sign in first with `gh auth login` (it opens your browser). You can also keep it local and publish later.")
	} else {
		fmt.Fprintf(a.out, "Signed in to GitHub as %s. Type an organization name instead to publish there.\n", login)
	}
	if login != "" {
		ownerQ = "GitHub owner for a private repo (Enter for your account, - to keep it local)"
	}
	owner, err := a.askValid(ownerQ, login, checkOwner)
	if err != nil {
		return nil, nil, err
	}
	keepLocal := owner == "" || owner == "-"
	if owner == "-" {
		owner = ""
	}
	args := []string{"new", name, "--group", group, "--port", port, "--branch", branch}
	if keepLocal {
		args = append(args, "--local")
	}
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
		plan = append(plan, "Nothing is pushed; it stays on this computer until you publish it")
	}
	return args, plan, nil
}

func askExisting(a asker) ([]string, []string, []string, error) {
	const whereQ = "Where is the service? A GitHub URL, a folder path, or just its name"
	repo, path := "", ""
	var branches []string // the remote's branches, for a URL
	_, err := a.askValid(whereQ, "", func(where string) error {
		switch {
		case where == "":
			return errors.New("tak needs to know which service: paste its GitHub URL, give its folder, or type its name (like employee-service)")
		case isRepoURL(where) || isBareRepo(where):
			b, err := remoteBranches(where)
			if err != nil {
				return err
			}
			repo, branches = where, b
			return nil
		}
		p, err := findLocal(a, where)
		if err != nil {
			return err
		}
		if gitflow.CurrentBranch(p) == "" {
			return fmt.Errorf("%s has no commits yet. Commit your code there first (git add -A, then git commit -m \"...\"), or give another service", p)
		}
		path = p
		return nil
	})
	if err != nil {
		return nil, nil, nil, err
	}
	if path != "" && a.mem != nil {
		a.mem.keep(whereQ, path) // continue with the folder found, without searching again
	}
	if path != "" {
		name, cur := filepath.Base(path), gitflow.CurrentBranch(path)
		fmt.Fprintf(a.out, "What do you want to do with %s?\n", name)
		fmt.Fprintln(a.out, "  1) Work on a new feature or fix (from a Jira ticket or your description)")
		fmt.Fprintf(a.out, "  2) Push my branch (%s) to GitHub and open a PR\n", cur)
		what, err := a.pick("Choose 1 (feature or fix) or 2 (push to GitHub)", "1", "1", "2")
		if err != nil {
			return nil, nil, nil, err
		}
		if what == "2" {
			return publishPlan(path, cur)
		}
	}
	baseDef := "main"
	if path != "" {
		if cur := gitflow.CurrentBranch(path); cur != "" && cur != "HEAD" {
			baseDef = cur
		}
	}
	if path == "" && !contains(branches, baseDef) && len(branches) > 0 {
		baseDef = branches[0]
		for _, b := range []string{"main", "master", "develop"} {
			if contains(branches, b) {
				baseDef = b
				break
			}
		}
	}
	base, newBranch, err := askBase(a, path, baseDef, branches)
	if err != nil {
		return nil, nil, nil, err
	}
	desc, ticket, summary, err := askWork(a)
	if err != nil {
		return nil, nil, nil, err
	}
	agentChoice := ""
	if desc != "" {
		if desc, err = clarify(a, desc); err != nil {
			return nil, nil, nil, err
		}
		if agentChoice, err = askAgent(a); err != nil {
			return nil, nil, nil, err
		}
	}
	branchQ, suggested := "New branch name", gitflow.SuggestBranch(ticket, summary)
	if suggested != "" {
		branchQ = "New branch name (suggested, Enter to accept)"
	}
	branch := newBranch
	if branch == "" {
		if branch, err = a.askValid(branchQ, suggested, checkNewBranch(path)); err != nil {
			return nil, nil, nil, err
		}
		if sug := suggestBranch(branch, localBranchNames(path)); path != "" && sug != "" && sug != branch {
			ok, err := a.yesNo(fmt.Sprintf("Branch names here are lowercase with an allowed prefix. Use %s instead of %s?", sug, branch), "y")
			if err != nil {
				return nil, nil, nil, err
			}
			if ok {
				branch = sug
			}
		}
	}
	var args, plan []string
	dir, remote := path, true
	if path != "" {
		remote = gitflow.HasRemote(path)
		args = []string{"change", "start", "--path", path, "--base", base, "--branch", branch}
		plan = []string{fmt.Sprintf("Ask you, then create branch %s from %s in %s", branch, base, path)}
	} else {
		dir = strings.TrimSuffix(filepath.Base(repo), ".git")
		if _, err := os.Stat(dir); err == nil {
			dir += "-" + filepath.Base(branch)
		}
		args = []string{"change", "start", "--repo", repo, "--base", base, "--branch", branch, "--dir", dir}
		plan = []string{
			fmt.Sprintf("Ask you, then clone %s into %s", repo, dir),
			fmt.Sprintf("Create branch %s from %s", branch, base),
		}
	}
	if desc == "" {
		plan = append(plan, "Then you make the change, run `tak test` and `tak change pr`")
		return args, plan, nil, nil
	}
	args = append(args, "--prompt", desc, "--agent", agentChoice)
	plan = append(plan,
		fmt.Sprintf("Ask you, then let %s make your change and commit it on %s", agent.Name(), branch),
		"Build and run the tests locally, with coverage")
	if strings.Contains(desc, "Integration: ") {
		plan = append(plan, "Then, only if you approve, try the connection to the real resource (read only: connect and read one row)")
	}
	if !remote {
		plan = append(plan, "Nothing is pushed: this folder is not on GitHub yet, so tak shows how to publish it")
		return args, plan, nil, nil
	}
	plan = append(plan,
		fmt.Sprintf("Ask you before opening a PR from %s into %s, then post Taksha's review on it", branch, base),
		"Merging stays with you: review the PR, then `tak change merge <number>`")
	then := []string{dir, "change", "pr", "--base", base, "--title", agent.Subject(desc), "--body", "Opened by Taksha from this prompt:\n\n" + desc}
	return args, plan, then, nil
}

// askWork asks what to build: a Jira ticket (read with the person's own Jira
// token when one is set) or a description. It returns the agent's prompt
// (empty: the person makes the change), the ticket id, and a short summary
// for the branch name.
func askWork(a asker) (prompt, ticket, summary string, err error) {
	ticket, err = a.askValid("Jira ticket (key like PAY-42, or its link; Enter to skip)", "", checkTicket)
	if err != nil {
		return
	}
	if ticket != "" {
		if key, _ := jira.Key(ticket); key != "" {
			issue, ferr := jira.Fetch(ticket)
			ticket = key
			if ferr == nil {
				fmt.Fprintf(a.out, "%s: %s\n", issue.Key, issue.Summary)
				extra, err := a.ask("Anything to add for the coding agent? (Enter to skip)", "")
				if err != nil {
					return "", "", "", err
				}
				prompt, summary = issue.Prompt(), issue.Summary
				if extra != "" {
					prompt += ". Also: " + extra
				}
				return prompt, ticket, summary, nil
			}
			fmt.Fprintln(a.out, ferr)
		}
		fmt.Fprintf(a.out, "Describe what %s needs. An AI coding agent builds it on a new branch; nothing is pushed until you approve.\n", ticket)
		prompt, err = a.ask("Requirements for "+ticket, "")
		if err != nil {
			return
		}
		if prompt != "" {
			prompt = ticket + ": " + prompt
		}
		return prompt, ticket, strings.TrimPrefix(prompt, ticket+": "), nil
	}
	fmt.Fprintln(a.out, "Describe the feature or fix. An AI coding agent builds it on a new branch;")
	fmt.Fprintln(a.out, "nothing is pushed until you approve. Leave empty to make the change yourself.")
	prompt, err = a.ask("Your requirements", "")
	return prompt, "", prompt, err
}

// publishPlan is option 2 for a folder: push its branch and open a PR.
func publishPlan(path, branch string) ([]string, []string, []string, error) {
	plan := []string{
		"Check: a feature branch (not main), nothing uncommitted, your git name and email, GitHub CLI installed",
		"Check you are signed in to GitHub; if not, start GitHub's own sign-in (tak never sees your password)",
	}
	if gitflow.HasRemote(path) {
		plan = append(plan, "Check the remote (origin) is reachable and find its default branch")
	} else {
		plan = append(plan,
			"No remote yet: ask which account or organization, check the name is free",
			"Ask you, then create the private GitHub repository and push main (the PR base)")
	}
	plan = append(plan,
		"Build and run the tests locally",
		fmt.Sprintf("Ask you before pushing %s and opening the PR, then post Taksha's review on it", branch),
		"Merging stays with you: review the PR, then `tak change merge <number>`")
	return []string{"publish", "--path", path}, plan, nil, nil
}

func isRepoURL(s string) bool {
	for _, p := range []string{"http://", "https://", "git@", "ssh://", "file://"} {
		if strings.HasPrefix(s, p) {
			return true
		}
	}
	return false
}

// isBareRepo reports whether dir is a bare repository (a clone source, with
// no working folder to change).
func isBareRepo(dir string) bool {
	_, head := os.Stat(filepath.Join(dir, "HEAD"))
	_, wt := os.Stat(filepath.Join(dir, ".git"))
	return head == nil && wt != nil
}

// findLocal turns a folder path or a service name into a git folder on this
// computer. For a name it asks where to look; with no answer it searches the
// home folder, then (after asking) every drive. It reads only folder names.
func findLocal(a asker, where string) (string, error) {
	if fi, err := os.Stat(where); err == nil && fi.IsDir() {
		abs, _ := filepath.Abs(where)
		if _, err := os.Stat(filepath.Join(abs, ".git")); err != nil {
			return "", fmt.Errorf("%s is not a git repository (no .git folder). Use `tak new` for a new service", abs)
		}
		return abs, nil
	}
	if strings.ContainsAny(where, `/\:`) {
		return "", fmt.Errorf("no folder %s on this computer", where)
	}
	name := where
	home, _ := os.UserHomeDir()
	fmt.Fprintf(a.out, "I'll look for a git folder named %s on this computer. tak only reads folder names: it opens no files and sends nothing anywhere.\n", name)
	var root string
	for try := 1; ; try++ {
		r, err := a.confirm("Which folder or drive should I search? (Enter: your home folder, then everywhere)", "")
		if err != nil {
			return "", err
		}
		if fi, err := os.Stat(r); r == "" || (err == nil && fi.IsDir()) {
			root = r
			break
		}
		if try >= maxTries {
			return "", fmt.Errorf("no folder %s on this computer", r)
		}
		fmt.Fprintf(a.out, "  There is no folder %s on this computer. Give a folder or drive (like C:\\ or %s), or press Enter.\n", r, home)
	}
	var found []string
	search := func(roots []string, label string) error {
		fmt.Fprintf(a.out, "Searching %s for %s. This can take up to a minute...\n", label, name)
		var err error
		found, err = locate.Find(name, roots, locate.Options{})
		if errors.Is(err, locate.ErrTimeout) && len(found) == 0 {
			return fmt.Errorf("could not find %s in time; give its folder path instead", name)
		}
		return nil
	}
	if root != "" {
		if err := search([]string{root}, root); err != nil {
			return "", err
		}
	} else {
		if home != "" {
			if err := search([]string{home}, "your home folder ("+home+")"); err != nil {
				return "", err
			}
		}
		if len(found) == 0 {
			drives := locate.Drives()
			fmt.Fprintf(a.out, "Not in your home folder. Next I'd search everywhere on this computer (%s).\n", strings.Join(drives, " "))
			ok, err := a.yesNo("Search everywhere? (y/n)", "y")
			if err != nil {
				return "", err
			}
			if !ok {
				return "", fmt.Errorf("%s is not in your home folder; give its folder path instead", name)
			}
			if err := search(drives, "everywhere"); err != nil {
				return "", err
			}
		}
	}
	switch len(found) {
	case 0:
		return "", fmt.Errorf("found no git folder named %s; give its folder path instead", name)
	case 1:
		ok, err := a.yesNo(fmt.Sprintf("Found %s. Use it? (y/n)", found[0]), "y")
		if err != nil {
			return "", err
		}
		if !ok {
			return "", errors.New("then give the service's folder path")
		}
		return found[0], nil
	}
	fmt.Fprintf(a.out, "Found %d folders named %s:\n", len(found), name)
	for i, p := range found {
		fmt.Fprintf(a.out, "  %d) %s\n", i+1, p)
	}
	nums := make([]string, len(found))
	for i := range found {
		nums[i] = strconv.Itoa(i + 1)
	}
	pick, err := a.choose("Which one? (number)", "1", nums...)
	if err != nil {
		return "", err
	}
	n, _ := strconv.Atoi(pick)
	return found[n-1], nil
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
	var chosen string
	_, err := a.askValid("Agent", def, func(pick string) error {
		if pick == "" {
			return fmt.Errorf("pick a number from 1 to %d, or type an agent's command line", len(choices))
		}
		if n, err := strconv.Atoi(pick); err == nil {
			if n < 1 || n > len(choices) {
				return fmt.Errorf("pick a number from 1 to %d", len(choices))
			}
			pick = choices[n-1]
		}
		agent.Select(pick)
		if err := agent.Check(); err != nil {
			return err
		}
		chosen = pick
		return nil
	})
	return chosen, err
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
	mem *memory // nil: answers are not saved
}

// ask asks one of the guided questions. The answer is saved at once, so a
// later `tak` can continue from here; when continuing, a saved answer is
// reused (or offered as the default when the person chose to change answers).
func (a asker) ask(q, def string) (string, error) {
	if a.mem != nil {
		if v, ok := a.mem.saved[q]; ok {
			if a.mem.reuse {
				fmt.Fprintf(a.out, "%s: %s (saved)\n", q, short(v))
				a.mem.keep(q, v)
				return v, nil
			}
			def = v
		}
	}
	v, err := a.confirm(q, def)
	if err == nil && a.mem != nil {
		a.mem.keep(q, v)
	}
	return v, err
}

// confirm prints a question, reads one line and returns def when it is empty.
// Its answer is never saved or replayed: approvals are asked every time.
func (a asker) confirm(q, def string) (string, error) {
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
// askGatesHere makes every gate ask the person at this terminal ("Approve this
// step?") instead of waiting for `tak approve`, and returns the undo. It does
// nothing when tak runs inside an AI coding agent, which must never answer its
// own gates.
func askGatesHere(a asker) func() {
	if terminalPrompt != nil || underAgent() {
		return func() {}
	}
	terminalPrompt = func(r gate.Request) (bool, error) {
		if r.Confirm != "" {
			return a.typeToConfirm(r.Confirm)
		}
		return a.yesNo("Approve this step? (y/n)", "")
	}
	return func() { terminalPrompt = nil }
}

// underAgent reports whether tak was started by an AI coding agent's shell.
func underAgent() bool {
	for _, v := range []string{"CLAUDECODE", "GEMINI_CLI", "CODEX_SANDBOX", "TAKSHA_AGENT_RUN"} {
		if os.Getenv(v) != "" {
			return true
		}
	}
	return false
}

func interactive() bool {
	fi, err := os.Stdin.Stat()
	return err == nil && fi.Mode()&os.ModeCharDevice != 0
}

// ghLogin is the GitHub account gh is signed in to, or "".
func ghLogin() string {
	if !findTool("gh") {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	b, err := exec.CommandContext(ctx, "gh", "api", "user", "--jq", ".login").Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// seed makes the guided questions that ask for the prompt use the one the
// person already typed, so it is not asked twice.
func (m *memory) seed(prompt string) {
	if m.saved == nil {
		m.saved = map[string]string{}
	}
	m.saved["Your prompt"] = prompt
	m.saved["Your requirements"] = prompt
	m.reuse = true
}

func footprintWaiting(root string) []int {
	r, ok := footprint.Load(root)
	if !ok {
		return nil
	}
	return r.Waiting()
}

// askBase asks which branch to start from. In a local folder tak looks at
// what was typed: a real branch is used; a near-miss of one ("mian") is
// offered as a correction; a name git would refuse, or a protected one that
// does not exist, is explained; anything else is offered as the new work
// branch (with a feature/ prefix when it has none), started from the default
// base. The branch gate still asks before anything is created. It returns the
// base and, when a new branch is to be created, its name.
func askBase(a asker, path, def string, branches []string) (base, newBranch string, err error) {
	if path == "" {
		base, err = a.askValid("Base branch to start from", def, checkBase(path, branches))
		return base, "", err
	}
	local := localBranchNames(path)
	for {
		v, err := a.askValid("Base branch to start from", def, func(v string) error {
			if v == "" {
				return errors.New("a base branch is needed, like main")
			}
			return nil
		})
		if err != nil {
			return "", "", err
		}
		if contains(local, v) {
			return v, "", nil
		}
		if near := closestBranch(v, local); near != "" {
			ok, err := a.yesNo(fmt.Sprintf("There is no branch %s. Did you mean %s?", v, near), "y")
			if err != nil {
				return "", "", err
			}
			if ok {
				return near, "", nil
			}
		}
		if gitflow.Protected[v] {
			fmt.Fprintf(a.out, "There is no branch %s in %s, and %s is a protected name: work happens on a feature branch. Type an existing branch, or a new name like feature/add-retry.\n", v, filepath.Base(path), v)
			continue
		}
		name := v
		if sug := suggestBranch(v, local); sug == "" {
			fmt.Fprintf(a.out, "There is no branch %s, and nothing usable is left to build a branch name from. Type an existing branch, or a new name like feature/ABC-123-add-retry.\n", v)
			continue
		} else if sug != v {
			ok, err := a.yesNo(fmt.Sprintf("There is no branch %s. Branch names here are lowercase with an allowed prefix (feature/, bugfix/, hotfix/, chore/, ...). Use %s as the new branch? (n keeps %s)", v, sug, v), "y")
			if err != nil {
				return "", "", err
			}
			if ok {
				name = sug
			}
		}
		if err := gitflow.ValidBranch(name); err != nil {
			fmt.Fprintf(a.out, "There is no branch %s, and git would not accept it as a new name (%v). Use letters, digits, - _ . and / only, with no spaces: like feature/add-retry.\n", v, err)
			continue
		}
		// A new work branch starts from the integration branch (the remote's
		// default, else main, master or develop), never from another feature
		// branch. Only a repo with none of those falls back to what is checked out.
		from := integrationBranch(path, local)
		if from == "" {
			from = def
			if !contains(local, from) {
				from = ""
			}
		}
		if from == "" {
			fmt.Fprintf(a.out, "There is no branch %s in %s.\n", v, filepath.Base(path))
			continue
		}
		ok, err := a.yesNo(fmt.Sprintf("There is no branch %s. Create %s as your new work branch, starting from %s?", v, name, from), "y")
		if err != nil {
			return "", "", err
		}
		if ok {
			return from, name, nil
		}
	}
}

// connectionCheck offers the read-only connection check after the coding is
// done and before the PR. At a terminal the gate asks inline; declining skips
// it. Anywhere else the check is left for the person to run on purpose.
func connectionCheck(in *bufio.Reader, out io.Writer) error {
	if terminalPrompt == nil {
		fmt.Fprintln(out, "Next, when your credentials are set: `tak check` tries the connection (read only, after your approval).")
		return nil
	}
	err := runCLI([]string{"check"}, in, out)
	if errors.Is(err, gate.ErrDeclined) {
		fmt.Fprintln(out, "Skipped the connection check. Run `tak check` any time.")
		return nil
	}
	return err
}
