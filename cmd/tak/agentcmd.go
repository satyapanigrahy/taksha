package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/satyapanigrahy/taksha/internal/agent"
	"github.com/satyapanigrahy/taksha/internal/loop"
)

// cmdAgent is `tak agent "<goal>"`: the model picks read-only tools in a loop.
// It cannot change anything; changes still go through the gated commands.
func cmdAgent(args []string, in *bufio.Reader, out io.Writer) error {
	if underAgent() {
		return errors.New("tak agent asks you questions, so it must be run by a person, not from inside an AI agent")
	}
	goal := strings.TrimSpace(strings.Join(args, " "))
	if goal == "" {
		return errors.New(`usage: tak agent "what you want, e.g. connect employee-service to Postgres"`)
	}
	if err := agent.Check(); err != nil {
		return err
	}
	root, err := os.Getwd()
	if err != nil {
		return err
	}
	summary, err := loop.Run(loop.Config{
		Goal: goal, Root: root, Brain: agent.Think,
		Asker: &termAsker{in: in, out: out}, Tools: loop.DefaultTools(), Out: out,
	})
	if err != nil {
		return err
	}
	fmt.Fprintln(out, "\n"+summary)
	fmt.Fprintln(out, "\nNothing was changed. Every decision is in .taksha/agent-log.jsonl.")
	return nil
}

type termAsker struct {
	in  *bufio.Reader
	out io.Writer
}

func (t *termAsker) line(q string) (string, error) {
	fmt.Fprint(t.out, q+" ")
	s, err := t.in.ReadString('\n')
	if err != nil && s == "" {
		return "", errors.New("no answer (input ended)")
	}
	return strings.TrimSpace(s), nil
}

func (t *termAsker) Ask(q string, options []string) (string, error) {
	if len(options) > 0 {
		q += " (" + strings.Join(options, " / ") + ")"
	}
	return t.line(q)
}

func (t *termAsker) Confirm(q string) (bool, error) {
	s, err := t.line(q + " (y/n)")
	return strings.EqualFold(s, "y") || strings.EqualFold(s, "yes"), err
}
