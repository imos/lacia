package program

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestFind(t *testing.T) {
	if _, err := Lacia("/nonexistent/lacia").Find(); err == nil {
		t.Error("found a program that does not exist")
	}
	if err := Lacia("/nonexistent/lacia").Replace(nil, nil); err == nil {
		t.Error("replaced this process with a program that does not exist")
	}
}

// FindIn looks only in the PATH it is given, as the server would.
func TestFindIn(t *testing.T) {
	dir := t.TempDir()
	name := "lacia-find-test"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	found, err := Codex("lacia-find-test").FindIn(string(os.PathListSeparator) + dir)
	if err != nil || found != filepath.Join(dir, name) {
		t.Errorf("FindIn = %q, %v; want %q", found, err, filepath.Join(dir, name))
	}
	if _, err := Codex("lacia-find-test").FindIn(t.TempDir()); err == nil {
		t.Error("found a program outside the PATH given")
	}
	if found, err := Codex(filepath.Join(dir, "lacia-find-test")).FindIn(""); err != nil || found != filepath.Join(dir, name) {
		t.Errorf("FindIn with a path = %q, %v", found, err)
	}
}
