package permtest

import (
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"
)

// A file of the system is not the user's, whatever bits Go reads.
func TestCheckLooksAtTheOwner(t *testing.T) {
	system, err := windows.GetSystemDirectory()
	if err != nil {
		t.Fatal(err)
	}
	if err := Check(filepath.Join(system, "kernel32.dll"), 0o600); err == nil {
		t.Error("a file of the system passed as private")
	}
	if err := Check(filepath.Join(system, "kernel32.dll"), 0o644); err != nil {
		t.Errorf("a file open to others: %v", err)
	}
}
