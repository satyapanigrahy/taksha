// Package gate implements Taksha's human approval gates.
//
// Every step that changes something outside the developer's working copy
// (creating a branch, publishing a repo, merging, applying or destroying
// infrastructure) passes a gate. A gated command does not act on the first
// run: it shows what it will do, saves a pending request in
// .taksha/pending.json and stops. The human then runs `tak approve` to carry
// it out, or `tak reject` to drop it.
package gate

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/satyapanigrahy/taksha/internal/audit"
)

// ErrPending is returned when a step is waiting for `tak approve`.
var ErrPending = errors.New("waiting for approval")

// ErrNoPending is returned by Approve and Reject when nothing is waiting.
var ErrNoPending = errors.New("nothing is waiting for approval")

// ErrDeclined means a person answered "no" at a gate in the terminal.
var ErrDeclined = errors.New("stopped at the gate; nothing was changed")

// TTL is how long a pending request stays valid.
const TTL = 30 * time.Minute

// Request describes one decision.
type Request struct {
	Step    string   `json:"step"`    // short id, e.g. "merge", "apply"
	Title   string   `json:"title"`   // one line shown to the user
	Details []string `json:"details"` // what will happen
	Ref     string   `json:"ref"`     // commit, PR number or plan hash
	// Confirm, when set, must be typed at `tak approve` (e.g. the service
	// name before a destroy).
	Confirm string `json:"confirm,omitempty"`
}

// Pending is a request saved for `tak approve`.
type Pending struct {
	ID      string    `json:"id"`
	Request Request   `json:"request"`
	Args    []string  `json:"args"` // tak arguments to re-run once approved
	Dir     string    `json:"dir"`  // working directory to re-run in
	Created time.Time `json:"created"`
}

// Gate checks approvals for one tak invocation.
type Gate struct {
	Out  io.Writer
	Root string   // where .taksha/ lives (pending + audit log)
	Args []string // this invocation's arguments, saved for re-run
	// AutoApprove passes every gate without Confirm. Callers allow it only
	// in dev environments.
	AutoApprove bool
	// Prompt, when set, asks the person at the terminal instead of saving a
	// pending request. tak sets it only when stdin is a real terminal, so a
	// script or an AI agent can never answer it. It returns true for yes.
	Prompt func(Request) (bool, error)
	// approved is set by `tak approve` for the re-run it starts.
	approved *Pending
}

// WithApproval returns a copy of g that passes the gate for p once.
func (g *Gate) WithApproval(p *Pending) *Gate {
	c := *g
	c.approved = p
	return &c
}

// ApprovedRef returns the Ref that `tak approve` approved for step in this
// run, or "". Steps whose input is a saved artifact (a Terraform plan) use it
// to carry out exactly what was approved instead of planning again.
func (g *Gate) ApprovedRef(step string) string {
	if g.approved != nil && g.approved.Request.Step == step {
		return g.approved.Request.Ref
	}
	return ""
}

// Ask returns nil if the step may go ahead now. Otherwise it saves a pending
// request, tells the user how to approve it, and returns ErrPending.
func (g *Gate) Ask(r Request) error {
	if g.approved != nil && g.approved.Request.Step == r.Step && g.approved.Request.Ref == r.Ref {
		g.approved = nil // one approval, one step
		return nil
	}
	if g.AutoApprove && r.Confirm == "" {
		fmt.Fprintf(g.Out, "Gate %s auto-approved (--yes, dev only): %s\n", r.Step, r.Title)
		return audit.Write(g.Root, audit.Entry{Step: r.Step, Summary: r.Title, Approved: true, Ref: r.Ref, By: "auto (--yes)"})
	}
	if g.Prompt != nil {
		fmt.Fprintf(g.Out, "\n== Gate: %s ==\n%s\n", r.Step, r.Title)
		for _, d := range r.Details {
			fmt.Fprintf(g.Out, "  - %s\n", d)
		}
		yes, err := g.Prompt(r)
		if err != nil {
			return err
		}
		if err := audit.Write(g.Root, audit.Entry{Step: r.Step, Summary: r.Title, Approved: yes, Ref: r.Ref, By: audit.User() + " (terminal)"}); err != nil {
			return err
		}
		if !yes {
			return ErrDeclined
		}
		return nil
	}
	p := Pending{ID: newID(), Request: r, Args: g.Args, Created: time.Now().UTC()}
	p.Dir, _ = os.Getwd()
	if err := save(g.Root, &p); err != nil {
		return err
	}
	fmt.Fprintf(g.Out, "\n== Gate: %s ==\n%s\n", r.Step, r.Title)
	for _, d := range r.Details {
		fmt.Fprintf(g.Out, "  - %s\n", d)
	}
	fmt.Fprintf(g.Out, "\nNothing has changed yet. Run `tak approve` to go ahead, or `tak reject` to cancel.\n")
	return ErrPending
}

// Load returns the pending request under root, if any.
func Load(root string) (*Pending, error) {
	b, err := os.ReadFile(path(root))
	if errors.Is(err, os.ErrNotExist) {
		return nil, ErrNoPending
	}
	if err != nil {
		return nil, err
	}
	var p Pending
	if err := json.Unmarshal(b, &p); err != nil {
		return nil, fmt.Errorf("reading pending approval: %w", err)
	}
	if time.Since(p.Created) > TTL {
		_ = os.Remove(path(root))
		return nil, fmt.Errorf("the pending %s request expired after %s; run the step again", p.Request.Step, TTL)
	}
	return &p, nil
}

// Approve takes the pending request under root, records the approval and
// removes it, so it can be used exactly once. typed is what the user entered
// when the request needs a confirmation.
func Approve(root, typed string) (*Pending, error) {
	p, err := Load(root)
	if err != nil {
		return nil, err
	}
	if p.Request.Confirm != "" && typed != p.Request.Confirm {
		return nil, fmt.Errorf("confirmation did not match %q; nothing was changed", p.Request.Confirm)
	}
	if err := os.Remove(path(root)); err != nil {
		return nil, err
	}
	return p, audit.Write(root, audit.Entry{Step: p.Request.Step, Summary: p.Request.Title, Approved: true, Ref: p.Request.Ref})
}

// Reject drops the pending request under root and records the decision.
func Reject(root string) (*Pending, error) {
	p, err := Load(root)
	if err != nil {
		return nil, err
	}
	if err := os.Remove(path(root)); err != nil {
		return nil, err
	}
	return p, audit.Write(root, audit.Entry{Step: p.Request.Step, Summary: p.Request.Title, Approved: false, Ref: p.Request.Ref})
}

func path(root string) string { return filepath.Join(root, audit.Dir, "pending.json") }

func save(root string, p *Pending) error {
	if err := os.MkdirAll(filepath.Join(root, audit.Dir), 0o755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path(root), b, 0o600)
}

func newID() string {
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
