package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/satyapanigrahy/taksha/internal/update"
)

// cmdUpdate installs the latest release from GitHub over this tak. It needs
// no Go toolchain and never goes through the Go module proxy.
func cmdUpdate(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("update", flag.ContinueOnError)
	fs.SetOutput(out)
	check := fs.Bool("check", false, "only say whether a newer version exists")
	to := fs.String("version", "", "install this version (e.g. v0.3.5) instead of the latest")
	if _, err := parse(fs, args); err != nil {
		return err
	}
	c := update.New(2 * time.Minute)
	tag := *to
	if tag == "" {
		latest, err := c.Latest()
		if err != nil {
			return fmt.Errorf("could not reach GitHub to check for updates: %w", err)
		}
		tag = latest
	} else if !strings.HasPrefix(tag, "v") {
		tag = "v" + tag
	}
	have := version
	if *to == "" && !update.Newer(tag, have) && have != "dev" {
		fmt.Fprintf(out, "tak %s is the latest version.\n", have)
		return nil
	}
	if *check {
		fmt.Fprintf(out, "tak %s is available (you have %s). Run `tak update` to install it.\n", strings.TrimPrefix(tag, "v"), have)
		return nil
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if p, err := filepath.EvalSymlinks(exe); err == nil {
		exe = p
	}
	update.Cleanup(exe)
	fmt.Fprintf(out, "Downloading tak %s from GitHub and checking its checksum...\n", strings.TrimPrefix(tag, "v"))
	bin, err := c.Download(tag)
	if err != nil {
		return err
	}
	if err := update.Replace(exe, bin); err != nil {
		return fmt.Errorf("could not replace %s: %w. Download it from https://github.com/satyapanigrahy/taksha/releases instead", exe, err)
	}
	fmt.Fprintf(out, "Updated %s from %s to %s.\n", exe, have, strings.TrimPrefix(tag, "v"))
	return nil
}
