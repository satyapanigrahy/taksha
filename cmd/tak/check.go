package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/satyapanigrahy/taksha/internal/gate"
	"github.com/satyapanigrahy/taksha/internal/project"
)

// checkEnv switches on the connection check test that tak asks the coding
// agent to write. The test is skipped unless this is set.
const checkEnv = "TAKSHA_DB_CHECK"

// cmdCheck runs the service's connection check against the real resource,
// after the check gate. The check only reads (connect, read one row); it uses
// the credentials already in the person's environment, which tak never sees.
func cmdCheck(args []string, out io.Writer) error {
	full := append([]string{"check"}, args...)
	fs := flag.NewFlagSet("check", flag.ContinueOnError)
	fs.SetOutput(out)
	var c common
	c.register(fs)
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) > 0 {
		return errors.New("usage: tak check")
	}
	dir, err := os.Getwd()
	if err != nil {
		return err
	}
	p, ok := project.Detect(dir)
	if !ok {
		return errors.New("could not tell how this service is built, so tak cannot run its connection check (looked for Maven, Gradle, Go, npm, Python, Rust and a Makefile test target)")
	}
	g, err := c.gate(out, full)
	if err != nil {
		return err
	}
	if err := g.Ask(gate.Request{
		Step:  "check",
		Title: "Check the connection to the real resource (read only)",
		Ref:   dir,
		Details: []string{
			"runs `" + strings.Join(p.Test, " ") + "` with " + checkEnv + "=1, so the service's connection check test runs",
			"it connects and reads one row; it must never write",
			"it uses the credentials already in your environment; tak never sees them",
			"nothing is changed in the cloud",
		},
	}); err != nil {
		return err
	}
	testEnv = []string{checkEnv + "=1"}
	defer func() { testEnv = nil }()
	if _, err := runTests(dir, out, c.dryRun); err != nil {
		return fmt.Errorf("the connection check failed: %w", err)
	}
	fmt.Fprintln(out, "\nThe connection check passed.")
	return nil
}
