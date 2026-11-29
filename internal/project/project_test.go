package project

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDetect(t *testing.T) {
	cases := []struct {
		files []string
		kind  string
		test  string
	}{
		{[]string{"pom.xml"}, "maven", "mvn -B verify"},
		{[]string{"pom.xml", "mvnw"}, "maven", "./mvnw -B verify"},
		{[]string{"build.gradle.kts", "gradlew"}, "gradle", "./gradlew test"},
		{[]string{"build.gradle"}, "gradle", "gradle test"},
		{[]string{"go.mod"}, "go", "go test -cover ./..."},
		{[]string{"package.json"}, "npm", "npm test"},
		{[]string{"package.json", "yarn.lock"}, "yarn", "yarn test"},
		{[]string{"package.json", "pnpm-lock.yaml"}, "pnpm", "pnpm test"},
		{[]string{"pyproject.toml"}, "python", "python3 -m pytest"},
		{[]string{"requirements.txt"}, "python", "python3 -m pytest"},
		{[]string{"Cargo.toml"}, "rust", "cargo test"},
		{[]string{"pom.xml", "package.json"}, "maven", "mvn -B verify"},
	}
	for _, c := range cases {
		dir := t.TempDir()
		for _, f := range c.files {
			if err := os.WriteFile(filepath.Join(dir, f), nil, 0o644); err != nil {
				t.Fatal(err)
			}
		}
		p, ok := Detect(dir)
		if !ok || p.Kind != c.kind || strings.Join(p.Test, " ") != c.test {
			t.Errorf("%v: got %+v %v, want %s / %s", c.files, p, ok, c.kind, c.test)
		}
	}
}

func TestDetectMakefileAndUnknown(t *testing.T) {
	dir := t.TempDir()
	if _, ok := Detect(dir); ok {
		t.Fatal("empty dir should be unknown")
	}
	os.WriteFile(filepath.Join(dir, "Makefile"), []byte("build:\n\tgo build\n"), 0o644)
	if _, ok := Detect(dir); ok {
		t.Fatal("Makefile without a test target should be unknown")
	}
	os.WriteFile(filepath.Join(dir, "Makefile"), []byte("build:\n\tx\ntest: build\n\tx\n"), 0o644)
	if p, ok := Detect(dir); !ok || p.Kind != "make" {
		t.Fatalf("got %+v %v", p, ok)
	}
}

func TestCoverageGoAndJacoco(t *testing.T) {
	got := Coverage(t.TempDir(), Project{Kind: "go"}, "ok a 0.1s coverage: 80.0% of statements\nok b 0.1s coverage: 60.0% of statements\n")
	if got != "70.0% of statements (average of 2 packages)" {
		t.Fatalf("go: %q", got)
	}
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "target/site/jacoco"), 0o755)
	csv := "GROUP,PACKAGE,CLASS,INSTRUCTION_MISSED,INSTRUCTION_COVERED,BRANCH_MISSED,BRANCH_COVERED,LINE_MISSED,LINE_COVERED\n" +
		"g,p,A,1,9,0,0,1,9\ng,p,B,0,5,0,0,0,10\n"
	os.WriteFile(filepath.Join(dir, "target/site/jacoco/jacoco.csv"), []byte(csv), 0o644)
	if got := Coverage(dir, Project{Kind: "maven"}, ""); got != "95.0% of lines (JaCoCo)" {
		t.Fatalf("maven: %q", got)
	}
	if got := Coverage(dir, Project{Kind: "npm"}, ""); got != "" {
		t.Fatalf("npm: %q", got)
	}
}
