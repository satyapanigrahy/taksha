package review

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func write(t *testing.T, dir, name, body string) {
	t.Helper()
	p := filepath.Join(dir, name)
	os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestCleanChange(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "src/App.java", "class App {}\n")
	write(t, dir, ".github/workflows/ci.yml", "name: ci\n")
	c := Comment(Input{Dir: dir, Branch: "feature/x", Base: "main", Files: []string{"src/App.java"},
		Stat: "1 file changed", Tests: "mvn -B verify", Coverage: "90.0% of lines (JaCoCo)"})
	for _, want := range []string{"### Taksha review", "passed locally (`mvn -B verify`)", "90.0% of lines", "✅ No obvious secrets", "✅ CI workflow present", "does not approve its own work"} {
		if !strings.Contains(c, want) {
			t.Fatalf("missing %q:\n%s", want, c)
		}
	}
	if strings.Contains(c, "⚠️") {
		t.Fatalf("clean change should have no warnings:\n%s", c)
	}
}

func TestFlagsSecretsAndSkippedTests(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "config.yml", "aws_key: AKIAABCDEFGHIJKLMNOP\n")
	write(t, dir, "key.pem", "-----BEGIN RSA PRIVATE KEY-----\n")
	c := Comment(Input{Dir: dir, Files: []string{"config.yml", "key.pem", "gone.txt"}, Skipped: true})
	for _, want := range []string{"⚠️ **Tests:** skipped", "Possible secrets in: config.yml, key.pem", "No CI workflow"} {
		if !strings.Contains(c, want) {
			t.Fatalf("missing %q:\n%s", want, c)
		}
	}
}
