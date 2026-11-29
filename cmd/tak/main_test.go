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
	if err := runCLI(nil, strings.NewReader(""), &out); err != nil || !strings.Contains(out.String(), "approve") {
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

func chdir(t *testing.T, dir string) {
	t.Helper()
	old, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(old) })
}

func TestGateThenApprove(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	chdir(t, t.TempDir())
	start := []string{"change", "start", "--repo", "https://example.com/acme/orders.git", "--base", "develop", "--branch", "feature/retry", "--dry-run"}

	var out bytes.Buffer
	err := runCLI(start, strings.NewReader(""), &out)
	if err == nil || !strings.Contains(out.String(), "tak approve") {
		t.Fatalf("first run should stop at the gate: %v\n%s", err, out.String())
	}
	if strings.Contains(out.String(), "$ git clone") {
		t.Fatalf("nothing may run before approval:\n%s", out.String())
	}

	out.Reset()
	if err := runCLI([]string{"status"}, strings.NewReader(""), &out); err != nil || !strings.Contains(out.String(), "Waiting for approval: branch") {
		t.Fatalf("status should show the pending gate: %v\n%s", err, out.String())
	}

	out.Reset()
	if err := runCLI([]string{"approve"}, strings.NewReader(""), &out); err != nil {
		t.Fatalf("approve: %v\n%s", err, out.String())
	}
	if !strings.Contains(out.String(), "$ git clone --branch develop") || !strings.Contains(out.String(), "$ git switch -c feature/retry") {
		t.Fatalf("approve should carry out the step:\n%s", out.String())
	}

	out.Reset()
	if err := runCLI([]string{"approve"}, strings.NewReader(""), &out); err == nil {
		t.Fatal("a second approve must find nothing waiting")
	}
}

func TestReject(t *testing.T) {
	chdir(t, t.TempDir())
	var out bytes.Buffer
	_ = runCLI([]string{"change", "start", "--repo", "r.git", "--base", "main", "--branch", "feature/x", "--dry-run"}, strings.NewReader(""), &out)
	out.Reset()
	if err := runCLI([]string{"reject"}, strings.NewReader(""), &out); err != nil || !strings.Contains(out.String(), "Nothing was changed") {
		t.Fatalf("reject: %v\n%s", err, out.String())
	}
}
