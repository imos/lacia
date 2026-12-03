package permtest

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCheck(t *testing.T) {
	path := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Check(path, 0o600); err != nil {
		t.Error(err)
	}
	if err := Check(filepath.Join(t.TempDir(), "missing"), 0o600); err == nil {
		t.Error("a missing file passed")
	}
}
