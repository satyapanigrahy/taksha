// Package project detects how a repository is built and tested, so Taksha
// can work on existing services in any common language.
package project

import (
	"bufio"
	"os"
	"path/filepath"
	"strings"
)

// Project describes a detected build setup.
type Project struct {
	Kind string   // e.g. "maven", "gradle", "npm", "go"
	Test []string // command that builds and runs the tests
}

// Detect inspects dir and returns the build setup, or ok=false if unknown.
// When several markers exist, the first match in this order wins:
// Maven, Gradle, Go, npm/yarn/pnpm, Python, Rust, Make.
func Detect(dir string) (Project, bool) {
	has := func(name string) bool {
		_, err := os.Stat(filepath.Join(dir, name))
		return err == nil
	}
	switch {
	case has("pom.xml"):
		if has("mvnw") {
			return Project{"maven", []string{"./mvnw", "-B", "verify"}}, true
		}
		return Project{"maven", []string{"mvn", "-B", "verify"}}, true
	case has("build.gradle") || has("build.gradle.kts"):
		if has("gradlew") {
			return Project{"gradle", []string{"./gradlew", "test"}}, true
		}
		return Project{"gradle", []string{"gradle", "test"}}, true
	case has("go.mod"):
		return Project{"go", []string{"go", "test", "./..."}}, true
	case has("package.json"):
		switch {
		case has("pnpm-lock.yaml"):
			return Project{"pnpm", []string{"pnpm", "test"}}, true
		case has("yarn.lock"):
			return Project{"yarn", []string{"yarn", "test"}}, true
		default:
			return Project{"npm", []string{"npm", "test"}}, true
		}
	case has("pyproject.toml") || has("setup.py") || has("requirements.txt"):
		return Project{"python", []string{"python3", "-m", "pytest"}}, true
	case has("Cargo.toml"):
		return Project{"rust", []string{"cargo", "test"}}, true
	case hasMakeTarget(filepath.Join(dir, "Makefile"), "test"):
		return Project{"make", []string{"make", "test"}}, true
	}
	return Project{}, false
}

func hasMakeTarget(path, target string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	s := bufio.NewScanner(f)
	for s.Scan() {
		if strings.HasPrefix(s.Text(), target+":") {
			return true
		}
	}
	return false
}
