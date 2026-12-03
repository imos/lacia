package disk

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"
)

// A file lacia makes is its user's; a file of the system is not.
func TestWindowsPrivate(t *testing.T) {
	dir := t.TempDir()
	secret := filepath.Join(dir, "secret")
	if err := os.WriteFile(secret, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Private(secret); err != nil {
		t.Errorf("a file of this user: %v", err)
	}
	if err := Private(dir); err != nil {
		t.Errorf("a directory of this user: %v", err)
	}
	system, err := windows.GetSystemDirectory()
	if err != nil {
		t.Fatal(err)
	}
	if err := Private(filepath.Join(system, "kernel32.dll")); !errors.Is(err, errNotPrivate) {
		t.Errorf("a file of the system: %v", err)
	}
	if err := Private(filepath.Join(dir, "missing")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a missing file: %v", err)
	}
}
