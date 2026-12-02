package main

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/imos/lacia-system/internal/effect/disk"
)

// lacia update on a machine set up from a clone builds the clone again with
// make install, rather than taking the install script and the release.
// ~/.lacia/src is a directory, which a check for a file does not see.
func TestUpdateBuildsClone(t *testing.T) {
	if _, err := os.Stat("/usr/bin/make"); err != nil {
		t.Skip("no /usr/bin/make")
	}
	env, home := setupEnv(t)
	src := filepath.Join(home, ".lacia", "src")
	os.MkdirAll(src, 0o755)
	writeFile(t, filepath.Join(src, "Makefile"), "install:\n\techo built > built\n")
	writeFile(t, filepath.Join(src, ".gitignore"), "built\n")
	gitOut(t, env, src, "init", "--quiet")
	gitOut(t, env, src, "add", ".")
	gitOut(t, env, src, "-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "--quiet", "-m", "first")

	out, err := runChild(t, env, "update")
	if err != nil {
		t.Fatalf("update: %v\n%s", err, out)
	}
	if _, err := os.Stat(filepath.Join(src, "built")); err != nil {
		t.Errorf("make install did not run in the clone: %v\n%s", err, out)
	}
	if strings.Contains(out, "導入のスクリプト") {
		t.Errorf("update took the install script:\n%s", out)
	}
}

// The notifier is an .app, a directory.
func TestNotifierInstalled(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("the notifier is for macOS")
	}
	t.Setenv("HOME", t.TempDir())
	if notifierInstalled() {
		t.Fatal("installed before the app is there")
	}
	os.MkdirAll(notifierApp(), 0o755)
	if !notifierInstalled() {
		t.Error("the app is there, but it is not seen")
	}
}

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
	if err := installWindowsBinary(tools, source); err != nil {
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
	if err := installWindowsBinary(tools, source+".missing"); err == nil {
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
