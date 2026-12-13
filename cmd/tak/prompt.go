package main

import (
	"fmt"
	"io"
	"strings"

	"github.com/satyapanigrahy/taksha/internal/agent"
	"github.com/satyapanigrahy/taksha/internal/audit"
	"github.com/satyapanigrahy/taksha/internal/footprint"
)

// promptPlan is the result of reading what the person typed at the first
// question: which guided flow to continue with, the prompt to carry into it,
// and extra plan lines for AWS items tak will create at their own gates.
type promptPlan struct {
	choice    string // "1" new, "2" existing, "" show the menu
	prompt    string
	extraPlan []string
	stop      bool // the person must create something first; the run is saved
}

// planFromPrompt asks the AI agent (read-only) what the prompt would create,
// shows it, and lets the person decide for each AWS item: use an existing one,
// let tak create it, or create it themselves. Nothing is created here.
func planFromPrompt(a asker, root, prompt string) (promptPlan, error) {
	out := a.out
	if err := agent.Check(); err != nil {
		return promptPlan{}, fmt.Errorf("tak needs an AI agent to read your description, and found a problem:\n%v\nOr type 1 or 2 to use the menu instead", err)
	}
	fmt.Fprintf(out, "\nReading your request with %s (it can only read, it changes nothing)...\n", agent.Name())
	fp, err := footprint.Classify(prompt, agent.Query)
	if err != nil {
		return promptPlan{}, fmt.Errorf("could not work out what this would create: %w\nNothing was changed. Try again, or type 1 or 2 to use the menu", err)
	}
	showFootprint(out, fp)
	if fp.Unsure && len(fp.AWSItems()) == 0 {
		fmt.Fprintln(out, "\nYour request is too vague for tak to rule out changes on AWS.")
		yes, err := a.yesNo("Does it involve anything on AWS? (y/n)", "n")
		if err != nil {
			return promptPlan{}, err
		}
		if yes {
			fmt.Fprintln(out, "Say which resources you mean (for example \"a Postgres database and an SQS queue\"), then run `tak` again. Nothing was changed.")
			return promptPlan{stop: true}, nil
		}
	}
	pp := promptPlan{prompt: prompt}
	if len(fp.Needs) > 0 {
		pp.extraPlan = append(pp.extraPlan, "Your cloud team must grant: "+strings.Join(fp.Needs, "; "))
	}
	switch fp.Intent {
	case "new":
		pp.choice = "1"
	case "change":
		pp.choice = "2"
	default:
		fmt.Fprintf(out, "\nThis looks like \"%s\" work. Pick the closest guided flow:\n", fp.Intent)
	}
	return pp, nil
}

func showFootprint(out io.Writer, fp footprint.Footprint) {
	fmt.Fprintf(out, "\nUnderstood as: %s", fp.Intent)
	if fp.Note != "" {
		fmt.Fprintf(out, " (%s)", fp.Note)
	}
	fmt.Fprintln(out)
	var aws, repo, gh []string
	for _, it := range fp.Items {
		switch it.Group {
		case footprint.Repo:
			repo = append(repo, strings.TrimSpace(it.Kind+" "+it.Name))
		case footprint.GitHub:
			gh = append(gh, strings.TrimSpace(it.Kind+" "+it.Name))
		default:
			aws = append(aws, strings.TrimSpace(it.Kind+" "+it.Name))
		}
	}
	fmt.Fprintln(out, "tak only connects things that already exist. It never creates cloud resources.")
	if len(aws) > 0 {
		fmt.Fprintln(out, "Connects to (on AWS): "+strings.Join(aws, ", "))
	}
	if len(repo) > 0 {
		fmt.Fprintln(out, "Changes in your repo: "+strings.Join(repo, ", "))
	}
	if len(gh) > 0 {
		fmt.Fprintln(out, "On GitHub: "+strings.Join(gh, ", "))
	}
	if len(fp.Needs) > 0 {
		fmt.Fprintln(out, "Your cloud team must grant: "+strings.Join(fp.Needs, "; "))
	}
	if fp.Unsure {
		fmt.Fprintln(out, "(Your request is vague, so this may be incomplete.)")
	}
}

func describe(it footprint.Item) string {
	s := it.Kind
	if it.Name != "" {
		s += " " + it.Name
	}
	if it.Detail != "" {
		s += ": " + it.Detail
	}
	return s
}

// printChecklist lists what a run saved by an older tak still waits for.
func printChecklist(out io.Writer, run footprint.Run) {
	fmt.Fprintln(out, "\nStill waiting on AWS (from an older tak):")
	for n, i := range run.Waiting() {
		fmt.Fprintf(out, "  %d. %s\n", n+1, run.Items[i].Guide())
	}
	fmt.Fprintln(out, "When they exist, run `tak` here again.")
}

// resumeRun picks up a saved prompt run. It asks whether each waiting item now
// exists. It returns done=false while anything is still missing.
func resumeRun(a asker, root string) (run footprint.Run, found, done bool, err error) {
	run, found = footprint.Load(root)
	if !found {
		return run, false, false, nil
	}
	fmt.Fprintf(a.out, "Last time (%s) you asked: %s\n", run.Saved.Local().Format("2 Jan 15:04"), short(run.Prompt))
	for _, i := range run.Waiting() {
		it := &run.Items[i]
		yes, err := a.yesNo(fmt.Sprintf("Have you created %s? (y/n)", strings.TrimSpace(it.Kind+" "+it.Name)), "n")
		if err != nil {
			return run, true, false, err
		}
		if yes {
			it.Status = footprint.Done
			_ = audit.Write(root, audit.Entry{Step: "footprint", Summary: fmt.Sprintf("%s %s: created by you", it.Kind, it.Name),
				Approved: true, Ref: it.Kind + "/" + it.Name, By: audit.User() + " (terminal)"})
		}
	}
	if err := footprint.Save(root, run); err != nil {
		return run, true, false, err
	}
	if len(run.Waiting()) > 0 {
		printChecklist(a.out, run)
		return run, true, false, nil
	}
	return run, true, true, nil
}
