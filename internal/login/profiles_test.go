package login

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestProfilesValidationAndOrder(t *testing.T) {
	path := filepath.Join(t.TempDir(), "logins.json")
	for _, text := range []string{
		`{"profiles":{"enterprise":{"command":["claude"]}}}`,
		`{"profiles":{"codex-login":{"command":["codex"]}}}`,
		`{"profiles":{"claude-x":{}}}`,
		`{"profiles":{"claude-x":{"command":["claude"],"billing":"monthly"}}}`,
		`{"profiles":{"claude-x":{"command":["claude"],"effort":"ultra"}}}`,
		`{"profiles":{"claude-x":{"command":["claude"]}},"default_profile":{"claude":"claude-y"}}`,
		`{"profiles":{"claude-x":{"command":["claude"]}},"default_profile":{"codex":"claude-x"}}`,
		`{"versions":{"fable":"latest"}}`,
	} {
		os.WriteFile(path, []byte(text), 0o600)
		if _, err := LoadList(path); err == nil {
			t.Errorf("%s was accepted", text)
		}
	}
	os.WriteFile(path, []byte(`{"default":"work",
		"logins":{"work":{"codex":["codex-work"],"codex_home":"~/.codex-work"},"personal":{"codex":["codex-personal"]}},
		"profiles":{"codex-metered":{"command":["codex-m"],"billing":"metered","effort":"ultra"},
			"claude-flat":{"command":["claude"],"config_dir":"~/.claude"},"claude-enterprise":{"command":["claude"],"config_dir":"~/.claude-enterprise"}},
		"default_profile":{"claude":"claude-flat"}}`), 0o600)
	list, err := LoadList(path)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, p := range list.ProfilesOf("codex") {
		names = append(names, p.Name)
	}
	if got := strings.Join(names, " "); got != "codex-work codex-metered codex-personal" {
		t.Errorf("codex profiles = %q", got)
	}
	getenv := func(key string) string { return map[string]string{"HOME": "/home/u"}[key] }
	flat, _ := list.Profile("claude", "")
	enterprise, _ := list.Profile("claude", "enterprise")
	work, _ := list.Profile("codex", "")
	if flat.Name != "claude-flat" || flat.Env(getenv) != nil || flat.LoginName() != "claude-flat" {
		t.Errorf("flat = %+v %v", flat, flat.Env(getenv))
	}
	if got := enterprise.Env(getenv); !slices.Equal(got, []string{"CLAUDE_CONFIG_DIR=" + filepath.Join("/home/u", ".claude-enterprise")}) {
		t.Errorf("enterprise env = %v", got)
	}
	if work.Name != "codex-work" || work.LoginName() != "work" || !slices.Equal(work.Env(getenv), []string{"CODEX_HOME=" + filepath.Join("/home/u", ".codex-work")}) {
		t.Errorf("work = %+v", work)
	}
	// A profile named after a login takes its place, keeping the login's
	// name for the records.
	os.WriteFile(path, []byte(`{"logins":{"work":{"codex":["codex-work"],"codex_home":"~/.codex-work"}},
		"profiles":{"codex-work":{"command":["codex-new"],"billing":"metered"}}}`), 0o600)
	if list, err := LoadList(path); err != nil {
		t.Fatal(err)
	} else if p, _ := list.Profile("codex", "work"); p.Command[0] != "codex-new" || !p.Metered() || p.LoginName() != "work" || p.ConfigDir != "" {
		t.Errorf("replaced login = %+v", p)
	}
}

func TestPickCodexAndEfforts(t *testing.T) {
	models := []CodexModel{
		{Slug: "gpt-6-sol", Visibility: "list"}, {Slug: "gpt-6.10-sol", Visibility: "list"}, {Slug: "gpt-6.2-sol", Visibility: "list"},
		{Slug: "gpt-7-sol", Visibility: "hide"}, {Slug: "gpt-6.1-terra", Visibility: "list"},
	}
	for _, c := range []struct{ series, pinned, want, note string }{
		{"sol", "", "gpt-6.10-sol", ""},
		{"sol", "6.2", "gpt-6.2-sol", ""},
		{"sol", "7", "gpt-6.10-sol", "gpt-7-solは、このプロファイルでは使えない"},
		{"terra", "", "gpt-6.1-terra", ""},
	} {
		got, note, err := PickCodex(c.series, c.pinned, models)
		if err != nil || got.Slug != c.want || !strings.Contains(note, c.note) {
			t.Errorf("%s %s: %v %q %v", c.series, c.pinned, got, note, err)
		}
	}
	if _, _, err := PickCodex("luna", "", models); err == nil {
		t.Error("a missing series was chosen")
	}
	if got, note := ClampEffort("codex", "ultra", []string{"low", "medium", "xhigh"}); got != "xhigh" || note == "" {
		t.Errorf("clamp = %s %q", got, note)
	}
	if got, note := ClampEffort("codex", "medium", nil); got != "medium" || note != "" {
		t.Errorf("unknown levels = %s %q", got, note)
	}
	if ClaudeModel("fable", map[string]string{"fable": "5.1"}) != "claude-fable-5-1" || ClaudeModel("opus", nil) != "opus" {
		t.Error("claude model")
	}
}
