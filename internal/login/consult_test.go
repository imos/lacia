package login

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func names(profiles []Profile) string {
	var out []string
	for _, p := range profiles {
		out = append(out, p.Name)
	}
	return strings.Join(out, " ")
}

func TestConsultChoosesFlatThenAllowedMetered(t *testing.T) {
	path := filepath.Join(t.TempDir(), "logins.json")
	for _, text := range []string{
		`{"profiles":{"codex-a":{"command":["codex"],"account":"family"}}}`,
		`{"profiles":{"codex-a":{"command":["codex"],"can":["Slack"]}}}`,
		`{"profiles":{"codex-a":{"command":["codex"],"auto":["slack"]}}}`,
		`{"profiles":{"codex-a":{"command":["codex"],"fallback":["codex-b"]}}}`,
		`{"profiles":{"codex-a":{"command":["codex"],"fallback":["codex-a"]}}}`,
	} {
		os.WriteFile(path, []byte(text), 0o600)
		if _, err := LoadList(path); err == nil {
			t.Errorf("%s was accepted", text)
		}
	}
	os.WriteFile(path, []byte(`{
		"logins":{"work":{"codex":["codex-work"]}},
		"default_profile":{"codex":"codex-work"},
		"profiles":{
			"claude-enterprise":{"command":["claude"],"billing":"metered","can":["slack","plugins"],"auto":["slack"]},
			"claude-flat":{"command":["claude"],"billing":"flat","fallback":["claude-enterprise"]},
			"codex-metered":{"command":["codex-m"],"billing":"metered","can":["slack","work-mail"]},
			"codex-team":{"command":["codex-t"],"can":["slack"],"fallback":["codex-metered","claude-enterprise","codex-work"]},
			"codex-personal":{"command":["codex-p"],"account":"personal","can":["personal-mail"]}}}`), 0o600)
	list, err := LoadList(path)
	if err != nil {
		t.Fatal(err)
	}
	try, held := list.Consult("slack")
	if names(try) != "codex-team claude-enterprise" || names(held) != "codex-metered" {
		t.Errorf("slack: try %q, held %q", names(try), names(held))
	}
	if try, held := list.Consult("work-mail"); len(try) != 0 || names(held) != "codex-metered" {
		t.Errorf("work-mail: try %q, held %q", names(try), names(held))
	}
	if try, _ := list.Consult("personal-mail"); names(try) != "codex-personal" {
		t.Errorf("personal-mail: %q", names(try))
	}
	flat, _ := list.Find("claude-flat")
	team, _ := list.Find("codex-team")
	if names(list.Fallbacks(flat)) != "claude-enterprise" || names(list.Fallbacks(team)) != "codex-metered codex-work" {
		t.Errorf("fallbacks: %q %q", names(list.Fallbacks(flat)), names(list.Fallbacks(team)))
	}
	if _, err := list.Find("enterprise"); err == nil {
		t.Error("a part of a name was found")
	}
}
