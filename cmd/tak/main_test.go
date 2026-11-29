package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestHelpAndVersion(t *testing.T) {
	var out bytes.Buffer
	if err := runCLI(nil, strings.NewReader(""), &out); err != nil || !strings.Contains(out.String(), "tathastu") {
		t.Fatalf("help: %v %q", err, out.String())
	}
	out.Reset()
	if err := runCLI([]string{"version"}, strings.NewReader(""), &out); err != nil || !strings.HasPrefix(out.String(), "tak ") {
		t.Fatalf("version: %v %q", err, out.String())
	}
}

func TestYesRequiresDevEnv(t *testing.T) {
	t.Setenv("TAKSHA_ENV", "")
	var out bytes.Buffer
	err := runCLI([]string{"change", "merge", "1", "--yes"}, strings.NewReader(""), &out)
	if err == nil || !strings.Contains(err.Error(), "TAKSHA_ENV=dev") {
		t.Fatalf("expected --yes to be refused, got %v", err)
	}
}

func TestNewScaffoldsAndCommits(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	dir := t.TempDir()
	t.Setenv("GIT_AUTHOR_NAME", "t")
	t.Setenv("GIT_AUTHOR_EMAIL", "t@example.com")
	t.Setenv("GIT_COMMITTER_NAME", "t")
	t.Setenv("GIT_COMMITTER_EMAIL", "t@example.com")
	var out bytes.Buffer
	if err := runCLI([]string{"new", "orders-api", "--dir", dir, "--group", "io.satya"}, strings.NewReader(""), &out); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	if _, err := os.Stat(filepath.Join(dir, "orders-api", ".git")); err != nil {
		t.Fatalf("no git repo created: %v", err)
	}
}
