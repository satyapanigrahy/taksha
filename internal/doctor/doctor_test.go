package doctor

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func fake(dir string, have map[string]bool, outputs map[string]string) Env {
	return Env{
		Dir: dir,
		LookPath: func(n string) (string, error) {
			if have[n] {
				return "/usr/bin/" + n, nil
			}
			return "", errors.New("not found")
		},
		Output: func(n string, args ...string) (string, error) {
			k := n + " " + strings.Join(args, " ")
			if v, ok := outputs[k]; ok {
				return v, nil
			}
			return "", errors.New("failed")
		},
	}
}

func find(cs []Check, name string) *Check {
	for i := range cs {
		if cs[i].Name == name {
			return &cs[i]
		}
	}
	return nil
}

func TestAllGood(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module x\n"), 0o644)
	os.Mkdir(filepath.Join(dir, ".git"), 0o755)
	e := fake(dir,
		map[string]bool{"git": true, "gh": true, "go": true, "docker": true, "terraform": true, "aws": true, "az": true, "gcloud": true},
		map[string]string{
			"git --version":                            "git version 2.43.0",
			"git config user.name":                     "Dev",
			"git config user.email":                    "dev@example.com",
			"gh --version":                             "gh version 2.60.0\nhttps://...",
			"gh auth status":                           "Logged in",
			"git check-ignore -q .taksha/pending.json": "",
		})
	cs := Run(e)
	var out bytes.Buffer
	if n := Report(&out, cs); n != 0 {
		t.Fatalf("failed=%d\n%s", n, out.String())
	}
	if c := find(cs, "gh"); c.Info != "gh version 2.60.0" {
		t.Fatalf("gh info %q", c.Info)
	}
	if find(cs, "build tool (go)") == nil {
		t.Fatal("no build tool check")
	}
	if !strings.Contains(out.String(), "Ready.") {
		t.Fatal(out.String())
	}
}

func TestMissingRequiredAndOptional(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "package.json"), []byte("{}"), 0o644)
	os.Mkdir(filepath.Join(dir, ".git"), 0o755)
	e := fake(dir, map[string]bool{"git": true, "gh": true}, map[string]string{"git --version": "git version 2"})
	cs := Run(e)
	var out bytes.Buffer
	n := Report(&out, cs)
	// git identity, gh sign-in, npm, .taksha ignore
	if n != 4 {
		t.Fatalf("failed=%d, want 4\n%s", n, out.String())
	}
	for _, want := range []string{"gh auth login", "git config --global", "install npm", ".gitignore", "skip  docker (optional)"} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("missing %q\n%s", want, out.String())
		}
	}
}

func TestWrapperScriptCountsAsBuildTool(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "pom.xml"), []byte("<project/>"), 0o644)
	os.WriteFile(filepath.Join(dir, "mvnw"), []byte("#!/bin/sh\n"), 0o755)
	cs := Run(fake(dir, nil, nil))
	c := find(cs, "build tool (maven)")
	if c == nil || !c.OK {
		t.Fatalf("mvnw not accepted: %+v", c)
	}
}

func TestNoGitSkipsDependentChecks(t *testing.T) {
	cs := Run(fake(t.TempDir(), nil, nil))
	if find(cs, "git identity") != nil || find(cs, "gh sign-in") != nil {
		t.Fatal("dependent checks should be skipped when the tool is missing")
	}
	if c := find(cs, "git"); c == nil || c.OK {
		t.Fatal("git should fail")
	}
}

func TestAgentCheckListsInstalledAgentsOrHowToInstall(t *testing.T) {
	t.Setenv("TAKSHA_AGENT", "")
	dir := t.TempDir()
	c := find(Run(fake(dir, map[string]bool{"gemini": true, "codex": true}, nil)), "AI coding agent (for --prompt)")
	if c == nil || !c.OK || c.Info != "gemini, codex; pick one with --agent" {
		t.Fatalf("installed agents: %+v", c)
	}
	c = find(Run(fake(dir, nil, nil)), "AI coding agent (for --prompt)")
	if c == nil || c.OK || c.Level != Optional || !strings.Contains(c.Fix, "@anthropic-ai/claude-code") || !strings.Contains(c.Fix, "@google/gemini-cli") {
		t.Fatalf("missing agents: %+v", c)
	}
	var out bytes.Buffer
	Report(&out, []Check{*c})
	if !strings.Contains(out.String(), "GitHub Copilot CLI") {
		t.Fatalf("report: %s", out.String())
	}
}
