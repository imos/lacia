package disk

import (
	"os"
	"path/filepath"
	"testing"
)

func TestWindowsLockFile(t *testing.T) {
	dir := t.TempDir()
	d, err := OpenTools(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	first, err := d.OpenLock("item.lock", 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	second, err := d.OpenLock("item.lock", 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	if err := LockFile(first, false); err != nil {
		t.Fatal(err)
	}
	if err := LockFile(second, false); err == nil {
		t.Fatal("a second handle acquired the lock")
	}
	if _, err := first.WriteString("item"); err != nil {
		t.Fatal(err)
	}
	if err := UnlockFile(first); err != nil {
		t.Fatal(err)
	}
	if err := LockFile(second, false); err != nil {
		t.Fatal(err)
	}
	if err := UnlockFile(second); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(dir, "item.lock"), filepath.Join(dir, "link.lock")); err == nil {
		if f, err := d.OpenLock("link.lock", 0o600); err == nil {
			f.Close()
			t.Fatal("a symlink opened as a lock file")
		}
	} else {
		t.Logf("could not create a symlink: %v", err)
	}
}
