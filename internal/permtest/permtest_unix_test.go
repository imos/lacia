//go:build unix

package permtest

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCheckComparesTheBits(t *testing.T) {
	path := filepath.Join(t.TempDir(), "shared")
	if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Check(path, 0o600); err == nil {
		t.Error("0644 passed for 0600")
	}
	if err := Check(path, 0o644); err != nil {
		t.Error(err)
	}
}
