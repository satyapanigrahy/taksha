package gate

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func newGate(t *testing.T) (*Gate, *bytes.Buffer) {
	t.Helper()
	var out bytes.Buffer
	return &Gate{Out: &out, Root: t.TempDir(), Args: []string{"change", "merge", "7"}}, &out
}

func TestAskSavesPendingAndStops(t *testing.T) {
	g, out := newGate(t)
	err := g.Ask(Request{Step: "merge", Title: "Merge PR 7", Ref: "7"})
	if !errors.Is(err, ErrPending) {
		t.Fatalf("want ErrPending, got %v", err)
	}
	if !strings.Contains(out.String(), "tak approve") {
		t.Fatalf("output should tell the user to run tak approve:\n%s", out)
	}
	p, err := Load(g.Root)
	if err != nil || p.Request.Step != "merge" || strings.Join(p.Args, " ") != "change merge 7" {
		t.Fatalf("pending not saved correctly: %+v %v", p, err)
	}
}

func TestApproveIsOneShot(t *testing.T) {
	g, _ := newGate(t)
	_ = g.Ask(Request{Step: "merge", Title: "Merge PR 7", Ref: "7"})
	p, err := Approve(g.Root, "")
	if err != nil {
		t.Fatal(err)
	}
	ok := g.WithApproval(p)
	if err := ok.Ask(Request{Step: "merge", Ref: "7"}); err != nil {
		t.Fatalf("approved step should pass: %v", err)
	}
	if err := ok.Ask(Request{Step: "merge", Ref: "7"}); !errors.Is(err, ErrPending) {
		t.Fatalf("approval must not be reused, got %v", err)
	}
	if _, err := Approve(g.Root, ""); err != nil {
		t.Fatalf("the reused attempt should have created a new pending request: %v", err)
	}
	if _, err := Approve(g.Root, ""); !errors.Is(err, ErrNoPending) {
		t.Fatalf("want ErrNoPending, got %v", err)
	}
}

func TestApprovalOnlyCoversItsOwnStep(t *testing.T) {
	g, _ := newGate(t)
	_ = g.Ask(Request{Step: "merge", Ref: "7"})
	p, _ := Approve(g.Root, "")
	if err := g.WithApproval(p).Ask(Request{Step: "merge", Ref: "8"}); !errors.Is(err, ErrPending) {
		t.Fatalf("approval for PR 7 must not merge PR 8, got %v", err)
	}
}

func TestConfirmRequired(t *testing.T) {
	g, _ := newGate(t)
	g.AutoApprove = true // must not bypass a confirm
	_ = g.Ask(Request{Step: "destroy", Ref: "orders-api", Confirm: "orders-api"})
	if _, err := Approve(g.Root, "yes"); err == nil {
		t.Fatal("wrong confirmation should fail")
	}
	if _, err := Approve(g.Root, "orders-api"); err != nil {
		t.Fatalf("right confirmation should pass: %v", err)
	}
}

func TestRejectAndExpiry(t *testing.T) {
	g, _ := newGate(t)
	_ = g.Ask(Request{Step: "branch", Ref: "x"})
	if _, err := Reject(g.Root); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(g.Root); !errors.Is(err, ErrNoPending) {
		t.Fatalf("reject should clear the request, got %v", err)
	}
	_ = g.Ask(Request{Step: "branch", Ref: "x"})
	old := time.Now().Add(-TTL - time.Minute)
	p, _ := Load(g.Root)
	p.Created = old
	_ = save(g.Root, p)
	if _, err := Approve(g.Root, ""); err == nil || !strings.Contains(err.Error(), "expired") {
		t.Fatalf("expired request should be refused, got %v", err)
	}
}

func TestAuditLogRecordsDecisions(t *testing.T) {
	g, _ := newGate(t)
	_ = g.Ask(Request{Step: "merge", Ref: "7"})
	_, _ = Approve(g.Root, "")
	_ = g.Ask(Request{Step: "merge", Ref: "8"})
	_, _ = Reject(g.Root)
	b, err := os.ReadFile(filepath.Join(g.Root, ".taksha", "log.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	if !strings.Contains(s, `"approved":true`) || !strings.Contains(s, `"approved":false`) {
		t.Fatalf("audit log should hold both decisions:\n%s", s)
	}
}

func TestPromptYesApprovesAndAudits(t *testing.T) {
	g, out := newGate(t)
	asked := 0
	g.Prompt = func(Request) (bool, error) { asked++; return true, nil }
	if err := g.Ask(Request{Step: "pr", Title: "Open PR", Ref: "x"}); err != nil {
		t.Fatal(err)
	}
	if asked != 1 || !strings.Contains(out.String(), "== Gate: pr ==") {
		t.Fatalf("prompt not shown: asked=%d\n%s", asked, out)
	}
	if _, err := Load(g.Root); !errors.Is(err, ErrNoPending) {
		t.Fatalf("terminal approval must not leave a pending request: %v", err)
	}
	log, _ := os.ReadFile(filepath.Join(g.Root, ".taksha", "log.jsonl"))
	if !strings.Contains(string(log), `"approved":true`) || !strings.Contains(string(log), "(terminal)") {
		t.Fatalf("audit missing: %s", log)
	}
}

func TestPromptNoDeclines(t *testing.T) {
	g, _ := newGate(t)
	g.Prompt = func(Request) (bool, error) { return false, nil }
	if err := g.Ask(Request{Step: "repo", Title: "Create repo", Ref: "a/b"}); !errors.Is(err, ErrDeclined) {
		t.Fatalf("want ErrDeclined, got %v", err)
	}
	log, _ := os.ReadFile(filepath.Join(g.Root, ".taksha", "log.jsonl"))
	if !strings.Contains(string(log), `"approved":false`) {
		t.Fatalf("a no must be audited: %s", log)
	}
}
