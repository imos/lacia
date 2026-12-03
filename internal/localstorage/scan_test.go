package localstorage

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestScanEmptyLocalAndLimit(t *testing.T) {
	root := testRoot(t)
	configDir := filepath.Join(root, ".lacia")
	if err := os.Mkdir(configDir, 0755); err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(configDir, "local-storage.json")
	writeFile(t, config, `{"limit_gib":0.000001}`)
	report, err := Scan(root, time.Now())
	if err != nil || !report.Complete || report.Bytes != 0 || report.LimitGiB != 0.000001 || report.ExceedsLimit || len(report.Entries) != 0 {
		t.Fatalf("Scan = %+v, %v", report, err)
	}
	if err = os.Mkdir(filepath.Join(root, "local"), 0755); err != nil {
		t.Fatal(err)
	}
	// Larger than what NTFS keeps inside its own records.
	writeFile(t, filepath.Join(root, "local", "data"), strings.Repeat("x", 64<<10))
	report, err = Scan(root, time.Now())
	if err != nil || !report.Complete || !report.ExceedsLimit {
		t.Fatalf("Scan with data = %+v, %v", report, err)
	}
	for _, value := range []string{`{"limit_gib":false}`, `{"limit_gib":null}`, `{"limit_gib":0}`, `{"limit_gib":1e999}`, `null`} {
		writeFile(t, config, value)
		if _, err := Scan(root, time.Now()); err == nil {
			t.Errorf("Scan accepted %s", value)
		}
	}
}

func TestScanRejectsLinkedRootAndLocal(t *testing.T) {
	root := testRoot(t)
	if err := os.Mkdir(filepath.Join(root, "repo"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "repo"), filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	if _, err := Scan(filepath.Join(root, "link"), time.Now()); err == nil {
		t.Fatal("accepted a linked repository")
	}
	if err := os.Symlink(filepath.Join(root, "repo"), filepath.Join(root, "local")); err != nil {
		t.Fatal(err)
	}
	if _, err := Scan(root, time.Now()); err == nil {
		t.Fatal("accepted a linked local directory")
	}
}

func testRoot(t *testing.T) string {
	t.Helper()
	path, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return path
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
}
