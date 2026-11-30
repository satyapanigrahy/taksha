// Package update installs the latest tak release from GitHub over the
// running binary. It downloads the release archive, checks its SHA-256
// against the release's checksums.txt, and only then replaces tak. It never
// uses the Go module proxy.
package update

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// DefaultBase is where releases live. TAK_DOWNLOAD_URL overrides it (tests,
// mirrors): <base>/latest redirects to <base>/tag/<v>, and files are at
// <base>/download/<v>/<file>.
const DefaultBase = "https://github.com/satyapanigrahy/taksha/releases"

// Client fetches releases.
type Client struct {
	Base string
	HTTP *http.Client
}

// New returns a client for TAK_DOWNLOAD_URL or the GitHub releases.
func New(timeout time.Duration) *Client {
	base := os.Getenv("TAK_DOWNLOAD_URL")
	if base == "" {
		base = DefaultBase
	}
	return &Client{
		Base: strings.TrimSuffix(base, "/"),
		HTTP: &http.Client{
			Timeout: timeout,
			// Keep the redirect from /latest so its target names the version.
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				if len(via) > 0 && strings.HasSuffix(via[0].URL.Path, "/latest") {
					return http.ErrUseLastResponse
				}
				return nil
			},
		},
	}
}

// Latest returns the newest release tag, such as v0.3.6.
func (c *Client) Latest() (string, error) {
	resp, err := c.HTTP.Get(c.Base + "/latest")
	if err != nil {
		return "", err
	}
	resp.Body.Close()
	loc := resp.Header.Get("Location")
	if loc == "" || resp.StatusCode/100 != 3 {
		return "", fmt.Errorf("could not tell the latest release (HTTP %d from %s/latest)", resp.StatusCode, c.Base)
	}
	tag := path.Base(loc)
	if !strings.HasPrefix(tag, "v") {
		return "", fmt.Errorf("unexpected release link %s", loc)
	}
	return tag, nil
}

// Asset is the archive name for this computer.
func Asset() string {
	ext := "tar.gz"
	if runtime.GOOS == "windows" {
		ext = "zip"
	}
	return fmt.Sprintf("tak_%s_%s.%s", runtime.GOOS, runtime.GOARCH, ext)
}

func (c *Client) get(tag, file string) ([]byte, error) {
	url := c.Base + "/download/" + tag + "/" + file
	resp, err := c.HTTP.Get(url)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("download %s: HTTP %d", url, resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 200<<20))
}

// Download fetches tag's archive for this computer, checks it against
// checksums.txt and returns the tak executable inside it.
func (c *Client) Download(tag string) ([]byte, error) {
	asset := Asset()
	sums, err := c.get(tag, "checksums.txt")
	if err != nil {
		return nil, err
	}
	want := ""
	for _, line := range strings.Split(string(sums), "\n") {
		if f := strings.Fields(line); len(f) == 2 && f[1] == asset {
			want = strings.ToLower(f[0])
		}
	}
	if want == "" {
		return nil, fmt.Errorf("release %s has no %s for this computer", tag, asset)
	}
	archive, err := c.get(tag, asset)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(archive)
	if hex.EncodeToString(sum[:]) != want {
		return nil, fmt.Errorf("checksum mismatch for %s; not installing", asset)
	}
	return extract(archive, strings.HasSuffix(asset, ".zip"))
}

func extract(archive []byte, isZip bool) ([]byte, error) {
	name := "tak"
	if runtime.GOOS == "windows" {
		name = "tak.exe"
	}
	if isZip {
		zr, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
		if err != nil {
			return nil, err
		}
		for _, f := range zr.File {
			if path.Base(f.Name) == name {
				rc, err := f.Open()
				if err != nil {
					return nil, err
				}
				defer rc.Close()
				return io.ReadAll(rc)
			}
		}
		return nil, fmt.Errorf("%s not found in the archive", name)
	}
	gz, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		return nil, err
	}
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return nil, fmt.Errorf("%s not found in the archive", name)
		}
		if err != nil {
			return nil, err
		}
		if path.Base(h.Name) == name && h.Typeflag == tar.TypeReg {
			return io.ReadAll(tr)
		}
	}
}

// Replace puts bin in place of the executable at exe. The running file is
// moved aside first (Windows cannot overwrite a running .exe) and removed on
// the next update.
func Replace(exe string, bin []byte) error {
	dir := filepath.Dir(exe)
	tmp := exe + ".new"
	if err := os.WriteFile(tmp, bin, 0o755); err != nil {
		return fmt.Errorf("cannot write to %s: %w", dir, err)
	}
	old := exe + ".old"
	_ = os.Remove(old)
	if runtime.GOOS == "windows" {
		if err := os.Rename(exe, old); err != nil {
			os.Remove(tmp)
			return err
		}
	}
	if err := os.Rename(tmp, exe); err != nil {
		if runtime.GOOS == "windows" {
			_ = os.Rename(old, exe)
		}
		os.Remove(tmp)
		return err
	}
	return nil
}

// Cleanup removes the copy a previous update moved aside.
func Cleanup(exe string) { _ = os.Remove(exe + ".old") }

// Newer reports whether tag (v1.2.3) is a later version than current (1.2.2).
// A development build is never behind.
func Newer(tag, current string) bool {
	if current == "dev" || current == "" {
		return false
	}
	a, b := parse(tag), parse(current)
	if a == nil || b == nil {
		return false
	}
	for i := 0; i < 3; i++ {
		if a[i] != b[i] {
			return a[i] > b[i]
		}
	}
	return false
}

func parse(v string) []int {
	v = strings.TrimPrefix(v, "v")
	if i := strings.IndexAny(v, "-+"); i >= 0 {
		v = v[:i]
	}
	parts := strings.Split(v, ".")
	if len(parts) != 3 {
		return nil
	}
	out := make([]int, 3)
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil {
			return nil
		}
		out[i] = n
	}
	return out
}

// Notice returns a one-line hint when a newer release exists, checking at
// most once a day (cached in the user cache folder) and giving up quickly
// when offline. TAKSHA_NO_UPDATE_CHECK=1 turns it off.
func Notice(current string) string {
	if os.Getenv("TAKSHA_NO_UPDATE_CHECK") != "" || current == "dev" {
		return ""
	}
	type cache struct {
		Tag     string    `json:"tag"`
		Checked time.Time `json:"checked"`
	}
	var c cache
	file := ""
	if dir, err := os.UserCacheDir(); err == nil {
		file = filepath.Join(dir, "taksha", "latest.json")
		if b, err := os.ReadFile(file); err == nil {
			_ = json.Unmarshal(b, &c)
		}
	}
	if time.Since(c.Checked) > 24*time.Hour {
		tag, err := New(3 * time.Second).Latest()
		if err != nil {
			return ""
		}
		c = cache{Tag: tag, Checked: time.Now().UTC()}
		if file != "" {
			_ = os.MkdirAll(filepath.Dir(file), 0o755)
			if b, err := json.Marshal(c); err == nil {
				_ = os.WriteFile(file, b, 0o644)
			}
		}
	}
	if Newer(c.Tag, current) {
		return fmt.Sprintf("tak %s is available (you have %s). Run `tak update` to install it.", strings.TrimPrefix(c.Tag, "v"), current)
	}
	return ""
}
