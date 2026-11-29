// Package review writes Taksha's review comment for a pull request: what was
// tested, the coverage, the size of the change and a few safety checks. It
// informs the human reviewer; it never approves anything.
package review

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// Input is what Taksha knows about the change when it opens the PR.
type Input struct {
	Dir      string   // repository root
	Branch   string   // feature branch
	Base     string   // target branch
	Files    []string // changed files, relative to Dir
	Stat     string   // e.g. "14 files changed, 420 insertions(+)"
	Tests    string   // command that ran, "" if none
	Skipped  bool     // tests skipped on purpose
	Coverage string   // e.g. "84.2% of lines (JaCoCo)", "" if unknown
}

// Finding is one check result.
type Finding struct {
	OK   bool
	Text string
}

var secretPatterns = []*regexp.Regexp{
	regexp.MustCompile(`-----BEGIN [A-Z ]*PRIVATE KEY-----`),
	regexp.MustCompile(`AKIA[0-9A-Z]{16}`),
	regexp.MustCompile(`gh[pousr]_[A-Za-z0-9]{36}`),
	regexp.MustCompile(`xox[baprs]-[A-Za-z0-9-]{10,}`),
	regexp.MustCompile(`(?i)(password|secret|api[_-]?key)\s*[:=]\s*["'][^"'\s]{8,}["']`),
}

// Check runs the safety checks over the changed files.
func Check(in Input) []Finding {
	var fs []Finding
	var big, secrets []string
	for _, f := range in.Files {
		p := filepath.Join(in.Dir, f)
		st, err := os.Stat(p)
		if err != nil || st.IsDir() {
			continue // deleted or a directory
		}
		if st.Size() > 1<<20 {
			big = append(big, f)
			continue
		}
		if hit := scan(p); hit {
			secrets = append(secrets, f)
		}
	}
	if len(secrets) == 0 {
		fs = append(fs, Finding{true, "No obvious secrets (private keys, AWS keys, GitHub or Slack tokens, hard-coded passwords)"})
	} else {
		fs = append(fs, Finding{false, "Possible secrets in: " + strings.Join(secrets, ", ") + ". Remove them and rotate the keys before merging"})
	}
	if len(big) == 0 {
		fs = append(fs, Finding{true, "No files over 1 MB"})
	} else {
		fs = append(fs, Finding{false, "Large files: " + strings.Join(big, ", ")})
	}
	if exists(in.Dir, ".github/workflows") {
		fs = append(fs, Finding{true, "CI workflow present (.github/workflows)"})
	} else {
		fs = append(fs, Finding{false, "No CI workflow in .github/workflows; `tak pipeline` will add one"})
	}
	return fs
}

// Comment renders the PR comment in Markdown.
func Comment(in Input) string {
	var b strings.Builder
	b.WriteString("### Taksha review\n\n")
	switch {
	case in.Skipped:
		b.WriteString("- ⚠️ **Tests:** skipped on purpose (`--skip-tests`)\n")
	case in.Tests != "":
		fmt.Fprintf(&b, "- ✅ **Tests:** passed locally (`%s`)\n", in.Tests)
	default:
		b.WriteString("- ⚠️ **Tests:** no known build tool, so none were run\n")
	}
	if in.Coverage != "" {
		fmt.Fprintf(&b, "- 📊 **Coverage:** %s\n", in.Coverage)
	} else if !in.Skipped && in.Tests != "" {
		b.WriteString("- 📊 **Coverage:** not measured for this project type\n")
	}
	if in.Stat != "" {
		fmt.Fprintf(&b, "- 📝 **Change:** `%s` into `%s`: %s\n", in.Branch, in.Base, in.Stat)
	}
	b.WriteString("\n**Checks**\n\n")
	for _, f := range Check(in) {
		mark := "✅"
		if !f.OK {
			mark = "⚠️"
		}
		fmt.Fprintf(&b, "- %s %s\n", mark, f.Text)
	}
	b.WriteString("\n**Next:** a person reviews this PR. Taksha does not approve its own work. ")
	b.WriteString("When you're happy, run `tak change merge <number>`: it checks CI and stops at the merge gate for your approval.\n")
	return b.String()
}

func scan(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	s := bufio.NewScanner(f)
	s.Buffer(make([]byte, 64*1024), 1<<20)
	for s.Scan() {
		for _, re := range secretPatterns {
			if re.MatchString(s.Text()) {
				return true
			}
		}
	}
	return false
}

func exists(dir, rel string) bool {
	_, err := os.Stat(filepath.Join(dir, rel))
	return err == nil
}
