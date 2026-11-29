// Package agent runs an AI coding agent on a feature branch to turn a
// person's prompt into code. Taksha does not write code itself: it hands the
// prompt to an agent the user already has (Claude Code by default), limited
// to editing files in one folder. Pushing, repos, PRs and merges stay behind
// Taksha's gates.
package agent

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
)

// Env selects the agent. Empty means Claude Code. Otherwise it is a command
// line; "{prompt}" is replaced by the prompt, or the prompt is appended as the
// last argument. Example: TAKSHA_AGENT="aider --yes --message".
const Env = "TAKSHA_AGENT"

// Trailer marks the commit that holds an agent's work for a prompt, so a
// re-run after `tak approve` does not run the agent twice.
const Trailer = "Taksha-Prompt"

// Claude Code: edits are accepted, but only these tools are allowed. No git
// push, no gh, no cloud CLIs.
var claudeTools = []string{
	"Read", "Edit", "Write", "Glob", "Grep",
	"Bash(mvn:*)", "Bash(./mvnw:*)", "Bash(gradle:*)", "Bash(./gradlew:*)",
	"Bash(go build:*)", "Bash(go test:*)", "Bash(go vet:*)", "Bash(gofmt:*)",
	"Bash(npm test:*)", "Bash(npm run:*)", "Bash(python3 -m pytest:*)", "Bash(cargo test:*)",
	"Bash(ls:*)", "Bash(cat:*)",
}

// Command returns the program and arguments that run the agent on prompt.
func Command(prompt string) (string, []string) {
	spec := strings.TrimSpace(os.Getenv(Env))
	if spec == "" || spec == "claude" {
		args := []string{"-p", prompt, "--permission-mode", "acceptEdits", "--allowedTools", strings.Join(claudeTools, ",")}
		return "claude", args
	}
	f := strings.Fields(spec)
	args := f[1:]
	replaced := false
	for i, a := range args {
		if strings.Contains(a, "{prompt}") {
			args[i] = strings.ReplaceAll(a, "{prompt}", prompt)
			replaced = true
		}
	}
	if !replaced {
		args = append(args, prompt)
	}
	return f[0], args
}

// Name is the agent's program name, for messages.
func Name() string {
	bin, _ := Command("")
	return bin
}

// Check reports whether the agent is installed, with a fix if it is not.
func Check() error {
	bin := Name()
	if _, err := exec.LookPath(bin); err != nil {
		if bin == "claude" {
			return errors.New("Claude Code is not installed: npm install -g @anthropic-ai/claude-code, then run `claude` once to sign in. Or set TAKSHA_AGENT to another coding agent")
		}
		return fmt.Errorf("%s (from %s) is not installed or not on PATH", bin, Env)
	}
	return nil
}

// Instructions wraps the person's prompt with the rules the agent must follow.
func Instructions(prompt, kind, branch, testCmd string, newService bool) string {
	var b strings.Builder
	if newService {
		fmt.Fprintf(&b, "This folder holds a freshly scaffolded %s service on git branch %s. Build the service the user describes below on top of it.\n\n", kind, branch)
	} else {
		fmt.Fprintf(&b, "This folder is an existing %s service on git branch %s. Make the change the user describes below.\n\n", kind, branch)
	}
	b.WriteString("User's request:\n")
	b.WriteString(prompt)
	b.WriteString("\n\nRules:\n")
	b.WriteString("- Only change files inside this folder.\n")
	b.WriteString("- Do not run git commit, git push, gh, terraform or any cloud CLI. Taksha commits your work and a person approves every push, PR and merge.\n")
	b.WriteString("- Add or update tests for what you build, and keep existing tests passing.\n")
	if testCmd != "" {
		fmt.Fprintf(&b, "- Run `%s` before you finish and fix any failures.\n", testCmd)
	}
	b.WriteString("- Never put secrets, keys or passwords in the code; read them from environment variables.\n")
	b.WriteString("- Finish with a short summary of what you changed.\n")
	return b.String()
}

// Run runs the agent in dir with the full instructions, streaming its output.
func Run(dir, instructions string, out io.Writer) error {
	bin, args := Command(instructions)
	cmd := exec.Command(bin, args...)
	cmd.Dir = dir
	cmd.Stdout, cmd.Stderr = out, out
	cmd.Stdin = nil
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("the coding agent (%s) failed: %w", bin, err)
	}
	return nil
}

// ID is a short, stable id for a prompt, used in the commit trailer.
func ID(prompt string) string {
	h := sha256.Sum256([]byte(strings.TrimSpace(prompt)))
	return hex.EncodeToString(h[:])[:12]
}

// Subject turns a prompt into a one-line commit subject.
func Subject(prompt string) string {
	s := strings.Join(strings.Fields(prompt), " ")
	if len(s) > 60 {
		s = strings.TrimSpace(s[:57]) + "..."
	}
	return s
}
