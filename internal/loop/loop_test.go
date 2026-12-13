package loop

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type fakeAsker struct {
	answers []string // for Ask
	yes     bool
	asked   []string
}

func (f *fakeAsker) Ask(q string, _ []string) (string, error) {
	f.asked = append(f.asked, q)
	a := f.answers[0]
	f.answers = f.answers[1:]
	return a, nil
}
func (f *fakeAsker) Confirm(q string) (bool, error) { f.asked = append(f.asked, q); return f.yes, nil }

func script(replies ...string) func(string) (string, error) {
	i := 0
	return func(string) (string, error) {
		if i >= len(replies) {
			return `{"done":"out of script"}`, nil
		}
		i++
		return replies[i-1], nil
	}
}

func run(t *testing.T, a *fakeAsker, max int, replies ...string) (string, error, string) {
	root := t.TempDir()
	var out strings.Builder
	s, err := Run(Config{Goal: "g", Root: root, Brain: script(replies...), Asker: a, Tools: DefaultTools(), Out: &out, MaxSteps: max})
	log, _ := os.ReadFile(filepath.Join(root, ".taksha", "agent-log.jsonl"))
	return s, err, out.String() + "\n" + string(log)
}

const plan = `{"plan":["look"],"tools":["aws_read"]}`

func TestCloudToolRefusedUntilChosen(t *testing.T) {
	RunAWS = func([]string) (string, error) { return "{}", nil }
	a := &fakeAsker{yes: true, answers: []string{"AWS"}}
	_, err, out := run(t, a, 0, plan,
		`{"tool":"aws_read","args":{"service":"rds","command":"describe-db-instances"}}`,
		`{"tool":"choose_cloud"}`,
		`{"tool":"aws_read","args":{"service":"rds","command":"describe-db-instances"}}`,
		`{"done":"ok"}`)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "cloud is not chosen") || strings.Count(out, "-> aws_read") != 1 {
		t.Fatalf("aws_read must be refused once, then run once:\n%s", out)
	}
}

func TestPlanRejectedStops(t *testing.T) {
	_, err, _ := run(t, &fakeAsker{}, 0, plan)
	if err != ErrStopped {
		t.Fatalf("want ErrStopped, got %v", err)
	}
}

func TestStepLimitAsksThenStops(t *testing.T) {
	b := &limitAsker{}
	root := t.TempDir()
	r := `{"tool":"list_files","args":{"path":"."}}`
	_, err := Run(Config{Goal: "g", Root: root, Brain: script(plan, r, r, r, r), Asker: b, Tools: DefaultTools(), MaxSteps: 2})
	if err == nil || !strings.Contains(err.Error(), "stopped") {
		t.Fatalf("want a limit stop, got %v", err)
	}
}

type limitAsker struct{ n int }

func (l *limitAsker) Ask(string, []string) (string, error) { return "", nil }
func (l *limitAsker) Confirm(string) (bool, error)         { l.n++; return l.n == 1, nil }

func TestUnknownAndOffPlanTools(t *testing.T) {
	a := &fakeAsker{yes: true}
	_, _, out := run(t, a, 0, plan, `{"tool":"delete_db"}`, `{"done":"x"}`)
	if !strings.Contains(out, "no such tool") {
		t.Fatal(out)
	}
}

func TestFilesStayInsideAndSecretsHidden(t *testing.T) {
	root := t.TempDir()
	os.WriteFile(filepath.Join(root, ".env"), []byte("K=v"), 0o644)
	os.WriteFile(filepath.Join(root, "app.yaml"), []byte("ok"), 0o644)
	s := &Session{Root: root}
	for _, p := range []string{"../x", "/etc/passwd", ".env", "a/../../x", "db.pem"} {
		if _, err := readFile(s, map[string]string{"path": p}); err == nil {
			t.Errorf("%q should be refused", p)
		}
	}
	if b, err := readFile(s, map[string]string{"path": "app.yaml"}); err != nil || b != "ok" {
		t.Fatalf("app.yaml: %q %v", b, err)
	}
}

func TestAWSAllowlist(t *testing.T) {
	RunAWS = func([]string) (string, error) { return "{}", nil }
	bad := []map[string]string{
		{"service": "secretsmanager", "command": "get-secret-value"},
		{"service": "rds", "command": "delete-db-instance"},
		{"service": "iam", "command": "list-users"},
		{"service": "rds", "command": "describe-db-instances", "args": "--endpoint-url http://evil"},
	}
	for _, a := range bad {
		if _, err := awsRead(nil, a); err == nil {
			t.Errorf("%v should be refused", a)
		}
	}
	if _, err := awsRead(nil, map[string]string{"service": "rds", "command": "describe-db-instances", "args": "--region ap-south-1"}); err != nil {
		t.Fatal(err)
	}
}
