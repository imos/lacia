//go:build !windows

package main

import (
	"os"
	"testing"
)

// fakeScript puts a shell script at path to stand in for a command, and
// returns the path to start the command by.
func fakeScript(t *testing.T, path, script string) string {
	t.Helper()
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

// runScriptBeside has nothing to run: the scripts run as they are.
func runScriptBeside() (int, bool) { return 0, false }
