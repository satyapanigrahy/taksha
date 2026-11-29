// Package scaffold renders a service template into a new directory.
package scaffold

import (
	"bytes"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"text/template"
)

// Options are the values a template can use.
type Options struct {
	Name        string // service name, e.g. orders-api
	Group       string // Java group / base package, e.g. com.example
	Package     string // full Java package, derived
	PackagePath string // Package with slashes, derived
	ClassPrefix string // OrdersApi, derived
	Port        int
}

var nameRe = regexp.MustCompile(`^[a-z][a-z0-9-]{1,38}[a-z0-9]$`)
var groupRe = regexp.MustCompile(`^[a-z][a-z0-9_]*(\.[a-z][a-z0-9_]*)*$`)

// Prepare validates input and fills the derived fields.
func (o *Options) Prepare() error {
	if !nameRe.MatchString(o.Name) {
		return fmt.Errorf("service name %q must be 3-40 chars of lowercase letters, digits and hyphens", o.Name)
	}
	if o.Group == "" {
		o.Group = "com.example"
	}
	if !groupRe.MatchString(o.Group) {
		return fmt.Errorf("group %q is not a valid Java package", o.Group)
	}
	if o.Port == 0 {
		o.Port = 8080
	}
	o.Package = o.Group + "." + strings.ReplaceAll(o.Name, "-", "")
	o.PackagePath = strings.ReplaceAll(o.Package, ".", "/")
	var b strings.Builder
	for _, part := range strings.Split(o.Name, "-") {
		b.WriteString(strings.ToUpper(part[:1]) + part[1:])
	}
	o.ClassPrefix = b.String()
	return nil
}

// Render writes template dir `tmpl` from fsys into dest.
// Paths and file contents are Go templates; a ".tmpl" suffix is dropped.
func Render(fsys fs.FS, tmpl, dest string, o Options) ([]string, error) {
	if err := o.Prepare(); err != nil {
		return nil, err
	}
	if _, err := os.Stat(dest); err == nil {
		return nil, fmt.Errorf("%s already exists; pick another directory", dest)
	}
	var written []string
	err := fs.WalkDir(fsys, tmpl, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel := strings.TrimPrefix(p, tmpl+"/")
		relOut, err := execute(rel, o)
		if err != nil {
			return fmt.Errorf("path %s: %w", rel, err)
		}
		relOut = strings.TrimSuffix(relOut, ".tmpl")
		src, err := fs.ReadFile(fsys, p)
		if err != nil {
			return err
		}
		content := string(src)
		if strings.HasSuffix(p, ".tmpl") {
			if content, err = execute(content, o); err != nil {
				return fmt.Errorf("file %s: %w", rel, err)
			}
		}
		out := filepath.Join(dest, filepath.FromSlash(relOut))
		if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
			return err
		}
		mode := os.FileMode(0o644)
		if path.Base(relOut) == "mvnw" {
			mode = 0o755
		}
		if err := os.WriteFile(out, []byte(content), mode); err != nil {
			return err
		}
		written = append(written, relOut)
		return nil
	})
	return written, err
}

func execute(text string, o Options) (string, error) {
	t, err := template.New("t").Delims("[[", "]]").Option("missingkey=error").Parse(text)
	if err != nil {
		return "", err
	}
	var b bytes.Buffer
	if err := t.Execute(&b, o); err != nil {
		return "", err
	}
	return b.String(), nil
}
