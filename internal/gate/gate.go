// Package gate implements Taksha's human approval gates.
//
// Every step that changes something outside the developer's working copy
// (creating a branch, merging, committing a pipeline, applying or destroying
// infrastructure) must pass a gate. A gate shows what will happen and waits
// for the approval word ("approve" by default). Anything else is a "no".
package gate

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/satyapanigrahy/taksha/internal/audit"
)

// DefaultWord is what the user types to approve a gate.
const DefaultWord = "approve"

// WordEnv overrides the approval word, e.g. TAKSHA_APPROVE_WORD=astu.
const WordEnv = "TAKSHA_APPROVE_WORD"

// reflexWords are refused as approval words: people type them without reading.
var reflexWords = map[string]bool{"y": true, "yes": true, "ok": true, "okay": true, "sure": true}

// Word returns the approval word: TAKSHA_APPROVE_WORD if set and safe,
// otherwise DefaultWord. Words shorter than 3 letters or reflex answers
// such as "y" or "yes" fall back to the default.
func Word() string {
	w := strings.TrimSpace(os.Getenv(WordEnv))
	if len(w) < 3 || reflexWords[strings.ToLower(w)] || strings.ContainsAny(w, " \t") {
		return DefaultWord
	}
	return w
}

// ErrDeclined is returned when the user does not approve.
var ErrDeclined = errors.New("not approved")

// Gate asks for approval on In and prints to Out.
type Gate struct {
	In   io.Reader
	Out  io.Writer
	Root string // where the audit log is written
	// AutoApprove skips the prompt. Only allowed for dev environments;
	// callers must enforce that.
	AutoApprove bool
	reader      *bufio.Reader
}

// Request describes one decision.
type Request struct {
	Step    string   // short id, e.g. "merge", "apply"
	Title   string   // one line shown to the user
	Details []string // what will happen
	Ref     string   // commit, PR number or plan hash
	// Confirm, when set, must be typed instead of the approval word.
	// Used for destructive steps such as destroy.
	Confirm string
}

// Ask shows the request and returns nil only on approval.
func (g *Gate) Ask(r Request) error {
	if g.reader == nil {
		g.reader = bufio.NewReader(g.In)
	}
	fmt.Fprintf(g.Out, "\n== Gate: %s ==\n%s\n", r.Step, r.Title)
	for _, d := range r.Details {
		fmt.Fprintf(g.Out, "  - %s\n", d)
	}
	want := Word()
	if r.Confirm != "" {
		want = r.Confirm
	}
	approved := false
	if g.AutoApprove && r.Confirm == "" {
		fmt.Fprintln(g.Out, "Auto-approved (--yes, dev only).")
		approved = true
	} else {
		fmt.Fprintf(g.Out, "Type %q to approve, anything else to stop: ", want)
		line, err := g.reader.ReadString('\n')
		if err != nil && err != io.EOF {
			return err
		}
		approved = strings.TrimSpace(line) == want
	}
	if err := audit.Write(g.Root, audit.Entry{Step: r.Step, Summary: r.Title, Approved: approved, Ref: r.Ref}); err != nil {
		fmt.Fprintf(g.Out, "warning: could not write audit log: %v\n", err)
	}
	if !approved {
		fmt.Fprintln(g.Out, "Stopped. Nothing was changed.")
		return ErrDeclined
	}
	fmt.Fprintln(g.Out, "Approved.")
	return nil
}
