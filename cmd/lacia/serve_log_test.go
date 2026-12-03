//go:build unix

package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/imos/lacia-system/internal/effect/disk"
)

// The log is set aside at start once it has grown, and what the server
// writes afterwards goes to a new file. On Windows, the server copies its
// output to the log itself and sets nothing aside (serve_log_windows.go).
func TestRotateServeLog(t *testing.T) {
	tools, err := disk.OpenTools(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer tools.Close()
	if err := tools.WriteFile("logs/serve.log", []byte("old lines\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := tools.OpenAppend("logs/serve.log", 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	if err := rotateServeLog(tools, 1<<20, out); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(tools.Path(), "logs", "serve.log.1")); err == nil {
		t.Fatal("a small log was set aside")
	}
	if err := rotateServeLog(tools, 4, out); err != nil {
		t.Fatal(err)
	}
	out.WriteString("new line\n")
	old, _ := os.ReadFile(filepath.Join(tools.Path(), "logs", "serve.log.1"))
	current, _ := os.ReadFile(filepath.Join(tools.Path(), "logs", "serve.log"))
	if string(old) != "old lines\n" || string(current) != "new line\n" {
		t.Errorf("serve.log.1 = %q, serve.log = %q", old, current)
	}
}
