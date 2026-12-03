//go:build !darwin && !windows

package main

import (
	"os"
	"path/filepath"

	"github.com/imos/lacia-system/internal/home"
	"github.com/imos/lacia-system/internal/platform"
)

// agentDefinition is what starts lacia agent at login, with its settings
// and state in dir. It is given the environment the server is given.
func agentDefinition(bin, dir string) (platform.ServiceDef, error) {
	return platform.ServiceDef{
		Label:       agentLabel(),
		Description: "Lacia notifications",
		Binary:      bin,
		Args:        []string{"agent", "--notify", "--config", filepath.Join(dir, "config.json"), "--state", filepath.Join(dir, "state")},
		Env:         serviceEnv(),
		Log:         filepath.Join(home.Dir(os.Getenv), "logs", "agent.log"),
	}, nil
}
