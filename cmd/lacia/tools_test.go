package main

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/imos/lacia-system/internal/effect/program"
)

func TestToolsInstallRefusesUnknownNames(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("LACIA_HOME", t.TempDir())
	for _, args := range [][]string{{"install", "vim"}, {"install", "--again"}, {"remove"}} {
		if err := runTools(args); err == nil {
			t.Errorf("lacia tools %s did not refuse", strings.Join(args, " "))
		}
	}
}

func TestToolVersionReadsTheFirstLine(t *testing.T) {
	tool := fakeScript(t, filepath.Join(t.TempDir(), "tool"), "#!/bin/sh\necho 'tool 1.2.3'\necho more\n")
	_, version, err := toolVersion(t.Context(), program.Codex(tool))
	if err != nil || version != "tool 1.2.3" {
		t.Fatalf("got %q %v", version, err)
	}
}
