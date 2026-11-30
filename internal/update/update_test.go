package update

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// Release builds a fake release archive holding bin, as GoReleaser does.
func Release(t *testing.T, bin []byte) []byte {
	t.Helper()
	name := "tak"
	if runtime.GOOS == "windows" {
		name = "tak.exe"
	}
	var buf bytes.Buffer
	if strings.HasSuffix(Asset(), ".zip") {
		zw := zip.NewWriter(&buf)
		w, _ := zw.Create(name)
		w.Write(bin)
		zw.Close()
		return buf.Bytes()
	}
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	tw.WriteHeader(&tar.Header{Name: "README.md", Mode: 0o644, Size: 2, Typeflag: tar.TypeReg})
	tw.Write([]byte("hi"))
	tw.WriteHeader(&tar.Header{Name: name, Mode: 0o755, Size: int64(len(bin)), Typeflag: tar.TypeReg})
	tw.Write(bin)
	tw.Close()
	gz.Close()
	return buf.Bytes()
}

func server(t *testing.T, tag string, archive []byte, badSum bool) *httptest.Server {
	sum := sha256.Sum256(archive)
	hexsum := hex.EncodeToString(sum[:])
	if badSum {
		hexsum = strings.Repeat("0", 64)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/r/latest", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/r/tag/"+tag, http.StatusFound)
	})
	mux.HandleFunc("/r/download/"+tag+"/checksums.txt", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, "%s  %s\n%s  other.zip\n", hexsum, Asset(), strings.Repeat("1", 64))
	})
	mux.HandleFunc("/r/download/"+tag+"/"+Asset(), func(w http.ResponseWriter, r *http.Request) { w.Write(archive) })
	s := httptest.NewServer(mux)
	t.Cleanup(s.Close)
	return s
}

func TestLatestDownloadAndReplace(t *testing.T) {
	s := server(t, "v9.9.9", Release(t, []byte("new tak")), false)
	t.Setenv("TAK_DOWNLOAD_URL", s.URL+"/r")
	c := New(5 * time.Second)
	tag, err := c.Latest()
	if err != nil || tag != "v9.9.9" {
		t.Fatalf("latest %q %v", tag, err)
	}
	bin, err := c.Download(tag)
	if err != nil || string(bin) != "new tak" {
		t.Fatalf("download %q %v", bin, err)
	}
	exe := filepath.Join(t.TempDir(), "tak")
	os.WriteFile(exe, []byte("old tak"), 0o755)
	if err := Replace(exe, bin); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(exe); string(b) != "new tak" {
		t.Fatalf("exe = %q", b)
	}
}

func TestChecksumMismatchInstallsNothing(t *testing.T) {
	s := server(t, "v9.9.9", Release(t, []byte("evil")), true)
	t.Setenv("TAK_DOWNLOAD_URL", s.URL+"/r")
	if _, err := New(5 * time.Second).Download("v9.9.9"); err == nil || !strings.Contains(err.Error(), "checksum mismatch") {
		t.Fatalf("err = %v", err)
	}
}

func TestNewer(t *testing.T) {
	for _, c := range []struct {
		tag, cur string
		want     bool
	}{{"v0.3.6", "0.3.5", true}, {"v0.3.5", "0.3.5", false}, {"v0.3.10", "0.3.9", true}, {"v1.0.0", "0.9.9", true}, {"v0.3.4", "0.3.5", false}, {"v0.4.0", "dev", false}, {"junk", "0.3.5", false}} {
		if Newer(c.tag, c.cur) != c.want {
			t.Errorf("Newer(%s, %s) != %v", c.tag, c.cur, c.want)
		}
	}
}

func TestNoticeOncePerDay(t *testing.T) {
	s := server(t, "v9.9.9", nil, false)
	t.Setenv("TAK_DOWNLOAD_URL", s.URL+"/r")
	cache := t.TempDir()
	t.Setenv("XDG_CACHE_HOME", cache)
	t.Setenv("HOME", cache)
	t.Setenv("LocalAppData", cache)
	if n := Notice("0.3.5"); !strings.Contains(n, "tak 9.9.9 is available") || !strings.Contains(n, "tak update") {
		t.Fatalf("notice %q", n)
	}
	s.Close() // offline now: the cached answer is used
	if n := Notice("0.3.5"); n == "" {
		t.Fatal("cached notice missing")
	}
	t.Setenv("TAKSHA_NO_UPDATE_CHECK", "1")
	if Notice("0.3.5") != "" {
		t.Fatal("check must be off")
	}
}
