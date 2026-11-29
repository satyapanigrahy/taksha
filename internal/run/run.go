// Package run executes external tools (git, gh, terraform) and echoes them.
package run

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
)

// Runner runs commands in Dir, printing each one to Out first.
type Runner struct {
	Dir    string
	Out    io.Writer
	DryRun bool
}

// Default returns a runner in the current directory that prints to stdout.
func Default() *Runner { return &Runner{Out: os.Stdout} }

// Run executes name with args and streams its output.
func (r *Runner) Run(name string, args ...string) error {
	fmt.Fprintf(r.Out, "$ %s %s\n", name, strings.Join(args, " "))
	if r.DryRun {
		return nil
	}
	cmd := exec.Command(name, args...)
	cmd.Dir = r.Dir
	cmd.Stdout, cmd.Stderr = r.Out, r.Out
	return cmd.Run()
}

// Output executes name with args and returns trimmed stdout.
func (r *Runner) Output(name string, args ...string) (string, error) {
	if r.DryRun {
		fmt.Fprintf(r.Out, "$ %s %s\n", name, strings.Join(args, " "))
		return "", nil
	}
	cmd := exec.Command(name, args...)
	cmd.Dir = r.Dir
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	b, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("%s %s: %w: %s", name, strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return strings.TrimSpace(string(b)), nil
}

// Need fails with a helpful message if a tool is not on PATH.
func Need(tools ...string) error {
	for _, t := range tools {
		if _, err := exec.LookPath(t); err != nil {
			return fmt.Errorf("%s is not installed or not on PATH", t)
		}
	}
	return nil
}
