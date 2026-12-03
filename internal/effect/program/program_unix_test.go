//go:build unix

// These tests start /bin/sh and read $SHELL, which only Unix has.

package program

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
)

func TestOutput(t *testing.T) {
	dir := t.TempDir()
	out, err := Sh().Output(context.Background(), dir, "-c", "pwd")
	if err != nil {
		t.Fatal(err)
	}
	// The temporary directory may be reached through a symbolic link.
	if filepath.Base(strings.TrimSpace(string(out))) != filepath.Base(dir) {
		t.Errorf("ran in %q, want %q", out, dir)
	}

	_, err = Sh().Output(context.Background(), "", "-c", "echo broken >&2; exit 3")
	if code, ok := ExitCode(err); !ok || code != 3 {
		t.Errorf("exit code = %d, %v; want 3", code, ok)
	}
	if err == nil || !strings.Contains(err.Error(), "/bin/sh -c") || !strings.HasSuffix(err.Error(), ": broken") {
		t.Errorf("error = %v; want the command and its stderr", err)
	}
}

func TestShell(t *testing.T) {
	t.Setenv("SHELL", "/bin/zsh")
	if Shell().Name() != "/bin/zsh" {
		t.Errorf("Shell() = %q, want $SHELL", Shell().Name())
	}
	// A relative $SHELL would be looked up in PATH, so it is not used.
	t.Setenv("SHELL", "zsh")
	if Shell().Name() != "/bin/sh" {
		t.Errorf("Shell() with a relative $SHELL = %q, want /bin/sh", Shell().Name())
	}
}
