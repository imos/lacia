package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/imos/lacia-system/internal/home"
	"github.com/imos/lacia-system/internal/platform"
)

// serveDefinition is what starts the server at sign-in. Task Scheduler
// gives the server an environment of its own, so the places that lacia
// reads from the environment elsewhere are given as arguments, as absolute
// paths.
func serveDefinition(c *serveConfig, bin, label string) (platform.ServiceDef, error) {
	paths := []string{bin, home.Dir(os.Getenv), *c.str("config"), *c.str("state"), c.root}
	for i, path := range paths {
		if path == "" {
			return platform.ServiceDef{}, errors.New("Windowsタスクに渡す設定ファイルの名前がありません")
		}
		abs, err := filepath.Abs(path)
		if err != nil {
			return platform.ServiceDef{}, err
		}
		paths[i] = abs
	}
	bin, tools, config, state, root := paths[0], paths[1], paths[2], paths[3], paths[4]
	if strings.HasSuffix(*c.str("config"), `\`) || strings.HasSuffix(*c.str("config"), "/") {
		return platform.ServiceDef{}, errors.New("Windowsタスクに渡す設定ファイルの名前がありません")
	}
	return platform.ServiceDef{
		Label:  label,
		Binary: bin,
		Args:   []string{"serve", "--windows-task-home", tools, "--config", config, "--state", state},
		Dir:    root,
	}, nil
}
