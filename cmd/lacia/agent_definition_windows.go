package main

import (
	"os"
	"path/filepath"

	"github.com/imos/lacia-system/internal/home"
	"github.com/imos/lacia-system/internal/platform"
)

// agentDefinition is what starts lacia agent at sign-in, with its settings
// and state in dir. As for the server, Task Scheduler gives it an
// environment of its own, so the tools directory is an argument.
func agentDefinition(bin, dir string) (platform.ServiceDef, error) {
	paths := []string{bin, home.Dir(os.Getenv), dir}
	for i, path := range paths {
		abs, err := filepath.Abs(path)
		if err != nil {
			return platform.ServiceDef{}, err
		}
		paths[i] = abs
	}
	bin, tools, dir := paths[0], paths[1], paths[2]
	return platform.ServiceDef{
		Label:  agentLabel(),
		Binary: bin,
		Args: []string{"agent", "--windows-task-home", tools, "--notify",
			"--config", filepath.Join(dir, "config.json"), "--state", filepath.Join(dir, "state")},
		Dir: dir,
	}, nil
}
