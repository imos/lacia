//go:build unix

package notify

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// Windows has no bits to open a directory with; disk.Private's tests
// refuse a file of another owner there.
func TestAnOpenDirectoryIsRefused(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "private")
	files := testDir(t, dir)
	if err := SaveState(files, "agent-state.json", NewState()); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := SaveState(files, "agent-state.json", NewState()); !errors.Is(err, ErrDirectoryPrivate) {
		t.Errorf("an open directory: %v", err)
	}
}
