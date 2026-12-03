package localstorage

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A file reached by two hard links is counted once, a link is listed and
// not followed, and the age comes from the newest file.
func TestScanOnWindows(t *testing.T) {
	root := testRoot(t)
	now := time.Now().Truncate(time.Second)
	old := now.Add(-100 * 24 * time.Hour)
	local := filepath.Join(root, "local")
	nested := filepath.Join(local, "a")
	if err := os.MkdirAll(nested, 0o755); err != nil {
		t.Fatal(err)
	}
	first := filepath.Join(nested, "body")
	writeFile(t, first, strings.Repeat("x", 64<<10))
	if err := os.Link(first, filepath.Join(local, "b")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(root, filepath.Join(nested, "skip")); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(first, old, old); err != nil {
		t.Fatal(err)
	}
	report, err := Scan(root, now)
	if err != nil || !report.Complete || len(report.Entries) != 2 {
		t.Fatalf("Scan = %+v, %v", report, err)
	}
	a, b := report.Entries[0], report.Entries[1]
	if a.Name != "a" || a.Bytes < 64<<10 || a.AgeDays >= 1 || len(a.Symlinks) != 1 || a.Symlinks[0] != filepath.Join("a", "skip") {
		t.Fatalf("entry a = %+v", a)
	}
	if b.Name != "b" || b.Bytes != 0 || b.AgeDays != 100 || !b.ReviewDue {
		t.Fatalf("entry b = %+v", b)
	}
	if report.Bytes < a.Bytes {
		t.Fatalf("report = %+v", report)
	}
}
