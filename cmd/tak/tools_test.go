package main

import (
	"bufio"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestFindToolInstalledAfterTheTerminalOpened(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a shell script as the fake tool")
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "gh"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	old := knownToolDirs
	defer func() { knownToolDirs = old }()
	knownToolDirs = func(string) []string { return []string{filepath.Join(dir, "missing"), dir} }
	t.Setenv("PATH", t.TempDir())
	if _, err := exec.LookPath("gh"); err == nil {
		t.Fatal("gh must not be on PATH yet")
	}
	if !findTool("gh") {
		t.Fatal("gh in its install folder was not found")
	}
	if p, err := exec.LookPath("gh"); err != nil || p != filepath.Join(dir, "gh") {
		t.Fatalf("PATH not updated: %q %v", p, err)
	}
}

func TestEnsureGHExplainsWhenMissing(t *testing.T) {
	oldDirs, oldInst := knownToolDirs, installCmd
	defer func() { knownToolDirs, installCmd = oldDirs, oldInst }()
	knownToolDirs = func(string) []string { return nil }
	installCmd = func(string) []string { return nil }
	t.Setenv("PATH", t.TempDir())
	var out strings.Builder
	err := ensureGH(bufio.NewReader(strings.NewReader("")), &out)
	if err == nil || !strings.Contains(err.Error(), "winget install GitHub.cli") || !strings.Contains(err.Error(), "open a new terminal") {
		t.Fatalf("err = %v", err)
	}
}
