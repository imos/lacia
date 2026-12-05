package login

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestAddAndRemoveProfileKeepTheRestOfTheList(t *testing.T) {
	data := []byte(`{"versions":{"fable":"5.1"},"default_profile":{"codex":"codex-work"},` +
		`"profiles":{"codex-work":{"command":["codex"],"config_dir":"~/.codex-work","can":["slack"]}},"x_note":"mine"}`)
	added, err := AddProfile("logins.json", data, NewProfile{Kind: "claude", Name: "claude-team"})
	if err != nil {
		t.Fatal(err)
	}
	list, err := parseList("logins.json", added)
	if err != nil {
		t.Fatal(err)
	}
	got := list.Profiles["claude-team"]
	if got.ConfigDir != "~/.claude-team" || got.Command[0] != "claude" || got.Billing != Flat || got.Account != "" ||
		list.Versions["fable"] != "5.1" || list.Profiles["codex-work"].Can[0] != "slack" || !strings.Contains(string(added), `"x_note": "mine"`) {
		t.Fatalf("added list:\n%s", added)
	}
	for _, bad := range []NewProfile{
		{Kind: "claude", Name: "claude-team"},
		{Kind: "codex", Name: "claude-other"},
		{Kind: "codex", Name: "codex-Bad"},
		{Kind: "codex", Name: "codex-login"},
		{Kind: "codex", Name: "codex"},
		{Kind: "codex", Name: "team"},
	} {
		if _, err := AddProfile("logins.json", added, bad); err == nil {
			t.Errorf("added %+v", bad)
		}
	}
	if _, err := RemoveProfile("logins.json", added, "codex-work"); err == nil {
		t.Error("took out the default profile")
	}
	removed, err := RemoveProfile("logins.json", added, "claude-team")
	if err != nil {
		t.Fatal(err)
	}
	var top map[string]json.RawMessage
	if err := json.Unmarshal(removed, &top); err != nil || strings.Contains(string(top["profiles"]), "claude-team") || top["x_note"] == nil {
		t.Fatalf("removed list:\n%s", removed)
	}
	if _, err := AddProfile("logins.json", nil, NewProfile{Kind: "codex", Name: "codex-first"}); err != nil {
		t.Errorf("could not add to an empty list: %v", err)
	}
}

// The billing is guessed from the words of the name after the kind.
func TestGuessBilling(t *testing.T) {
	for name, want := range map[string]string{
		"claude-enterprise": Metered, "codex-api": Metered, "claude-work_api": Metered, "codex-api-key": Metered,
		"codex-team": Flat, "claude-flat": Flat, "codex-personal": Flat, "codex-rapid": Flat, "claude-keyboard": Flat,
	} {
		if got := GuessBilling(name); got != want {
			t.Errorf("GuessBilling(%q) = %q, want %q", name, got, want)
		}
	}
}

// An ID left as the kind, or one taken, is refused with a word on what to do.
func TestAddProfileExplainsATakenID(t *testing.T) {
	data := []byte(`{"logins":{"work":{"codex":["codex"]}}}`)
	for name, want := range map[string]string{"codex": "codex-のあとに名前を足して", "codex-work": "もうあります"} {
		_, err := AddProfile("logins.json", data, NewProfile{Kind: "codex", Name: name})
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("AddProfile(%q) = %v", name, err)
		}
	}
}
