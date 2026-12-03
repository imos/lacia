//go:build unix

package disk

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestPrivate(t *testing.T) {
	dir := t.TempDir()
	secret := filepath.Join(dir, "secret")
	if err := os.WriteFile(secret, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Private(secret); err != nil {
		t.Errorf("a file of 0600: %v", err)
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(secret, link); err != nil {
		t.Fatal(err)
	}
	if err := Private(link); err != nil {
		t.Errorf("a link to a file of 0600: %v", err)
	}
	for _, mode := range []os.FileMode{0o640, 0o604, 0o620} {
		if err := os.Chmod(secret, mode); err != nil {
			t.Fatal(err)
		}
		if err := Private(secret); !errors.Is(err, errNotPrivate) {
			t.Errorf("a file of %v: %v", mode, err)
		}
	}
	if err := Private(filepath.Join(dir, "missing")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a missing file: %v", err)
	}
	// Files of the system belong to root.
	if os.Geteuid() != 0 {
		if err := Private("/bin/sh"); !errors.Is(err, errNotPrivate) {
			t.Errorf("a file of root: %v", err)
		}
	}
}
