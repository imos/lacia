//go:build !windows

package main

import (
	"context"
	"os"
	"path/filepath"

	"github.com/imos/lacia-system/internal/caller"
	"github.com/imos/lacia-system/internal/effect/disk"
	"github.com/imos/lacia-system/internal/effect/program"
)

// ghBinary is where lacia setup puts gh, beside lacia.
const ghBinary = "bin/gh"

// gitTool is nothing to install here: on macOS, lacia setup opens the
// installer of Apple's command line tools, and on Linux Git comes from the
// package manager, which needs an administrator (developerToolsMissing).
func gitTool() (setupTool, bool) { return setupTool{}, false }

// agentInstaller is the official line that installs the agent, and what
// runs it. Codex asks whether to start at the end, which lacia setup does
// in its own time.
func agentInstaller(kind string) (string, func(context.Context) error) {
	line := map[string]string{
		caller.Claude: "curl -fsSL https://claude.ai/install.sh | bash",
		caller.Codex:  "curl -fsSL https://chatgpt.com/codex/install.sh | sh",
	}[kind]
	return line, func(ctx context.Context) error {
		cmd := program.Sh().Command(ctx, "-c", line)
		cmd.Env = append(os.Environ(), "CODEX_NON_INTERACTIVE=1")
		return attached(cmd, "")
	}
}

// linkGh puts gh in ~/.local/bin, as lacia is, unless a gh of the owner's
// is there.
func linkGh(gh string) error {
	if target, err := os.Readlink(filepath.Join(userBin(), "gh")); err != nil && pathExists(filepath.Join(userBin(), "gh")) || err == nil && target != gh && pathExists(target) {
		return nil
	}
	return disk.LinkCommand("gh", gh)
}

// refreshPath finds what lacia setup installed: the installers of the
// agents put them in ~/.local/bin, and gh is in the tools directory.
func refreshPath(tools string) {
	prependPath(filepath.Join(tools, "bin"), userBin())
}
