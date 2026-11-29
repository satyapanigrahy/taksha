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
		{"approval word", "tathastu\n", "", false, false},
		{"yes is not enough", "yes\n", "", false, true},
		{"empty input", "", "", false, true},
		{"auto approve", "", "", true, false},
		{"destroy needs typed name", "tathastu\n", "orders-api", true, true},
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
