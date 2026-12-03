//go:build !windows

package main

import (
	"os"

	"github.com/imos/lacia-system/internal/platform"
)

// serveDefinition is what starts the server at login. The binary is named
// directly, so macOS lists it as lacia, and launchd, which reads no shell
// settings, is given the PATH and LANG of this terminal: with only its own
// PATH it finds neither Codex, Claude Code nor gh. HOME is written too, so
// a trial run with another home keeps its files there.
func serveDefinition(c *serveConfig, bin, label string) (platform.ServiceDef, error) {
	return platform.ServiceDef{
		Label:  label,
		Binary: bin,
		Args:   []string{"serve", "--config", *c.str("config")},
		Env:    serviceEnv(),
		Log:    serveLog(),
	}, nil
}

// serviceEnv is the environment of this terminal that a service is given.
func serviceEnv() []string {
	lang := os.Getenv("LANG")
	if lang == "" {
		lang = "ja_JP.UTF-8"
	}
	return []string{"PATH=" + os.Getenv("PATH"), "LANG=" + lang, "HOME=" + os.Getenv("HOME")}
}
