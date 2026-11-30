// Package pipeline generates GitHub Actions workflows for a repository in
// any language Taksha detects: CI (build and test), security (dependency
// review and CodeQL) and release (Docker image to GitHub Container Registry).
// It only produces file contents; committing them is the CLI's job, behind
// the pipeline gate.
package pipeline

import (
	"bytes"
	"embed"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"text/template"

	"github.com/satyapanigrahy/taksha/internal/project"
)

//go:embed workflows/*.tmpl
var workflows embed.FS

// Kinds of workflow, in the order they are generated.
var Kinds = []string{"ci", "security", "release"}

// Dir is where GitHub looks for workflows.
const Dir = ".github/workflows"

// File is one workflow Taksha would write.
type File struct {
	Kind    string // ci, security or release
	Path    string // relative to the repo root
	Purpose string // one line for the gate and the plan
	Content string
	Skip    string // why it is not written; empty means write it
}

type data struct {
	Base, Test, Setup, CodeQL, CodeQLBuild string
}

// Generate returns the workflows for the repo in dir. base is the branch
// that releases come from. only limits the kinds (nil means all). Files that
// exist, or whose job an existing workflow already does, are returned with
// Skip set unless force is true.
func Generate(dir string, p project.Project, base string, only map[string]bool, force bool) ([]File, error) {
	if base == "" {
		base = "main"
	}
	d := data{Base: base, Test: strings.Join(p.Test, " "), Setup: setup(p.Kind)}
	d.CodeQL, d.CodeQLBuild = codeql(p.Kind)
	existing := readWorkflows(dir)

	var files []File
	for _, k := range Kinds {
		if only != nil && !only[k] {
			continue
		}
		f := File{Kind: k, Path: Dir + "/taksha-" + k + ".yml"}
		switch k {
		case "ci":
			f.Purpose = "build and test (" + d.Test + ") on every PR and push to " + base
		case "security":
			f.Purpose = "dependency review on PRs"
			if d.CodeQL != "" {
				f.Purpose += " and CodeQL code scanning (" + d.CodeQL + ")"
			}
			f.Purpose += ", weekly too; public repos only"
		case "release":
			f.Purpose = "build the Docker image and push it to ghcr.io on " + base + " and v* tags"
		}
		var buf bytes.Buffer
		t, err := template.New(k).Delims("[[", "]]").ParseFS(workflows, "workflows/taksha-"+k+".yml.tmpl")
		if err != nil {
			return nil, err
		}
		if err := t.ExecuteTemplate(&buf, "taksha-"+k+".yml.tmpl", d); err != nil {
			return nil, err
		}
		f.Content = buf.String()
		if !force {
			f.Skip = skipReason(dir, f, p, existing)
		}
		files = append(files, f)
	}
	return files, nil
}

// ParseOnly turns "ci,release" into a set, checking every name.
func ParseOnly(s string) (map[string]bool, error) {
	if strings.TrimSpace(s) == "" {
		return nil, nil
	}
	m := map[string]bool{}
	for _, k := range strings.Split(s, ",") {
		k = strings.TrimSpace(k)
		ok := false
		for _, known := range Kinds {
			ok = ok || k == known
		}
		if !ok {
			return nil, fmt.Errorf("unknown pipeline part %q; use %s", k, strings.Join(Kinds, ", "))
		}
		m[k] = true
	}
	return m, nil
}

func skipReason(dir string, f File, p project.Project, existing map[string]string) string {
	if _, err := os.Stat(filepath.Join(dir, f.Path)); err == nil {
		return f.Path + " already exists (use --force to replace it)"
	}
	if f.Kind == "release" {
		if _, err := os.Stat(filepath.Join(dir, "Dockerfile")); err != nil {
			return "no Dockerfile in the repo root, so there is no image to release"
		}
	}
	for _, name := range sortedKeys(existing) {
		if strings.HasPrefix(name, "taksha-") {
			continue
		}
		body := existing[name]
		if doesJob(f.Kind, p.Kind, body) {
			return Dir + "/" + name + " already does this (use --force to add Taksha's anyway)"
		}
	}
	return ""
}

// doesJob guesses whether an existing workflow already covers a kind.
func doesJob(kind, lang, body string) bool {
	has := func(words ...string) bool {
		for _, w := range words {
			if strings.Contains(body, w) {
				return true
			}
		}
		return false
	}
	switch kind {
	case "ci":
		switch lang {
		case "maven":
			return has("mvn ", "mvnw ")
		case "gradle":
			return has("gradle ", "gradlew ", "setup-gradle")
		case "go":
			return has("go test")
		case "npm", "yarn", "pnpm":
			return has(lang+" test", lang+" run test")
		case "python":
			return has("pytest", "tox")
		case "rust":
			return has("cargo test")
		case "make":
			return has("make test")
		}
	case "security":
		return has("codeql-action", "dependency-review-action")
	case "release":
		return has("docker/build-push-action", "docker push")
	}
	return false
}

func readWorkflows(dir string) map[string]string {
	m := map[string]string{}
	entries, err := os.ReadDir(filepath.Join(dir, Dir))
	if err != nil {
		return m
	}
	for _, e := range entries {
		n := e.Name()
		if e.IsDir() || !(strings.HasSuffix(n, ".yml") || strings.HasSuffix(n, ".yaml")) {
			continue
		}
		if b, err := os.ReadFile(filepath.Join(dir, Dir, n)); err == nil {
			m[n] = string(b)
		}
	}
	return m
}

func sortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// setup returns the toolchain steps for a build kind, indented for a job.
func setup(kind string) string {
	java := `      - uses: actions/setup-java@v4
        with:
          distribution: temurin
          java-version: "21"
`
	node := func(cache, install string) string {
		return `      - uses: actions/setup-node@v4
        with:
          node-version: "20"
          cache: ` + cache + `
      - run: ` + install + "\n"
	}
	switch kind {
	case "maven":
		return java + "          cache: maven\n"
	case "gradle":
		return java + "      - uses: gradle/actions/setup-gradle@v4\n"
	case "go":
		return `      - uses: actions/setup-go@v5
        with:
          go-version-file: go.mod
`
	case "npm":
		return node("npm", "npm ci")
	case "yarn":
		return node("yarn", "yarn install --frozen-lockfile")
	case "pnpm":
		return "      - uses: pnpm/action-setup@v4\n" + node("pnpm", "pnpm install --frozen-lockfile")
	case "python":
		return `      - uses: actions/setup-python@v5
        with:
          python-version: "3.12"
      - run: |
          python -m pip install --upgrade pip
          if [ -f requirements.txt ]; then pip install -r requirements.txt; fi
          if [ -f pyproject.toml ]; then pip install -e .; fi
          pip install pytest
`
	case "rust":
		return "      - uses: dtolnay/rust-toolchain@stable\n"
	}
	return ""
}

// codeql returns the CodeQL language and build mode, or "" if unsupported.
func codeql(kind string) (string, string) {
	switch kind {
	case "maven", "gradle":
		return "java-kotlin", "none"
	case "go":
		return "go", "autobuild"
	case "npm", "yarn", "pnpm":
		return "javascript-typescript", "none"
	case "python":
		return "python", "none"
	}
	return "", ""
}
