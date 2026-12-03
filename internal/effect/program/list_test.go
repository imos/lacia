package program

import (
	"path"
	"testing"
)

// The list is what lacia may start, so a change to it shows here.
func TestList(t *testing.T) {
	system := map[string]Program{
		"/usr/bin/caffeinate":   Caffeinate(),
		"/bin/launchctl":        Launchctl(),
		"/usr/bin/xcode-select": XcodeSelect(),
		"/usr/bin/open":         Open(),
		"/usr/bin/curl":         Curl(),
		"/bin/sh":               Sh(),
		"/usr/bin/python3":      Python3(),
	}
	for want, p := range system {
		// These are paths of Unix, absolute there, on Windows too.
		if p.Name() != want || !path.IsAbs(p.Name()) {
			t.Errorf("system tool %q, want the absolute path %q", p.Name(), want)
		}
	}
	for want, p := range map[string]Program{"git": Git(), "go": Go(), "xdg-open": XdgOpen(), "notify-send": NotifySend(), "systemctl": Systemctl(), "systemd-inhibit": SystemdInhibit(), "gh": Gh(), "winget": Winget()} {
		if p.Name() != want {
			t.Errorf("%q, want %s from PATH", p.Name(), want)
		}
	}
	for _, configured := range []func(string) Program{Kubectl, KubeLogin, NotifierApproval, Codex, ClaudeCode, AuthCheck, Lacia} {
		if got := configured("/opt/bin/tool").Name(); got != "/opt/bin/tool" {
			t.Errorf("configured program = %q, want the path given", got)
		}
	}
}
