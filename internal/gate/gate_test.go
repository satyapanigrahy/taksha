package gate

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAsk(t *testing.T) {
	cases := []struct {
		name    string
		input   string
		confirm string
		auto    bool
		wantErr bool
	}{
		{"approval word", "approve\n", "", false, false},
		{"yes is not enough", "yes\n", "", false, true},
		{"empty input", "", "", false, true},
		{"auto approve", "", "", true, false},
		{"destroy needs typed name", "approve\n", "orders-api", true, true},
		{"destroy confirmed", "orders-api\n", "orders-api", false, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			root := t.TempDir()
			var out bytes.Buffer
			g := &Gate{In: strings.NewReader(c.input), Out: &out, Root: root, AutoApprove: c.auto}
			err := g.Ask(Request{Step: "test", Title: "do it", Confirm: c.confirm})
			if c.wantErr != (err != nil) {
				t.Fatalf("err = %v, wantErr %v\n%s", err, c.wantErr, out.String())
			}
			if err != nil && !errors.Is(err, ErrDeclined) {
				t.Fatalf("unexpected error type: %v", err)
			}
			log, rerr := os.ReadFile(filepath.Join(root, ".taksha", "log.jsonl"))
			if rerr != nil {
				t.Fatalf("audit log missing: %v", rerr)
			}
			if !strings.Contains(string(log), `"step":"test"`) {
				t.Fatalf("audit log has no entry: %s", log)
			}
		})
	}
}

func TestWord(t *testing.T) {
	cases := map[string]string{"": "approve", "astu": "astu", "tathastu": "tathastu", "y": "approve", "YES": "approve", "ok": "approve", "go": "approve", "two words": "approve"}
	for env, want := range cases {
		t.Setenv(WordEnv, env)
		if got := Word(); got != want {
			t.Errorf("%s=%q: got %q, want %q", WordEnv, env, got, want)
		}
	}
}

func TestAskCustomWord(t *testing.T) {
	t.Setenv(WordEnv, "astu")
	g := &Gate{In: strings.NewReader("approve\nastu\n"), Out: &bytes.Buffer{}, Root: t.TempDir()}
	if g.Ask(Request{Step: "x", Title: "x"}) == nil {
		t.Fatal("default word must not work when a custom word is set")
	}
	if err := g.Ask(Request{Step: "x", Title: "x"}); err != nil {
		t.Fatalf("custom word should approve: %v", err)
	}
}
