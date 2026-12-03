//go:build unix

package localstorage

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestScanAllocationAndSymlinks(t *testing.T) {
	root := testRoot(t)
	now := time.Now().Truncate(time.Second)
	old := now.Add(-100 * 24 * time.Hour)
	local := filepath.Join(root, "local")
	nested := filepath.Join(local, "a")
	if err := os.MkdirAll(nested, 0755); err != nil {
		t.Fatal(err)
	}
	first := filepath.Join(nested, "body")
	writeFile(t, first, "content")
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
	var fileStat, dirStat, localStat unix.Stat_t
	for path, stat := range map[string]*unix.Stat_t{first: &fileStat, nested: &dirStat, local: &localStat} {
		if err := unix.Stat(path, stat); err != nil {
			t.Fatal(err)
		}
	}
	a, b := report.Entries[0], report.Entries[1]
	if a.Name != "a" || a.Bytes != (fileStat.Blocks+dirStat.Blocks)*512 || a.AgeDays >= 1 || len(a.Symlinks) != 1 || a.Symlinks[0] != "a/skip" {
		t.Fatalf("entry a = %+v", a)
	}
	if b.Name != "b" || b.Bytes != 0 || b.AgeDays != 100 || !b.ReviewDue {
		t.Fatalf("entry b = %+v", b)
	}
	if report.Bytes != a.Bytes+localStat.Blocks*512 || report.LimitGiB != 10 || report.ExceedsLimit {
		t.Fatalf("report = %+v", report)
	}
}
