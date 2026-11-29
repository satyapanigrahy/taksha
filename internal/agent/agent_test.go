package agent

import (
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
