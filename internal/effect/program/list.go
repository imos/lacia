package program

import (
	"os"
	"path/filepath"
)

// This file lists every program lacia may start. A Program can only be made
// here, and no other package imports os/exec (internal/effect/boundary_test.go).

// System tools are started by absolute path, so PATH cannot replace them.
func Caffeinate() Program  { return Program{name: "/usr/bin/caffeinate"} }
func Launchctl() Program   { return Program{name: "/bin/launchctl"} }
func XcodeSelect() Program { return Program{name: "/usr/bin/xcode-select"} }
func Open() Program        { return Program{name: "/usr/bin/open"} }
func Curl() Program        { return Program{name: "/usr/bin/curl"} }
func Sh() Program          { return Program{name: "/bin/sh"} }
func Python3() Program     { return Program{name: "/usr/bin/python3"} }
func Ssh() Program         { return Program{name: "/usr/bin/ssh"} }

// Git is found in PATH, as it always has been: owners install newer versions.
func Git() Program { return Program{name: "git"} }

// XdgOpen hands a page to the browser a Linux desktop has chosen. It is
// found in PATH, as the desktop installs it.
func XdgOpen() Program { return Program{name: "xdg-open"} }

// NotifySend shows a notification on a Linux desktop. It is found in PATH,
// as the desktop installs it.
func NotifySend() Program { return Program{name: "notify-send"} }

// Systemctl manages the systemd units of the user on Linux. It is found in
// PATH: distributions put it in different places.
func Systemctl() Program { return Program{name: "systemctl"} }

// Go builds lacia from a clone, found in PATH where the owner installed it.
func Go() Program { return Program{name: "go"} }

// SystemdInhibit holds off sleep on Linux while lacia works. It is found in
// PATH, as Systemctl is.
func SystemdInhibit() Program { return Program{name: "systemd-inhibit"} }

// Gh is GitHub's command, found in PATH where the owner has installed it,
// or where lacia setup has put it, which it adds to PATH.
func Gh() Program { return Program{name: "gh"} }

// Winget is the package manager of Windows, which lacia setup asks to
// install Git for Windows. It is found in PATH, under the WindowsApps of
// the user.
func Winget() Program { return Program{name: "winget"} }

// The owner chooses where these are installed. The path comes from a flag
// or a setting outside the records, or is the bare name to find in PATH.
func Kubectl(path string) Program    { return Program{name: path} }
func KubeLogin(path string) Program  { return Program{name: path} }
func Codex(path string) Program      { return Program{name: path} }
func ClaudeCode(path string) Program { return Program{name: path} }

// CodexConversation and ClaudeCodeConversation start a conversation, which
// may use much memory. With LACIA_AGENTS_SOCKET set, lacia agents starts it
// in its own place (agents_unix.go); otherwise they are Codex and ClaudeCode.
func CodexConversation(path string) Program      { return Program{name: path, conversation: true} }
func ClaudeCodeConversation(path string) Program { return Program{name: path, conversation: true} }

// AuthCheck is the command the owner configures to run before scheduled
// work, to see whether a login has expired.
func AuthCheck(path string) Program { return Program{name: path} }

// Routine runs the executable bound to an exact routine ID in machine configuration.
func Routine(path string) Program { return Program{name: path} }

// Lacia is this binary, or the replacement a deployment has put in its place.
func Lacia(path string) Program { return Program{name: path} }

// NotifierApproval opens the local confirmation UI in the notifier that
// started the device worker.
func NotifierApproval(path string) Program { return Program{name: path} }

// Shell is the owner's login shell, opened in the records by lacia shell.
func Shell() Program {
	if shell := os.Getenv("SHELL"); filepath.IsAbs(shell) {
		return Program{name: shell}
	}
	return Program{name: "/bin/sh"}
}
