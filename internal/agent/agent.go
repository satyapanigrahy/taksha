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

// Env selects the agent when --agent is not given. It is a preset name
// (claude, gemini, codex, copilot) or a command line: "{prompt}" is replaced
// by the prompt, or the prompt is appended as the last argument.
// Example: TAKSHA_AGENT="aider --yes --message".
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

// Preset is a coding agent Taksha knows how to run.
type Preset struct {
	Name    string // what the user picks: claude, gemini, codex, copilot
	Label   string // shown in menus
	Bin     string // program on PATH
	Spec    string // command line; empty for claude, which has its own arguments
	Install string // how to install it
}

// Presets lists the built-in agents, the default first. Each is limited so it
// cannot push or open PRs itself: Claude Code by its tool allow-list, Gemini
// to auto-approving file edits only, Codex by its workspace sandbox (no
// network), Copilot by denying git and gh.
var Presets = []Preset{
	{"claude", "Claude Code (Anthropic)", "claude", "",
		"npm install -g @anthropic-ai/claude-code (or on Windows: irm https://claude.ai/install.ps1 | iex), then run `claude` once to sign in"},
	{"gemini", "Gemini CLI (Google)", "gemini", "gemini --approval-mode auto_edit -p {prompt}",
		"npm install -g @google/gemini-cli, then run `gemini` once to sign in"},
	{"codex", "Codex CLI (OpenAI, ChatGPT)", "codex", "codex exec --full-auto {prompt}",
		"npm install -g @openai/codex, then run `codex` once to sign in"},
	{"copilot", "GitHub Copilot CLI", "copilot", "copilot --allow-all-tools --deny-tool shell(git) --deny-tool shell(gh) -p {prompt}",
		"npm install -g @github/copilot, then run `copilot` once to sign in"},
}

// selected is set by --agent and wins over TAKSHA_AGENT.
var selected string

// Select chooses the agent for this run: a preset name or a command line.
func Select(s string) { selected = strings.TrimSpace(s) }

func spec() string {
	if selected != "" {
		return selected
	}
	return strings.TrimSpace(os.Getenv(Env))
}

func preset(name string) (Preset, bool) {
	for _, p := range Presets {
		if p.Name == name {
			return p, true
		}
	}
	return Preset{}, false
}

// Current is the name of the agent that will run: a preset name, or the
// program of a custom command line.
func Current() string {
	s := spec()
	if s == "" {
		return "claude"
	}
	return strings.Fields(s)[0]
}

// Installed lists the preset agents found on PATH, in menu order.
func Installed(lookPath func(string) (string, error)) []string {
	var names []string
	for _, p := range Presets {
		if _, err := lookPath(p.Bin); err == nil {
			names = append(names, p.Name)
		}
	}
	return names
}

// Command returns the program and arguments that run the agent on prompt.
func Command(prompt string) (string, []string) {
	s := spec()
	if s == "" || s == "claude" {
		args := []string{"-p", prompt, "--permission-mode", "acceptEdits", "--allowedTools", strings.Join(claudeTools, ",")}
		return "claude", args
	}
	if p, ok := preset(s); ok {
		s = p.Spec
	}
	f := strings.Fields(s)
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
	if _, err := exec.LookPath(bin); err == nil {
		return nil
	}
	var b strings.Builder
	if p, ok := preset(Current()); ok {
		fmt.Fprintf(&b, "%s is not installed. To install it: %s.", p.Label, p.Install)
	} else {
		fmt.Fprintf(&b, "%s (your custom agent) is not installed or not on PATH.", bin)
	}
	b.WriteString("\nOr pick another AI coding agent with --agent <name> (or set " + Env + "):")
	for _, p := range Presets {
		fmt.Fprintf(&b, "\n  %-8s %s", p.Name, p.Label)
	}
	b.WriteString("\nOr leave out --prompt to use the starter template without AI.")
	return errors.New(b.String())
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
	bin, args := Command(OneLine(instructions))
	args, stdin := viaStdin(bin, args, OneLine(instructions))
	cmd := exec.Command(bin, args...)
	cmd.Dir = dir
	// Marks the agent's shell, so a tak it runs never asks gates at a terminal.
	cmd.Env = append(os.Environ(), "TAKSHA_AGENT_RUN=1")
	tail := &tailBuffer{max: 4096}
	w := io.MultiWriter(out, tail)
	cmd.Stdout, cmd.Stderr = w, w
	cmd.Stdin = stdin
	if err := cmd.Run(); err != nil {
		if signedOut(tail.String()) {
			return fmt.Errorf("the coding agent (%s) is not signed in. Run `%s` once in a terminal and sign in (in Claude Code, type /login), then run the same tak command again; nothing was committed", bin, bin)
		}
		return fmt.Errorf("the coding agent (%s) failed: %w%s", bin, err, detail(tail.String()))
	}
	return nil
}

// signedOut reports whether an agent's output says it needs a sign-in.
func signedOut(s string) bool {
	s = strings.ToLower(s)
	for _, m := range []string{"not logged in", "please run /login", "not authenticated", "please log in", "please login", "login required", "authentication required", "no api key", "invalid api key", "unauthorized"} {
		if strings.Contains(s, m) {
			return true
		}
	}
	return false
}

// tailBuffer keeps the last max bytes written to it.
type tailBuffer struct {
	max int
	b   []byte
}

func (t *tailBuffer) Write(p []byte) (int, error) {
	t.b = append(t.b, p...)
	if len(t.b) > t.max {
		t.b = t.b[len(t.b)-t.max:]
	}
	return len(p), nil
}

func (t *tailBuffer) String() string { return string(t.b) }

// OneLine joins the instructions into a single line for the agent's command
// line. On Windows, agents installed with npm run through a .cmd file, and
// cmd.exe drops everything after the first line break of an argument, so the
// agent would see only the first sentence and not the user's request.
func OneLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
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

// Query asks the agent a question and returns its answer without letting it
// change anything: Claude Code gets read-only tools; other agents run as
// configured, and their instructions say not to change files.
func Query(prompt string) (string, error) {
	var bin string
	var args []string
	if s := spec(); s == "" || s == "claude" {
		bin, args = "claude", []string{"-p", OneLine(prompt), "--allowedTools", "Read,Glob,Grep"}
	} else {
		bin, args = Command(OneLine(prompt))
	}
	return run(bin, args, OneLine(prompt))
}

// Think asks the agent for a decision with no tools at all, so the answer is
// only text. The agent loop (`tak agent`) uses it as its brain: tak, not the
// model, runs every tool.
func Think(prompt string) (string, error) {
	if s := spec(); s == "" || s == "claude" {
		return run("claude", []string{"-p", OneLine(prompt), "--disallowedTools", "Bash,Edit,Write,Read,Glob,Grep,WebFetch,WebSearch,NotebookEdit"}, OneLine(prompt))
	}
	bin, args := Command(OneLine(prompt))
	return run(bin, args, OneLine(prompt))
}

func run(bin string, args []string, prompt string) (string, error) {
	args, stdin := viaStdin(bin, args, prompt)
	cmd := exec.Command(bin, args...)
	cmd.Stdin = stdin
	cmd.Env = append(os.Environ(), "TAKSHA_AGENT_RUN=1")
	var out, errb strings.Builder
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		if signedOut(out.String() + errb.String()) {
			return "", fmt.Errorf("the coding agent (%s) is not signed in. Run `%s` once in a terminal and sign in", bin, bin)
		}
		return "", fmt.Errorf("the coding agent (%s) failed: %w%s", bin, err, detail(out.String()+errb.String()))
	}
	return out.String(), nil
}

// detail is the end of an agent's output, to show why it failed.
func detail(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return " (it printed nothing)"
	}
	if len(s) > 400 {
		s = "..." + s[len(s)-400:]
	}
	return "\nIt said: " + s
}

// viaStdin moves the prompt of a `claude -p <prompt>` call from the command
// line to standard input. On Windows, claude may start through a .cmd file,
// and cmd.exe mangles quotes, | and & inside an argument, so a prompt with
// JSON in it failed with "exit status 255". Standard input has no quoting.
func viaStdin(bin string, args []string, prompt string) ([]string, io.Reader) {
	if bin != "claude" {
		return args, nil
	}
	for i := 0; i+1 < len(args); i++ {
		if args[i] == "-p" && args[i+1] == prompt {
			return append(append([]string{}, args[:i+1]...), args[i+2:]...), strings.NewReader(prompt)
		}
	}
	return args, nil
}
