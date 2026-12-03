package program

import (
	"os"
	"path/filepath"
)

// This file lists every program lacia may start. A Program can only be made
// here, and no other package imports os/exec (internal/effect/boundary_test.go).

// System tools are started by absolute path, so PATH cannot replace them.
func Caffeinate() Program  { return Program{"/usr/bin/caffeinate"} }
func Launchctl() Program   { return Program{"/bin/launchctl"} }
func XcodeSelect() Program { return Program{"/usr/bin/xcode-select"} }
func Open() Program        { return Program{"/usr/bin/open"} }
func Curl() Program        { return Program{"/usr/bin/curl"} }
func Sh() Program          { return Program{"/bin/sh"} }
func Python3() Program     { return Program{"/usr/bin/python3"} }
func Ssh() Program         { return Program{"/usr/bin/ssh"} }

// Git is found in PATH, as it always has been: owners install newer versions.
func Git() Program { return Program{"git"} }

// XdgOpen hands a page to the browser a Linux desktop has chosen. It is
// found in PATH, as the desktop installs it.
func XdgOpen() Program { return Program{"xdg-open"} }

// NotifySend shows a notification on a Linux desktop. It is found in PATH,
// as the desktop installs it.
func NotifySend() Program { return Program{"notify-send"} }

// Systemctl manages the systemd units of the user on Linux. It is found in
// PATH: distributions put it in different places.
func Systemctl() Program { return Program{"systemctl"} }

// Go builds lacia from a clone, found in PATH where the owner installed it.
func Go() Program { return Program{"go"} }

// SystemdInhibit holds off sleep on Linux while lacia works. It is found in
// PATH, as Systemctl is.
func SystemdInhibit() Program { return Program{"systemd-inhibit"} }

// Gh is GitHub's command, found in PATH where the owner has installed it,
// or where lacia setup has put it, which it adds to PATH.
func Gh() Program { return Program{"gh"} }

// Winget is the package manager of Windows, which lacia setup asks to
// install Git for Windows. It is found in PATH, under the WindowsApps of
// the user.
func Winget() Program { return Program{"winget"} }

// The owner chooses where these are installed. The path comes from a flag
// or a setting outside the records, or is the bare name to find in PATH.
func Kubectl(path string) Program    { return Program{path} }
func KubeLogin(path string) Program  { return Program{path} }
func Codex(path string) Program      { return Program{path} }
func ClaudeCode(path string) Program { return Program{path} }

// AuthCheck is the command the owner configures to run before scheduled
// work, to see whether a login has expired.
func AuthCheck(path string) Program { return Program{path} }

// Routine runs the executable bound to an exact routine ID in machine configuration.
func Routine(path string) Program { return Program{path} }

// Lacia is this binary, or the replacement a deployment has put in its place.
func Lacia(path string) Program { return Program{path} }

// NotifierApproval opens the local confirmation UI in the notifier that
// started the device worker.
func NotifierApproval(path string) Program { return Program{path} }

// Shell is the owner's login shell, opened in the records by lacia shell.
func Shell() Program {
	if shell := os.Getenv("SHELL"); filepath.IsAbs(shell) {
		return Program{shell}
	}
	return Program{"/bin/sh"}
}
