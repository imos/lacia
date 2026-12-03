package agentcli

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestClaudeImplicitAgentBackground(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "sessions"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CLAUDE_CONFIG_DIR", dir)
	const pid = 123
	file := filepath.Join(dir, "sessions", "123.json")
	cli := ClaudeCode{}
	if cli.ImplicitAgentBackground(pid, "same-id") {
		t.Fatal("a process with missing session metadata was treated as interactive")
	}
	for _, tc := range []struct {
		name, version, entrypoint, id, fork, nonInteractive, coordinator string
		want                                                             bool
	}{
		{"current terminal", "2.1.331", "cli", "same-id", "", "", "", true},
		{"first terminal default", "2.1.232", "cli", "same-id", "", "", "", true},
		{"old terminal", "2.1.231", "cli", "same-id", "", "", "", false},
		{"unknown version", "2.1.bad", "cli", "same-id", "", "", "", false},
		{"print mode", "2.1.334", "sdk-cli", "same-id", "", "", "", false},
		{"non-interactive CLI", "2.1.334", "cli", "same-id", "", "yes", "", false},
		{"coordinator CLI", "2.1.334", "cli", "same-id", "", "", "true", false},
		{"fork mode off", "2.1.334", "cli", "same-id", "0", "", "", false},
		{"stale session", "2.1.334", "cli", "other-id", "", "", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("CLAUDE_CODE_FORK_SUBAGENT", tc.fork)
			t.Setenv("CLAUDE_CODE_NON_INTERACTIVE", tc.nonInteractive)
			t.Setenv("CLAUDE_CODE_COORDINATOR_MODE", tc.coordinator)
			info := fmt.Sprintf(`{"kind":"interactive","entrypoint":%q,"version":%q,"sessionId":%q}`, tc.entrypoint, tc.version, tc.id)
			if err := os.WriteFile(file, []byte(info), 0o600); err != nil {
				t.Fatal(err)
			}
			if got := cli.ImplicitAgentBackground(pid, "same-id"); got != tc.want {
				t.Fatalf("implicit background = %t, want %t", got, tc.want)
			}
		})
	}
}
