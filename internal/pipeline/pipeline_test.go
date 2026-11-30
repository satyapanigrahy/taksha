package pipeline

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/satyapanigrahy/taksha/internal/project"
)

func write(t *testing.T, dir, name, body string) {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func byKind(fs []File) map[string]File {
	m := map[string]File{}
	for _, f := range fs {
		m[f.Kind] = f
	}
	return m
}

func TestEveryLanguageGetsAllThreeWorkflows(t *testing.T) {
	kinds := map[string]string{"maven": "setup-java", "gradle": "setup-gradle", "go": "setup-go", "npm": "npm ci",
		"yarn": "yarn install", "pnpm": "pnpm/action-setup", "python": "setup-python", "rust": "rust-toolchain", "make": ""}
	for kind, step := range kinds {
		dir := t.TempDir()
		write(t, dir, "Dockerfile", "FROM scratch\n")
		fs, err := Generate(dir, project.Project{Kind: kind, Test: []string{kind, "test"}}, "main", nil, false)
		if err != nil {
			t.Fatalf("%s: %v", kind, err)
		}
		m := byKind(fs)
		if len(m) != 3 {
			t.Fatalf("%s: got %d files", kind, len(m))
		}
		for _, f := range fs {
			if f.Skip != "" {
				t.Fatalf("%s/%s skipped: %s", kind, f.Kind, f.Skip)
			}
			if strings.Contains(f.Content, "[[") || strings.Contains(f.Content, "\t") {
				t.Fatalf("%s/%s: unrendered template or tab:\n%s", kind, f.Kind, f.Content)
			}
		}
		ci := m["ci"].Content
		if !strings.Contains(ci, "run: "+kind+" test") || !strings.Contains(ci, `branches: ["main"]`) || !strings.Contains(ci, step) {
			t.Fatalf("%s ci:\n%s", kind, ci)
		}
		if !strings.Contains(m["release"].Content, "ghcr.io/${{ github.repository }}") {
			t.Fatalf("%s release:\n%s", kind, m["release"].Content)
		}
	}
}

func TestCodeQLOnlyForSupportedLanguages(t *testing.T) {
	dir := t.TempDir()
	fs, _ := Generate(dir, project.Project{Kind: "go", Test: []string{"go", "test", "./..."}}, "develop", nil, false)
	sec := byKind(fs)["security"].Content
	if !strings.Contains(sec, "languages: go") || !strings.Contains(sec, "build-mode: autobuild") || !strings.Contains(sec, `branches: ["develop"]`) {
		t.Fatalf("go security:\n%s", sec)
	}
	fs, _ = Generate(dir, project.Project{Kind: "make", Test: []string{"make", "test"}}, "main", nil, false)
	if sec := byKind(fs)["security"].Content; strings.Contains(sec, "codeql") {
		t.Fatalf("make has no CodeQL language:\n%s", sec)
	}
}

func TestSkipsWhatIsAlreadyThere(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, ".github/workflows/ci.yml", "jobs:\n  b:\n    steps:\n      - run: mvn -B verify\n")
	write(t, dir, ".github/workflows/taksha-security.yml", "name: taksha-security\n")
	p := project.Project{Kind: "maven", Test: []string{"mvn", "-B", "verify"}}
	m := byKind(mustGen(t, dir, p, nil, false))
	if !strings.Contains(m["ci"].Skip, "ci.yml already does this") {
		t.Fatalf("ci: %q", m["ci"].Skip)
	}
	if !strings.Contains(m["security"].Skip, "already exists") {
		t.Fatalf("security: %q", m["security"].Skip)
	}
	if !strings.Contains(m["release"].Skip, "no Dockerfile") {
		t.Fatalf("release: %q", m["release"].Skip)
	}
	for _, f := range mustGen(t, dir, p, nil, true) {
		if f.Skip != "" {
			t.Fatalf("--force must not skip %s: %s", f.Kind, f.Skip)
		}
	}
}

func TestParseOnly(t *testing.T) {
	m, err := ParseOnly("ci, release")
	if err != nil || !m["ci"] || !m["release"] || m["security"] {
		t.Fatalf("%v %v", m, err)
	}
	if _, err := ParseOnly("deploy"); err == nil {
		t.Fatal("unknown part must be refused")
	}
	dir := t.TempDir()
	if fs := mustGen(t, dir, project.Project{Kind: "go", Test: []string{"go", "test"}}, map[string]bool{"ci": true}, false); len(fs) != 1 {
		t.Fatalf("only ci: %d files", len(fs))
	}
}

func mustGen(t *testing.T, dir string, p project.Project, only map[string]bool, force bool) []File {
	t.Helper()
	fs, err := Generate(dir, p, "main", only, force)
	if err != nil {
		t.Fatal(err)
	}
	return fs
}
