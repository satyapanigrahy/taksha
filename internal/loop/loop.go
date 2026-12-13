// Package loop is the agent loop behind `tak agent`: a model picks the next
// tool, tak runs it, and the result goes back to the model, until the model
// says it is done. The guardrails are code, not prompt text: the model can
// only call tools in the registry, step 1 has read-only tools only, cloud
// tools refuse until the person has chosen a cloud, the plan must be
// approved, steps and prompt size are limited, and every decision is logged.
package loop

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/satyapanigrahy/taksha/internal/audit"
)

// Asker talks to the person.
type Asker interface {
	// Ask asks a question; options may be empty for a free answer.
	Ask(question string, options []string) (string, error)
	// Confirm asks a yes/no question.
	Confirm(question string) (bool, error)
}

// Tool is one thing the model may do. Every tool in step 1 is read-only.
type Tool struct {
	Name string
	Desc string // shown to the model, with the arguments
	// Cloud is "aws", "azure" or "gcp" when the tool talks to a cloud; such a
	// tool refuses until the person has chosen that cloud.
	Cloud string
	Run   func(s *Session, args map[string]string) (string, error)
}

// Session is the state tools can see.
type Session struct {
	Root  string
	Cloud string // set only by the choose_cloud tool, from the person's answer
	Asker Asker
}

// Config is one run.
type Config struct {
	Goal     string
	Root     string
	Brain    func(prompt string) (string, error)
	Asker    Asker
	Tools    []Tool
	Out      io.Writer
	MaxSteps int // default 15
	MaxChars int // total prompt characters sent, default 200000 (about 50k tokens)
}

// ErrStopped means the person chose not to go on.
var ErrStopped = errors.New("stopped by you")

type step struct {
	Tool   string
	Args   map[string]string
	Result string
}

type reply struct {
	Plan  []string          `json:"plan"`
	Tools []string          `json:"tools"`
	Tool  string            `json:"tool"`
	Args  map[string]string `json:"args"`
	Why   string            `json:"why"`
	Done  string            `json:"done"`
}

// Run runs the loop and returns the model's final summary.
func Run(cfg Config) (string, error) {
	if cfg.MaxSteps == 0 {
		cfg.MaxSteps = 15
	}
	if cfg.MaxChars == 0 {
		cfg.MaxChars = 200000
	}
	if cfg.Out == nil {
		cfg.Out = io.Discard
	}
	s := &Session{Root: cfg.Root, Asker: cfg.Asker}
	tools := map[string]Tool{}
	for _, t := range cfg.Tools {
		tools[t.Name] = t
	}
	l := &logger{root: cfg.Root}
	sent := 0
	ask := func(prompt string) (reply, error) {
		sent += len(prompt)
		raw, err := cfg.Brain(prompt)
		if err != nil {
			return reply{}, err
		}
		return parse(raw)
	}

	// 1. Plan first. The person approves the plan and the tools it names.
	plan, err := ask(prompt(cfg, nil, nil, true))
	if err != nil {
		return "", err
	}
	if len(plan.Plan) == 0 {
		return "", errors.New("the model did not give a plan, so nothing was run")
	}
	fmt.Fprintln(cfg.Out, "Plan:")
	for i, p := range plan.Plan {
		fmt.Fprintf(cfg.Out, "  %d. %s\n", i+1, p)
	}
	fmt.Fprintf(cfg.Out, "Tools it wants: %s\n", strings.Join(plan.Tools, ", "))
	ok, err := cfg.Asker.Confirm("Approve this plan? (it can only look, never change anything)")
	if err != nil {
		return "", err
	}
	l.log("plan", "", nil, strings.Join(plan.Plan, " | "), ok)
	if !ok {
		return "", ErrStopped
	}
	approved := map[string]bool{"ask_user": true, "choose_cloud": true}
	for _, n := range plan.Tools {
		approved[n] = true
	}

	// 2. The loop.
	var steps []step
	limit := cfg.MaxSteps
	for n := 0; ; n++ {
		if n >= limit || sent >= cfg.MaxChars {
			why := fmt.Sprintf("reached %d steps", n)
			if sent >= cfg.MaxChars {
				why = "used the prompt budget"
			}
			l.log("limit", "", nil, why, false)
			more, err := cfg.Asker.Confirm("The agent " + why + ". Allow 5 more steps?")
			if err != nil || !more {
				return "", fmt.Errorf("stopped: the agent %s", why)
			}
			limit += 5
			cfg.MaxChars += cfg.MaxChars / 4
		}
		r, err := ask(prompt(cfg, plan.Plan, steps, false))
		if err != nil {
			return "", err
		}
		if r.Done != "" {
			l.log("done", "", nil, r.Done, true)
			return r.Done, nil
		}
		t, known := tools[r.Tool]
		var res string
		switch {
		case !known:
			res = "refused: no such tool " + r.Tool + ". Use one from the list."
		case !approved[r.Tool]:
			yes, err := cfg.Asker.Confirm(fmt.Sprintf("The agent wants %s, which is not in the approved plan (%s). Allow?", r.Tool, r.Why))
			if err != nil {
				return "", err
			}
			if !yes {
				res = "refused: the person did not allow " + r.Tool
				break
			}
			approved[r.Tool] = true
			fallthrough
		default:
			if t.Cloud != "" && s.Cloud == "" {
				res = "refused: the cloud is not chosen. Call choose_cloud first; never assume one."
			} else if t.Cloud != "" && t.Cloud != s.Cloud {
				res = "refused: this tool is for " + t.Cloud + " but the person chose " + s.Cloud
			} else {
				fmt.Fprintf(cfg.Out, "-> %s %s\n", r.Tool, compact(r.Args))
				res, err = t.Run(s, r.Args)
				if err != nil {
					res = "error: " + err.Error()
				}
			}
		}
		if strings.HasPrefix(res, "refused") {
			fmt.Fprintln(cfg.Out, "   "+res)
		}
		l.log("tool", r.Tool, r.Args, firstLine(res), !strings.HasPrefix(res, "refused"))
		steps = append(steps, step{r.Tool, r.Args, res})
	}
}

func prompt(cfg Config, plan []string, steps []step, planning bool) string {
	var b strings.Builder
	b.WriteString("You are the planning brain of tak, a tool that connects existing services to existing cloud resources. You have no tools of your own; reply with ONE JSON object and nothing else.\n")
	b.WriteString("Goal: " + cfg.Goal + "\n\nTools you may ask tak to run (read-only):\n")
	for _, t := range cfg.Tools {
		b.WriteString("- " + t.Name + ": " + t.Desc + "\n")
	}
	b.WriteString("\nRules: never assume which cloud; call choose_cloud before any cloud tool. If a resource is missing or an answer is unclear, use ask_user. You cannot change anything; end by saying what the person should do next.\n")
	if planning {
		b.WriteString(`Reply now with the plan: {"plan":["step", ...],"tools":["tool names you expect to use"]}` + "\n")
		return b.String()
	}
	b.WriteString("Approved plan: " + strings.Join(plan, " | ") + "\n")
	if len(steps) > 0 {
		b.WriteString("\nSo far:\n")
		for i, s := range steps {
			fmt.Fprintf(&b, "%d. %s %s => %s\n", i+1, s.Tool, compact(s.Args), clip(s.Result, 2000))
		}
	}
	b.WriteString(`Reply with {"tool":"name","args":{"k":"v"},"why":"short reason"} for the next step, or {"done":"summary and what to do next"} when finished.` + "\n")
	return b.String()
}

func parse(raw string) (reply, error) {
	i, j := strings.Index(raw, "{"), strings.LastIndex(raw, "}")
	if i < 0 || j < i {
		return reply{}, fmt.Errorf("the model did not answer with JSON: %s", clip(raw, 200))
	}
	var r reply
	if err := json.Unmarshal([]byte(raw[i:j+1]), &r); err != nil {
		return reply{}, fmt.Errorf("could not read the model's answer: %w", err)
	}
	return r, nil
}

func compact(a map[string]string) string {
	if len(a) == 0 {
		return ""
	}
	b, _ := json.Marshal(a)
	return string(b)
}

func clip(s string, n int) string {
	if len(s) > n {
		return s[:n] + "...(cut)"
	}
	return s
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	return clip(s, 200)
}

// logger appends every decision to .taksha/agent-log.jsonl.
type logger struct{ root string }

func (l *logger) log(kind, tool string, args map[string]string, note string, ok bool) {
	dir := filepath.Join(l.root, audit.Dir)
	if os.MkdirAll(dir, 0o755) != nil {
		return
	}
	f, err := os.OpenFile(filepath.Join(dir, "agent-log.jsonl"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	json.NewEncoder(f).Encode(map[string]any{
		"time": time.Now().UTC(), "by": audit.User(), "kind": kind, "tool": tool,
		"args": args, "note": note, "ok": ok,
	})
}
