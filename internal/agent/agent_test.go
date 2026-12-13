package agent

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestDefaultIsRestrictedClaudeCode(t *testing.T) {
	t.Setenv(Env, "")
	bin, args := Command("do it")
	joined := strings.Join(args, " ")
	if bin != "claude" || args[0] != "-p" || args[1] != "do it" {
		t.Fatalf("got %s %v", bin, args)
	}
	if !strings.Contains(joined, "--permission-mode acceptEdits") || strings.Contains(joined, "git push") || strings.Contains(joined, "Bash(gh") {
		t.Fatalf("unsafe or missing restrictions: %s", joined)
	}
}

func TestCustomAgent(t *testing.T) {
	t.Setenv(Env, "aider --yes --message")
	bin, args := Command("add retry")
	if bin != "aider" || strings.Join(args, "|") != "--yes|--message|add retry" {
		t.Fatalf("got %s %v", bin, args)
	}
	t.Setenv(Env, "codex exec {prompt} --quiet")
	bin, args = Command("add retry")
	if bin != "codex" || strings.Join(args, "|") != "exec|add retry|--quiet" {
		t.Fatalf("got %s %v", bin, args)
	}
}

func TestInstructionsAndHelpers(t *testing.T) {
	in := Instructions("An orders API", "maven", "feature/x", "mvn -B verify", true)
	for _, w := range []string{"freshly scaffolded maven service", "An orders API", "Do not run git commit, git push, gh", "Run `mvn -B verify`"} {
		if !strings.Contains(in, w) {
			t.Fatalf("missing %q:\n%s", w, in)
		}
	}
	if ID("a b") != ID("  a b \n") || len(ID("x")) != 12 {
		t.Fatal("ID must be stable and short")
	}
	if s := Subject(strings.Repeat("word ", 30)); len(s) > 60 || !strings.HasSuffix(s, "...") {
		t.Fatalf("subject %q", s)
	}
}

func TestPresetsAndSelect(t *testing.T) {
	t.Setenv(Env, "gemini")
	defer Select("")
	bin, args := Command("add retry")
	if bin != "gemini" || strings.Join(args, "|") != "--approval-mode|auto_edit|-p|add retry" {
		t.Fatalf("env preset: %s %v", bin, args)
	}
	Select("codex") // --agent wins over the environment
	bin, args = Command("add retry")
	if bin != "codex" || strings.Join(args, "|") != "exec|--full-auto|add retry" || Current() != "codex" {
		t.Fatalf("selected preset: %s %v", bin, args)
	}
	Select("copilot")
	if bin, args = Command("x"); bin != "copilot" || args[len(args)-1] != "x" {
		t.Fatalf("copilot: %s %v", bin, args)
	}
	Select("claude")
	if bin, _ = Command("x"); bin != "claude" {
		t.Fatalf("claude: %s", bin)
	}
}

func TestInstalledAndCheckMessage(t *testing.T) {
	look := func(b string) (string, error) {
		if b == "gemini" || b == "copilot" {
			return "/bin/" + b, nil
		}
		return "", errors.New("no")
	}
	if got := strings.Join(Installed(look), ","); got != "gemini,copilot" {
		t.Fatalf("installed = %q", got)
	}
	t.Setenv("PATH", t.TempDir())
	Select("codex")
	defer Select("")
	err := Check()
	if err == nil || !strings.Contains(err.Error(), "npm install -g @openai/codex") || !strings.Contains(err.Error(), "--agent <name>") {
		t.Fatalf("check: %v", err)
	}
}

func TestRunExplainsASignedOutAgent(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script stand-in")
	}
	dir := t.TempDir()
	fake := filepath.Join(dir, "fakeagent")
	os.WriteFile(fake, []byte("#!/bin/sh\necho 'Not logged in · Please run /login'\nexit 1\n"), 0o755)
	t.Setenv(Env, fake+" {prompt}")
	var out strings.Builder
	err := Run(dir, "x", &out)
	if err == nil || !strings.Contains(err.Error(), "not signed in") || !strings.Contains(err.Error(), "/login") || !strings.Contains(out.String(), "Not logged in") {
		t.Fatalf("err %v, out %q", err, out.String())
	}
	os.WriteFile(fake, []byte("#!/bin/sh\necho 'compile error'\nexit 1\n"), 0o755)
	if err := Run(dir, "x", &out); err == nil || strings.Contains(err.Error(), "signed in") {
		t.Fatalf("other failures keep the plain message: %v", err)
	}
	if !signedOut("Error: Invalid API key") || signedOut("all tests passed") {
		t.Fatal("signedOut")
	}
}

func TestRunPassesTheWholeRequestOnOneLine(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script stand-in")
	}
	dir := t.TempDir()
	fake := filepath.Join(dir, "fakeagent")
	log := filepath.Join(dir, "args.txt")
	os.WriteFile(fake, []byte("#!/bin/sh\nprintf '%s' \"$1\" > "+log+"\n"), 0o755)
	t.Setenv(Env, fake+" {prompt}")
	in := Instructions("Store employees\nwith paging", "maven", "feature/x", "mvn verify", true)
	if err := Run(dir, in, io.Discard); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(log)
	got := string(b)
	if strings.ContainsAny(got, "\r\n") || !strings.Contains(got, "User's request: Store employees with paging Rules:") || !strings.Contains(got, "Run `mvn verify`") {
		t.Fatalf("agent got %q", got)
	}
}

func TestViaStdinMovesClaudePromptOffTheCommandLine(t *testing.T) {
	args := []string{"-p", `say {"a":"b|c"}`, "--allowedTools", "Read"}
	got, in := viaStdin("claude", args, `say {"a":"b|c"}`)
	if in == nil || strings.Join(got, " ") != "-p --allowedTools Read" {
		t.Fatalf("got %v, stdin %v", got, in)
	}
	if got, in := viaStdin("gemini", args, "x"); in != nil || len(got) != len(args) {
		t.Fatal("other agents keep the prompt in argv")
	}
}
