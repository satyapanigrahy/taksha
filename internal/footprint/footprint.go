// Package footprint works out what a person's prompt would create or change
// (AWS resources, repo files, GitHub objects) before anything runs, and keeps
// a small run record so an interrupted run can resume. When every item is
// created or verified, the record is deleted and tracking stops.
package footprint

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/satyapanigrahy/taksha/internal/audit"
)

// Groups of things a prompt can create.
const (
	AWS    = "aws"
	Repo   = "repo"
	GitHub = "github"
)

// Item statuses.
const (
	Pending  = "pending"  // not decided yet
	Existing = "existing" // the person points at one that already exists
	Tak      = "tak"      // tak will create it behind its own gates
	You      = "you"      // the person creates it; the run waits
	Done     = "done"     // created or confirmed
)

// Item is one thing the prompt would create or change.
type Item struct {
	Group    string `json:"group"`
	Kind     string `json:"kind"`   // e.g. postgres, bucket, queue, ecs-service, iam-role
	Name     string `json:"name"`   // suggested name
	Detail   string `json:"detail"` // why, or the settings that matter
	Status   string `json:"status"`
	Existing string `json:"existing,omitempty"` // name or ARN when Status is existing
}

// Footprint is what the prompt would do.
type Footprint struct {
	Intent string `json:"intent"` // new, change, publish, deploy or other
	Items  []Item `json:"items"`
	Unsure bool   `json:"unsure"` // true: the prompt is too vague to rule out cloud changes
	Note   string `json:"note,omitempty"`
	// Needs is access someone with cloud permissions must grant (a secret
	// read, network access). tak never creates or changes cloud resources.
	Needs []string `json:"needs,omitempty"`
}

// Query asks a read-only AI agent a question and returns its answer.
type Query func(prompt string) (string, error)

// Instruction is what the agent is told. It must answer with JSON only.
// tak only connects services to resources that already exist: it never
// creates cloud resources, so the answer lists what to connect to and what
// access someone else must grant.
func Instruction(prompt string) string {
	return "You are the planning step of a tool that connects an existing service to EXISTING cloud resources. " +
		"The tool never creates or changes cloud resources: a company's cloud team does that. " +
		"Do not change any files and do not run commands. Be brief. " +
		"Read the user's request below and answer with one JSON object and nothing else, in this shape: " +
		`{"intent":"new|change|publish|deploy|other","unsure":false,"note":"one short sentence","items":[{"group":"aws|repo|github","kind":"postgres","name":"suggested-name","detail":""}],"needs":["short access someone must grant"]}. ` +
		`"items" with group "aws" are ONLY the existing resources the service must connect to (a database, queue, bucket, secret, cache, topic), at most 5, with no detail. ` +
		`Never list IAM roles, security groups, networking, log groups or anything that would be created or changed in the cloud as items: put the access the service needs in "needs" (at most 4 short phrases, for example "read access to the database secret", "network access from the service to the database"). ` +
		`Group "repo" items are the code and config changes in the service's repo, at most 4, short names only (for example "database driver", "connection code", "config"). ` +
		"Set \"unsure\" to true only if the request is too vague to tell what to connect to. " +
		"intent: new = build a new service, change = change an existing service, publish = push existing code to GitHub, deploy = run or deploy it in the cloud, other = anything else.\n\nUser's request:\n" + prompt
}

// Parse reads the agent's answer. Unknown groups count as AWS and an unknown
// intent as other, so a strange answer never hides a cloud change.
func Parse(out string) (Footprint, error) {
	i, j := strings.Index(out, "{"), strings.LastIndex(out, "}")
	if i < 0 || j <= i {
		return Footprint{}, errors.New("the agent did not answer with a plan")
	}
	var f Footprint
	if err := json.Unmarshal([]byte(out[i:j+1]), &f); err != nil {
		return Footprint{}, fmt.Errorf("could not read the agent's plan: %w", err)
	}
	switch f.Intent = strings.ToLower(strings.TrimSpace(f.Intent)); f.Intent {
	case "new", "change", "publish", "deploy", "other":
	default:
		f.Intent = "other"
	}
	for k := range f.Items {
		it := &f.Items[k]
		switch it.Group = strings.ToLower(strings.TrimSpace(it.Group)); it.Group {
		case AWS, Repo, GitHub:
		default:
			it.Group = AWS
		}
		it.Kind = strings.TrimSpace(it.Kind)
		if it.Kind == "" {
			it.Kind = "resource"
		}
		it.Status = Pending
	}
	if len(f.Needs) > 6 {
		f.Needs = f.Needs[:6]
	}
	return f, nil
}

// Classify runs the question through ask and parses the answer.
func Classify(prompt string, ask Query) (Footprint, error) {
	out, err := ask(Instruction(prompt))
	if err != nil {
		return Footprint{}, err
	}
	return Parse(out)
}

// AWSItems returns the AWS items, as indexes into f.Items.
func (f Footprint) AWSItems() []int {
	var idx []int
	for i, it := range f.Items {
		if it.Group == AWS {
			idx = append(idx, i)
		}
	}
	return idx
}

// TakCanCreate reports whether tak itself can create this kind today. Only the
// service host, through `tak deploy` and its apply gate, is built so far;
// everything else is guided.
func TakCanCreate(kind string) bool {
	switch strings.ToLower(kind) {
	case "ecs-service", "ecs", "container-service", "app-runner":
		return true
	}
	return false
}

// Guide is the exact checklist line for something the person creates.
func (it Item) Guide() string {
	s := fmt.Sprintf("Create %s", it.Kind)
	if it.Name != "" {
		s += " named " + it.Name
	}
	if it.Detail != "" {
		s += " (" + it.Detail + ")"
	}
	return s
}

// Run is the saved record of a prompt that has not finished.
type Run struct {
	Prompt string `json:"prompt"`
	Footprint
	Saved time.Time `json:"saved"`
}

func file(root string) string { return filepath.Join(root, audit.Dir, "run.json") }

// Save writes the run record.
func Save(root string, r Run) error {
	r.Saved = time.Now().UTC()
	b, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(file(root)), 0o755); err != nil {
		return err
	}
	return os.WriteFile(file(root), b, 0o600)
}

// Load reads the run record. ok is false when none is saved.
func Load(root string) (Run, bool) {
	var r Run
	b, err := os.ReadFile(file(root))
	if err != nil || json.Unmarshal(b, &r) != nil || r.Prompt == "" {
		return r, false
	}
	return r, true
}

// Clear deletes the run record: tracking stops.
func Clear(root string) { _ = os.Remove(file(root)) }

// Waiting lists the items the person still has to create.
func (r Run) Waiting() []int {
	var idx []int
	for i, it := range r.Items {
		if it.Status == You {
			idx = append(idx, i)
		}
	}
	return idx
}
