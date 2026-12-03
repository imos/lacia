package main

import (
	"os"
	"testing"

	"github.com/imos/lacia-system/internal/platform"
)

// fakeProgram puts a program at path that lacia finds and does not run. It
// returns the path the program is found at: with .exe on Windows, which
// finds a program only by that name.
func fakeProgram(t *testing.T, path string) string {
	t.Helper()
	path += platform.ExeSuffix
	writeFile(t, path, "#!/bin/sh\n")
	if err := os.Chmod(path, 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}
