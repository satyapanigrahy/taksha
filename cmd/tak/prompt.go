package main

import (
	"errors"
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
	run := footprint.Run{Prompt: prompt, Footprint: fp}
	pp := promptPlan{prompt: prompt}
	for _, i := range fp.AWSItems() {
		it := &run.Items[i]
		if err := decide(a, it); err != nil {
			return promptPlan{}, err
		}
		_ = audit.Write(root, audit.Entry{Step: "footprint", Summary: fmt.Sprintf("%s %s: %s", it.Kind, it.Name, it.Status),
			Approved: it.Status != footprint.You, Ref: it.Kind + "/" + it.Name, By: audit.User() + " (terminal)"})
		if it.Status == footprint.Tak {
			pp.extraPlan = append(pp.extraPlan, fmt.Sprintf("AWS %s %s is created later by `tak deploy`, behind its apply gate", it.Kind, it.Name))
		}
	}
	if len(run.Waiting()) > 0 {
		if err := footprint.Save(root, run); err != nil {
			return promptPlan{}, err
		}
		printChecklist(out, run)
		pp.stop = true
		return pp, nil
	}
	if len(run.AWSItems()) > 0 {
		_ = footprint.Save(root, run)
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
	fmt.Fprintln(out, "\n\nThis is everything your request would create or change:")
	for _, g := range []struct{ id, label string }{{footprint.AWS, "On AWS"}, {footprint.Repo, "In your repo"}, {footprint.GitHub, "On GitHub"}} {
		n := 0
		for _, it := range fp.Items {
			if it.Group != g.id {
				continue
			}
			if n == 0 {
				fmt.Fprintf(out, "  %s:\n", g.label)
			}
			n++
			fmt.Fprintf(out, "    - %s\n", describe(it))
		}
		if n == 0 && g.id == footprint.AWS {
			fmt.Fprintln(out, "  On AWS: nothing")
		}
	}
	if fp.Unsure {
		fmt.Fprintln(out, "  (Your request is vague, so this list may be incomplete.)")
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

// decide asks what to do with one AWS item. Answers are not saved as guided
// answers: they go into the run record.
func decide(a asker, it *footprint.Item) error {
	canTak := footprint.TakCanCreate(it.Kind)
	fmt.Fprintf(a.out, "\nAWS %s\n", describe(*it))
	fmt.Fprintln(a.out, "  1) Use one that already exists")
	if canTak {
		fmt.Fprintln(a.out, "  2) Let tak create it (behind the apply gate; nothing is created until you approve)")
	} else {
		fmt.Fprintln(a.out, "  2) Let tak create it (not built yet for this kind: tak will guide you instead)")
	}
	fmt.Fprintln(a.out, "  3) I will create it myself (tak prints exactly what is needed, then waits)")
	for try := 1; try <= 5; try++ {
		v, err := a.confirm("Choose 1, 2 or 3", "")
		if err != nil {
			return err
		}
		switch v {
		case "1":
			for t := 1; t <= 5; t++ {
				ref, err := a.confirm("Name or ARN of the existing "+it.Kind, "")
				if err != nil {
					return err
				}
				if ref != "" {
					it.Existing, it.Status = ref, footprint.Existing
					return nil
				}
				fmt.Fprintln(a.out, "A name or ARN is needed. Type 3 at the last question if you want to create it instead.")
			}
			return errors.New("no name or ARN given")
		case "2":
			if canTak {
				it.Status = footprint.Tak
			} else {
				fmt.Fprintf(a.out, "tak cannot create %s yet, so you create it; tak waits and then continues.\n", it.Kind)
				it.Status = footprint.You
			}
			return nil
		case "3":
			it.Status = footprint.You
			return nil
		}
		fmt.Fprintf(a.out, "%q is not a choice. Type 1, 2 or 3.\n", v)
	}
	return errors.New("too many wrong answers")
}

func printChecklist(out io.Writer, run footprint.Run) {
	fmt.Fprintln(out, "\nCreate these on AWS yourself:")
	for n, i := range run.Waiting() {
		fmt.Fprintf(out, "  %d. %s\n", n+1, run.Items[i].Guide())
	}
	fmt.Fprintln(out, "Use your own AWS sign-in. tak never sees your credentials.")
	fmt.Fprintln(out, "This run is saved in .taksha/run.json. When they exist, run `tak` here again: it asks you to confirm each one, then carries on with your request.")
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
