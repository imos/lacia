package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// lacia update on a machine set up from a clone builds the clone again with
// the Go of the machine, and runs lacia setup of what it built, rather than
// taking the install script and the release. ~/.lacia/src is a directory,
// which a check for a file does not see.
func TestUpdateBuildsClone(t *testing.T) {
	if runtime.GOOS == "windows" {
		// lacia update of the trial on Windows builds the commit taken out
		// in its own source; the Windows job of the CI runs it in a step
		// of its own.
		t.Skip("lacia update builds the source of the trial on Windows")
	}
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Skip("no go")
	}
	cache, err := exec.Command(goBin, "env", "GOCACHE").Output()
	if err != nil {
		t.Fatal(err)
	}
	env, home := setupEnv(t)
	// The build reuses the cache of this test, and finds go as the owner's
	// shell does.
	env = append(env, "GOCACHE="+strings.TrimSpace(string(cache)), "GOFLAGS=", "GOTOOLCHAIN=local",
		"PATH="+filepath.Dir(goBin)+string(os.PathListSeparator)+os.Getenv("PATH"))
	src := filepath.Join(home, ".lacia", "src")
	writeFile(t, filepath.Join(src, "go.mod"), "module example.com/clone\n\ngo 1.21\n")
	writeFile(t, filepath.Join(src, "cmd", "lacia", "main.go"), `package main

import "os"

// The binary built from the clone writes down how it was called.
func main() { os.WriteFile("called", []byte(os.Args[1]), 0o644) }
`)
	writeFile(t, filepath.Join(src, ".gitignore"), "called\n")
	gitOut(t, env, src, "init", "--quiet")
	gitOut(t, env, src, "add", ".")
	gitOut(t, env, src, "-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "--quiet", "-m", "first")

	out, err := runChild(t, env, "update")
	if err != nil {
		t.Fatalf("update: %v\n%s", err, out)
	}
	if called, err := os.ReadFile(filepath.Join(src, "called")); err != nil || string(called) != "setup" {
		t.Errorf("lacia setup of the build did not run in the clone: %q, %v\n%s", called, err, out)
	}
	if strings.Contains(out, "導入のスクリプト") {
		t.Errorf("update took the install script:\n%s", out)
	}
}
