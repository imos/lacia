package main

import (
	"path/filepath"
	"testing"

	"github.com/imos/lacia-system/internal/effect/disk"
)

// The trial keeps the old executable after switching and can restore it
// without touching the sources or the records.
func TestWindowsTrialBinaryRollback(t *testing.T) {
	tools, err := disk.OpenTools(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer tools.Close()
	if err := tools.WriteFile(windowsBinary, []byte("old"), 0o755); err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(t.TempDir(), "lacia.exe")
	writeFile(t, source, "new")
	if err := replaceBinary(tools, source); err != nil {
		t.Fatal(err)
	}
	check := func(name, want string) {
		t.Helper()
		content, err := tools.ReadFile(name)
		if err != nil || string(content) != want {
			t.Fatalf("%s = %q, %v; want %q", name, content, err, want)
		}
	}
	check(windowsBinary, "new")
	check(windowsPrevious, "old")
	if err := restoreWindowsBinary(tools); err != nil {
		t.Fatal(err)
	}
	check(windowsBinary, "old")

	// A failed attempt to stage another binary must leave the running
	// version intact. Also recover a crash between the two renames.
	if err := replaceBinary(tools, source+".missing"); err == nil {
		t.Fatal("missing source did not stop the update")
	}
	check(windowsBinary, "old")
	if err := tools.Rename(windowsBinary, windowsPrevious); err != nil {
		t.Fatal(err)
	}
	if found, err := recoverInterruptedWindowsSwap(tools); err != nil || !found {
		t.Fatalf("recover interrupted swap = %v, %v", found, err)
	}
	check(windowsBinary, "old")
}
