package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows/registry"

	"github.com/imos/lacia-system/internal/caller"
	"github.com/imos/lacia-system/internal/effect/program"
)

// The archive of GitHub CLI for Windows, and where lacia setup puts gh:
// beside lacia, in the directory the server puts in the owner's PATH.
const (
	ghPlatform, ghArchive = "windows", ".zip"
	ghBinary              = "bin/gh.exe"
)

// gitTool installs Git for Windows with winget, which comes with Windows
// 11 and recent Windows 10. Git Credential Manager comes with it, and Git
// Bash, which Claude Code uses when it is there.
func gitTool() (setupTool, bool) {
	later := "https://git-scm.com/install/windows から入れ、新しいPowerShellでlacia setupをもう1度実行してください。"
	if _, err := program.Winget().Find(); err != nil {
		return setupTool{name: "Git for Windows", about: "記録をしまうGitです", from: "wingetが見つからないので、ここでは入れられません。", later: later,
			install: func(context.Context) error { return errWingetMissing }}, true
	}
	return setupTool{
		name:  "Git for Windows",
		about: "記録をしまうGitです。サインインの情報を預かるGit Credential Managerも一緒に入ります",
		from:  "wingetで入れます（winget install --id Git.Git -e --source winget）。管理者の確認の画面が出たら、許可してください。",
		later: later,
		install: func(ctx context.Context) error {
			return attached(program.Winget().Command(ctx, "install", "--id", "Git.Git", "-e", "--source", "winget",
				"--accept-package-agreements", "--accept-source-agreements"), "")
		},
	}, true
}

var errWingetMissing = errors.New("wingetが見つかりません。Windowsにはじめてサインインした直後は、Microsoft StoreのApp Installerの準備が終わるまで使えません")

// agentInstaller is the official line that installs the agent, and what
// runs it in Windows PowerShell.
func agentInstaller(kind string) (string, func(context.Context) error) {
	line := map[string]string{
		caller.Claude: "irm https://claude.ai/install.ps1 | iex",
		caller.Codex:  "irm https://chatgpt.com/codex/install.ps1 | iex",
	}[kind]
	return line, func(ctx context.Context) error {
		powershell, err := program.PowerShell()
		if err != nil {
			return err
		}
		cmd := powershell.Command(ctx, "-NoLogo", "-NoProfile", "-ExecutionPolicy", "Bypass", "-Command", line)
		cmd.Env = append(os.Environ(), "CODEX_NON_INTERACTIVE=1")
		return attached(cmd, "")
	}
}

// linkGh has nothing to link: the tools directory is in PATH on Windows.
func linkGh(string) error { return nil }

// refreshPath reads PATH again from the settings of Windows, where winget
// and the installers of the agents add to it, as a new terminal would.
func refreshPath(tools string) {
	var dirs []string
	for _, k := range []struct {
		root registry.Key
		path string
	}{
		{registry.LOCAL_MACHINE, `SYSTEM\CurrentControlSet\Control\Session Manager\Environment`},
		{registry.CURRENT_USER, `Environment`},
	} {
		key, err := registry.OpenKey(k.root, k.path, registry.QUERY_VALUE)
		if err != nil {
			continue
		}
		value, _, err := key.GetStringValue("Path")
		key.Close()
		if err != nil {
			continue
		}
		if expanded, err := registry.ExpandString(value); err == nil {
			value = expanded
		}
		dirs = append(dirs, strings.Split(value, ";")...)
	}
	prependPath(append([]string{filepath.Join(tools, "bin"), userBin()}, dirs...)...)
}
