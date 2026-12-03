package agentcli

import (
	"os"
	"path/filepath"
	"testing"
)

func TestNetworkIsOpenedUnlessTheOwnerDecides(t *testing.T) {
	home := t.TempDir()
	write := func(text string) {
		if err := os.WriteFile(filepath.Join(home, "config.toml"), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	open := []string{"-c", CodexNetworkSetting + "=true"}
	for _, c := range []struct {
		name, config string
		args         []string
		open         bool
	}{
		{"no settings file", "", nil, true},
		{"settings without it", "sandbox_mode = \"workspace-write\"\n# network_access = false\n", []string{"resume", "--last"}, true},
		{"settings saying it", "[sandbox_workspace_write]\nnetwork_access = false\n", nil, false},
		{"a profile saying it", "[profiles.work.sandbox_workspace_write]\nnetwork_access = true\n", nil, false},
		{"--yolo", "", []string{"--yolo"}, false},
		{"Codex's own bypass", "", []string{"--dangerously-bypass-approvals-and-sandbox", "exec"}, false},
		{"no sandbox", "", []string{"-s", "danger-full-access"}, false},
		{"said on the command line", "", []string{"-c", "sandbox_workspace_write.network_access=false"}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			os.Remove(filepath.Join(home, "config.toml"))
			if c.config != "" {
				write(c.config)
			}
			got := CodexNetworkArgs(home, c.args)
			if (len(got) > 0) != c.open || (c.open && (got[0] != open[0] || got[1] != open[1])) {
				t.Errorf("CodexNetworkArgs = %q, want open = %v", got, c.open)
			}
		})
	}
}

func TestCodexHome(t *testing.T) {
	env := map[string]string{"HOME": "/home/a", "CODEX_HOME": "/codex"}
	getenv := func(key string) string { return env[key] }
	if got := CodexHome("/login", getenv); got != "/login" {
		t.Errorf("the login's home = %s", got)
	}
	if got := CodexHome("~/.codex-work", getenv); got != filepath.Join("/home/a", ".codex-work") {
		t.Errorf("the login's home under ~ = %s", got)
	}
	if got := CodexHome("", getenv); got != "/codex" {
		t.Errorf("CODEX_HOME = %s", got)
	}
	delete(env, "CODEX_HOME")
	if got := CodexHome("", getenv); got != filepath.Join("/home/a", ".codex") {
		t.Errorf("default = %s", got)
	}
}
