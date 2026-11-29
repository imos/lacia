package main

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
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
