// Package fakecmd lets a test binary stand in for a command that lacia
// starts, such as claude or codex. A shell script cannot: Windows runs only
// programs. The test copies its own binary under the command's name, and
// its TestMain acts as the command when Name says so.
package fakecmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/imos/lacia-system/internal/effect/disk"
	"github.com/imos/lacia-system/internal/platform"
)

// Install copies the running test binary into dir as the command name,
// with .exe on Windows, and returns its path.
func Install(t testing.TB, dir, name string) string {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	name += platform.ExeSuffix
	d, err := disk.OpenTools(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if err := d.WriteFile(name, data, 0o700); err != nil {
		t.Fatal(err)
	}
	return filepath.Join(dir, name)
}

// Name is the command the running binary stands in for: its own name,
// without .exe. A test binary run as itself has a name of its own, such as
// claudecode.test.
func Name() string {
	return strings.TrimSuffix(filepath.Base(os.Args[0]), platform.ExeSuffix)
}
