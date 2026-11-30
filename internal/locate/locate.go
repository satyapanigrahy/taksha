// Package locate finds a service's git folder on this computer by name.
// It only reads folder names: it opens no files and sends nothing anywhere.
package locate

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"
)

// skip lists folders that never hold a person's services and are slow to walk.
var skip = map[string]bool{
	"node_modules": true, "vendor": true, "target": true, "build": true, "dist": true,
	"appdata": true, "windows": true, "program files": true, "program files (x86)": true,
	"programdata": true, "$recycle.bin": true, "system volume information": true,
	"library": true, "venv": true, "__pycache__": true,
}

// systemTop lists top-level system folders skipped when searching a whole drive.
var systemTop = map[string]bool{"proc": true, "sys": true, "dev": true, "run": true, "snap": true, "boot": true, "usr": true, "lib": true, "bin": true, "sbin": true, "etc": true, "var": true}

// Options bound a search.
type Options struct {
	MaxDepth int           // folders below each root; 0 means 6
	Timeout  time.Duration // 0 means one minute
}

// ErrTimeout is returned with whatever was found when the time ran out.
var ErrTimeout = errors.New("the search took too long and stopped early")

// Find returns the git folders named name (any letter case) under roots,
// sorted, without duplicates.
func Find(name string, roots []string, o Options) ([]string, error) {
	if o.MaxDepth == 0 {
		o.MaxDepth = 6
	}
	if o.Timeout == 0 {
		o.Timeout = time.Minute
	}
	ctx, cancel := context.WithTimeout(context.Background(), o.Timeout)
	defer cancel()
	seen := map[string]bool{}
	var found []string
	for _, root := range roots {
		root = filepath.Clean(root)
		base := depth(root)
		_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if ctx.Err() != nil {
				return filepath.SkipAll
			}
			if err != nil || !d.IsDir() {
				return nil
			}
			n := d.Name()
			low := strings.ToLower(n)
			if p != root && (strings.HasPrefix(n, ".") || skip[low] || (systemTop[low] && filepath.Dir(p) == filepath.Dir(filepath.Dir(p)))) {
				return filepath.SkipDir
			}
			if strings.EqualFold(n, name) && isRepo(p) {
				if !seen[p] {
					seen[p] = true
					found = append(found, p)
				}
				return filepath.SkipDir
			}
			if depth(p)-base >= o.MaxDepth {
				return filepath.SkipDir
			}
			return nil
		})
	}
	sort.Strings(found)
	if ctx.Err() != nil {
		return found, ErrTimeout
	}
	return found, nil
}

func depth(p string) int { return strings.Count(filepath.ToSlash(p), "/") }

func isRepo(p string) bool {
	_, err := os.Stat(filepath.Join(p, ".git"))
	return err == nil
}

// Drives lists the places to search "everywhere": every drive letter that
// exists on Windows, the file system root elsewhere.
func Drives() []string {
	if runtime.GOOS != "windows" {
		return []string{string(filepath.Separator)}
	}
	var out []string
	for c := 'A'; c <= 'Z'; c++ {
		d := string(c) + `:\`
		if _, err := os.Stat(d); err == nil {
			out = append(out, d)
		}
	}
	return out
}
