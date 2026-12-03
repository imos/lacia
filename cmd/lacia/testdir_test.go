package main

import (
	"path/filepath"
	"testing"

	"github.com/imos/lacia-system/internal/effect/disk"
	"github.com/imos/lacia-system/internal/schedule"
)

// testDir opens dir as a directory lacia may write in.
func testDir(t *testing.T, dir string) *disk.Dir {
	t.Helper()
	d, err := disk.OpenTools(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	return d
}

// stateFile opens the directory of path, and names the file in it.
func stateFile(t *testing.T, path string) schedule.StateFile {
	t.Helper()
	return schedule.StateFile{Dir: testDir(t, filepath.Dir(path)), Name: filepath.Base(path)}
}

// setHome makes dir the home of this test: HOME, and USERPROFILE, which
// os.UserHomeDir reads on Windows.
func setHome(t *testing.T, dir string) {
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)
}

// childHome makes dir the home of a child process, as setHome does.
func childHome(dir string) []string { return []string{"HOME=" + dir, "USERPROFILE=" + dir} }
