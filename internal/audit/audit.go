// Package audit writes an append-only record of every gate decision.
package audit

import (
	"encoding/json"
	"os"
	"path/filepath"
	"time"
)

// Entry is one line of .taksha/log.jsonl.
type Entry struct {
	Time     time.Time `json:"time"`
	Step     string    `json:"step"`
	Summary  string    `json:"summary"`
	Approved bool      `json:"approved"`
	By       string    `json:"by"`
	Ref      string    `json:"ref,omitempty"`
}

// Dir is where the audit log lives, relative to the working directory.
const Dir = ".taksha"

// Write appends e to <root>/.taksha/log.jsonl, creating it if needed.
func Write(root string, e Entry) error {
	if e.Time.IsZero() {
		e.Time = time.Now().UTC()
	}
	if e.By == "" {
		e.By = currentUser()
	}
	dir := filepath.Join(root, Dir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(dir, "log.jsonl"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	return json.NewEncoder(f).Encode(e)
}

// User is who is running tak, for the audit log.
func User() string { return currentUser() }

func currentUser() string {
	u := "unknown"
	for _, k := range []string{"TAKSHA_USER", "USER", "USERNAME"} {
		if v := os.Getenv(k); v != "" {
			u = v
			break
		}
	}
	// TAKSHA_VIA names where the decision was made, e.g. "web" for tak serve.
	if via := os.Getenv("TAKSHA_VIA"); via != "" {
		u += " (" + via + ")"
	}
	return u
}
