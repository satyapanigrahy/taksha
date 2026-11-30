// Package doctor checks that the tools Taksha relies on are installed and
// signed in, and says how to fix what is missing.
package doctor

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/satyapanigrahy/taksha/internal/agent"
	"github.com/satyapanigrahy/taksha/internal/project"
)

// Level says how much a failed check matters.
type Level int

const (
	Required Level = iota // tak cannot do its core work without it
	Optional              // needed only for a later step, such as deploy
)

// Check is one line of the report.
type Check struct {
	Name  string
	Level Level
	OK    bool
	Info  string // version or detail when OK
	Fix   string // what to do when not OK
}

// Env lets tests replace the outside world.
type Env struct {
	LookPath func(string) (string, error)
	Output   func(name string, args ...string) (string, error)
	Dir      string
}

// System returns an Env backed by the real machine, rooted at dir.
func System(dir string) Env {
	return Env{
		LookPath: exec.LookPath,
		Output: func(name string, args ...string) (string, error) {
			cmd := exec.Command(name, args...)
			cmd.Dir = dir
			b, err := cmd.CombinedOutput()
			return strings.TrimSpace(string(b)), err
		},
		Dir: dir,
	}
}

// Run performs every check, in the order they are shown.
func Run(e Env) []Check {
	var cs []Check
	tool := func(name string, lvl Level, fix string, versionArgs ...string) bool {
		c := Check{Name: name, Level: lvl}
		if _, err := e.LookPath(name); err != nil {
			c.Fix = fix
			cs = append(cs, c)
			return false
		}
		c.OK = true
		if len(versionArgs) > 0 {
			if v, err := e.Output(name, versionArgs...); err == nil {
				c.Info = firstLine(v)
			}
		}
		cs = append(cs, c)
		return true
	}

	if tool("git", Required, "install git: https://git-scm.com/downloads (Windows: winget install Git.Git; macOS: brew install git), then open a new terminal", "--version") {
		name, _ := e.Output("git", "config", "user.name")
		email, _ := e.Output("git", "config", "user.email")
		c := Check{Name: "git identity", Level: Required, OK: name != "" && email != ""}
		if c.OK {
			c.Info = fmt.Sprintf("%s <%s>", name, email)
		} else {
			c.Fix = `run: git config --global user.name "Your Name" && git config --global user.email you@example.com`
		}
		cs = append(cs, c)
	}
	if tool("gh", Required, "install the GitHub CLI: https://cli.github.com (Windows: winget install GitHub.cli; macOS: brew install gh), then open a new terminal", "--version") {
		_, err := e.Output("gh", "auth", "status")
		c := Check{Name: "gh sign-in", Level: Required, OK: err == nil}
		if c.OK {
			c.Info = "signed in"
		} else {
			c.Fix = "run: gh auth login (it opens your browser; tak never sees your password)"
		}
		cs = append(cs, c)
	}

	if p, ok := project.Detect(e.Dir); ok {
		bin := p.Test[0]
		c := Check{Name: "build tool (" + p.Kind + ")", Level: Required}
		if strings.HasPrefix(bin, "./") {
			_, err := os.Stat(filepath.Join(e.Dir, bin))
			c.OK = err == nil
		} else {
			_, err := e.LookPath(bin)
			c.OK = err == nil
		}
		if c.OK {
			c.Info = strings.Join(p.Test, " ")
		} else {
			c.Fix = "install " + bin + " so `tak test` can run " + strings.Join(p.Test, " ")
		}
		cs = append(cs, c)
	}

	if _, err := os.Stat(filepath.Join(e.Dir, ".git")); err == nil {
		c := Check{Name: ".taksha ignored by git", Level: Required}
		_, err := e.Output("git", "check-ignore", "-q", ".taksha/pending.json")
		c.OK = err == nil
		if c.OK {
			c.Info = "pending approvals and the audit log stay out of commits"
		} else {
			c.Fix = "add `.taksha/` to .gitignore so approval files are never committed"
		}
		cs = append(cs, c)
	}

	cs = append(cs, agentCheck(e))
	tool("docker", Optional, "needed for deploy: https://docs.docker.com/get-docker/", "--version")
	tool("terraform", Optional, "needed for deploy: https://developer.hashicorp.com/terraform/install", "version")
	tool("aws", Optional, "needed to deploy to AWS: https://aws.amazon.com/cli/", "--version")
	tool("az", Optional, "needed to deploy to Azure: https://aka.ms/installazurecli")
	tool("gcloud", Optional, "needed to deploy to GCP: https://cloud.google.com/sdk/docs/install")
	return cs
}

// agentCheck reports which AI coding agents (for --prompt) are installed.
func agentCheck(e Env) Check {
	c := Check{Name: "AI coding agent (for --prompt)", Level: Optional}
	found := agent.Installed(e.LookPath)
	if v := strings.Fields(os.Getenv(agent.Env)); len(v) > 0 {
		if _, err := e.LookPath(v[0]); err == nil && !strings.Contains(strings.Join(found, " "), v[0]) {
			found = append(found, v[0]+" (from "+agent.Env+")")
		}
	}
	if len(found) > 0 {
		c.OK = true
		c.Info = strings.Join(found, ", ") + "; pick one with --agent"
		return c
	}
	var fix []string
	for _, p := range agent.Presets {
		fix = append(fix, p.Label+": "+p.Install)
	}
	c.Fix = "install any one of these:\n          " + strings.Join(fix, "\n          ")
	return c
}

// Report prints the checks and returns how many required ones failed.
func Report(out io.Writer, cs []Check) int {
	failed := 0
	for _, c := range cs {
		switch {
		case c.OK:
			line := "  ok    " + c.Name
			if c.Info != "" {
				line += ": " + c.Info
			}
			fmt.Fprintln(out, line)
		case c.Level == Required:
			failed++
			fmt.Fprintf(out, "  FAIL  %s: %s\n", c.Name, c.Fix)
		default:
			fmt.Fprintf(out, "  skip  %s (optional): %s\n", c.Name, c.Fix)
		}
	}
	if failed == 0 {
		fmt.Fprintln(out, "\nReady. Everything tak needs is here.")
	} else {
		fmt.Fprintf(out, "\n%d required check(s) failed. Fix them and run `tak doctor` again.\n", failed)
	}
	return failed
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}
