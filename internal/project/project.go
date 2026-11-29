// Package project detects how a repository is built and tested, so Taksha
// can work on existing services in any common language.
package project

import (
	"bufio"
	"encoding/csv"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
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
		return Project{"go", []string{"go", "test", "-cover", "./..."}}, true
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

// Coverage returns a human summary of test coverage after the tests ran, or
// "" when it can't be measured for this kind of project. output is what the
// test command printed.
func Coverage(dir string, p Project, output string) string {
	switch p.Kind {
	case "maven", "gradle":
		for _, f := range []string{"target/site/jacoco/jacoco.csv", "build/reports/jacoco/test/jacocoTestReport.csv"} {
			if pct, ok := jacocoLines(filepath.Join(dir, f)); ok {
				return fmt.Sprintf("%.1f%% of lines (JaCoCo)", pct)
			}
		}
	case "go":
		re := regexp.MustCompile(`coverage: ([0-9.]+)% of statements`)
		var sum float64
		var n int
		for _, m := range re.FindAllStringSubmatch(output, -1) {
			if v, err := strconv.ParseFloat(m[1], 64); err == nil {
				sum += v
				n++
			}
		}
		if n > 0 {
			return fmt.Sprintf("%.1f%% of statements (average of %d packages)", sum/float64(n), n)
		}
	}
	return ""
}

// jacocoLines reads a JaCoCo CSV report and returns the line coverage.
func jacocoLines(path string) (float64, bool) {
	f, err := os.Open(path)
	if err != nil {
		return 0, false
	}
	defer f.Close()
	rows, err := csv.NewReader(f).ReadAll()
	if err != nil || len(rows) < 2 {
		return 0, false
	}
	missedCol, coveredCol := -1, -1
	for i, h := range rows[0] {
		switch h {
		case "LINE_MISSED":
			missedCol = i
		case "LINE_COVERED":
			coveredCol = i
		}
	}
	if missedCol < 0 || coveredCol < 0 {
		return 0, false
	}
	var missed, covered float64
	for _, r := range rows[1:] {
		m, err1 := strconv.ParseFloat(r[missedCol], 64)
		c, err2 := strconv.ParseFloat(r[coveredCol], 64)
		if err1 == nil && err2 == nil {
			missed += m
			covered += c
		}
	}
	if missed+covered == 0 {
		return 0, false
	}
	return 100 * covered / (missed + covered), true
}
