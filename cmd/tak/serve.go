package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"github.com/satyapanigrahy/taksha/internal/console"
)

// cmdServe starts the local web console. Only a person at a real terminal may
// start it, because the console's link (with its secret) is printed there.
func cmdServe(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	fs.SetOutput(out)
	addr := fs.String("addr", "127.0.0.1:7777", "address to listen on (this computer only)")
	noOpen := fs.Bool("no-open", false, "do not open the browser")
	if _, err := parse(fs, args); err != nil {
		return err
	}
	if !console.Loopback(*addr) {
		return fmt.Errorf("tak serve listens on this computer only; use 127.0.0.1:<port> or localhost:<port>, not %s", *addr)
	}
	if !personAtTerminal() {
		return errors.New("start tak serve yourself in your own terminal: its link lets whoever has it approve gates, so it is only printed there")
	}
	root, err := os.Getwd()
	if err != nil {
		return err
	}
	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		return fmt.Errorf("cannot listen on %s (is tak serve already running?): %w", *addr, err)
	}
	self, err := os.Executable()
	if err != nil {
		return err
	}
	s := &console.Server{Root: root, Token: console.NewToken(), Addr: ln.Addr().String(), Run: runSelf(self)}
	link := "http://" + s.Addr + "/?t=" + s.Token
	fmt.Fprintf(out, "Taksha console for %s\n\n  %s\n\nOpen that link in your browser. Keep it private: it can approve gates.\nPress Ctrl+C to stop.\n", root, link)
	if !*noOpen {
		openBrowser(link)
	}
	srv := &http.Server{Handler: s, ReadHeaderTimeout: 10 * time.Second}
	return srv.Serve(ln)
}

// personAtTerminal is stricter than interactive: /dev/null is also a
// character device, and an agent could start tak with stdin from it.
func personAtTerminal() bool {
	if !interactive() {
		return false
	}
	if runtime.GOOS == "windows" {
		// Windows reports the console and NUL as the same file, so ask
		// the console itself: only a real console has a console mode.
		return stdinIsConsole()
	}
	st, err := os.Stdin.Stat()
	if err != nil {
		return false
	}
	null, err := os.Stat(os.DevNull)
	return err != nil || !os.SameFile(st, null)
}

// runSelf runs this tak binary, as `tak approve` or `tak reject` in dir, and
// records the decision as made on the web.
func runSelf(self string) console.RunFunc {
	return func(dir string, args []string, stdin string, out io.Writer) error {
		cmd := exec.Command(self, args...)
		cmd.Dir = dir
		cmd.Stdin = strings.NewReader(stdin)
		cmd.Stdout, cmd.Stderr = out, out
		cmd.Env = append(os.Environ(), "TAKSHA_VIA=web")
		err := cmd.Run()
		var ee *exec.ExitError
		if errors.As(err, &ee) && ee.ExitCode() == 3 {
			return nil // the approved step stopped at its next gate; the page shows it
		}
		return err
	}
}

func openBrowser(url string) {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	case "darwin":
		cmd = exec.Command("open", url)
	default:
		cmd = exec.Command("xdg-open", url)
	}
	_ = cmd.Start()
}
