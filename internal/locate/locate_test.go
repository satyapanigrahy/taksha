package locate

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func mkrepo(t *testing.T, p string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(p, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
}

func TestFindsGitFoldersByNameOnly(t *testing.T) {
	root := t.TempDir()
	want := []string{filepath.Join(root, "dev", "Orders-API"), filepath.Join(root, "work", "a", "orders-api")}
	for _, p := range want {
		mkrepo(t, p)
	}
	mkrepo(t, filepath.Join(root, "node_modules", "orders-api"))                    // skipped folder
	mkrepo(t, filepath.Join(root, ".cache", "orders-api"))                          // hidden folder
	os.MkdirAll(filepath.Join(root, "notes", "orders-api"), 0o755)                  // not a git repo
	mkrepo(t, filepath.Join(root, "a", "b", "c", "d", "e", "f", "g", "orders-api")) // too deep
	got, err := Find("orders-api", []string{root}, Options{})
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v %v, want %v", got, err, want)
	}
	if got, _ := Find("nothing", []string{root}, Options{}); len(got) != 0 {
		t.Fatalf("found %v", got)
	}
}

func TestDrives(t *testing.T) {
	if len(Drives()) == 0 {
		t.Fatal("no drives")
	}
}
