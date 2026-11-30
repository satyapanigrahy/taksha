package main

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// knownToolDirs lists where installers put a tool when the terminal that
// is running tak was opened before the install, so PATH does not have it yet.
var knownToolDirs = func(tool string) []string {
	if runtime.GOOS != "windows" {
		return []string{"/opt/homebrew/bin", "/usr/local/bin", "/home/linuxbrew/.linuxbrew/bin"}
	}
	var dirs []string
	switch tool {
	case "gh":
		for _, env := range []string{"ProgramFiles", "ProgramW6432", "LOCALAPPDATA"} {
			if v := os.Getenv(env); v != "" {
				if env == "LOCALAPPDATA" {
					dirs = append(dirs, filepath.Join(v, "Programs", "GitHub CLI"))
				} else {
					dirs = append(dirs, filepath.Join(v, "GitHub CLI"))
				}
			}
		}
	}
	return dirs
}

// findTool makes tool runnable when it is installed but not yet on this
// terminal's PATH, by adding its folder to PATH for this run.
func findTool(tool string) bool {
	if _, err := exec.LookPath(tool); err == nil {
		return true
	}
	exe := tool
	if runtime.GOOS == "windows" {
		exe += ".exe"
	}
	for _, d := range knownToolDirs(tool) {
		if fi, err := os.Stat(filepath.Join(d, exe)); err == nil && !fi.IsDir() {
			os.Setenv("PATH", d+string(os.PathListSeparator)+os.Getenv("PATH"))
			_, err := exec.LookPath(tool)
			return err == nil
		}
	}
	return false
}

// installCmd is the package manager command that installs tool here, if any.
var installCmd = func(tool string) []string {
	if tool != "gh" {
		return nil
	}
	switch {
	case runtime.GOOS == "windows" && lookOK("winget"):
		return []string{"winget", "install", "--id", "GitHub.cli", "-e", "--source", "winget", "--accept-package-agreements", "--accept-source-agreements"}
	case runtime.GOOS == "darwin" && lookOK("brew"):
		return []string{"brew", "install", "gh"}
	}
	return nil
}

func lookOK(name string) bool { _, err := exec.LookPath(name); return err == nil }

// ensureGH finds the GitHub CLI, or at a terminal offers to install it.
func ensureGH(in *bufio.Reader, out io.Writer) error {
	if findTool("gh") {
		return nil
	}
	cmd := installCmd("gh")
	if cmd != nil && personAtTerminal() && in != nil {
		fmt.Fprintln(out, "The GitHub CLI (gh) is not installed. tak needs it to create the repository and open the PR.")
		ans, err := (asker{in: in, out: out}).confirm("Install it now with: "+strings.Join(cmd[:4], " ")+"? (y/n)", "y")
		if err != nil {
			return err
		}
		if strings.HasPrefix(strings.ToLower(ans), "y") {
			c := exec.Command(cmd[0], cmd[1:]...)
			c.Stdin, c.Stdout, c.Stderr = os.Stdin, out, out
			if err := c.Run(); err != nil {
				return fmt.Errorf("installing the GitHub CLI failed (%v). Install it yourself (see docs/prerequisites.md), then run this again", err)
			}
			if findTool("gh") {
				return nil
			}
			return fmt.Errorf("the GitHub CLI was installed, but this window cannot see it yet. Open a new terminal and run this again")
		}
	}
	return fmt.Errorf("publishing needs the GitHub CLI. Install it (Windows: winget install GitHub.cli; macOS: brew install gh; others: https://cli.github.com), open a new terminal so it is found, then run this again. Everything tak needs: `tak doctor`, or docs/prerequisites.md")
}
