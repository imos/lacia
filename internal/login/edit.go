package login

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
)

// NewProfile is a profile the owner adds from the web: its kind and its
// name, which is all the page asks. The rest is decided here or left for
// the owner to write in logins.json later.
type NewProfile struct {
	Kind, Name string // "codex", "codex-team"
}

// meteredWords are the words of a profile's name that tell it is paid for
// by use. The page does not ask for the billing, so it is guessed from the
// name: a word of the name after the kind (split at - and _) that is one of
// these makes the profile metered, and any other name makes it flat, as the
// logins of a subscription are named (codex-work, claude-flat), and as a
// profile written without billing is treated. claude-enterprise and
// codex-api are metered; codex-team and claude-personal are flat.
var meteredWords = map[string]bool{"api": true, "apikey": true, "key": true, "enterprise": true,
	"metered": true, "payg": true, "usage": true, "bedrock": true, "vertex": true}

// GuessBilling is the billing of a profile named so, guessed from its name
// as meteredWords says.
func GuessBilling(name string) string {
	_, rest, _ := strings.Cut(name, "-")
	for _, word := range strings.FieldsFunc(rest, func(c rune) bool { return c == '-' || c == '_' }) {
		if meteredWords[word] {
			return Metered
		}
	}
	return Flat
}

// Entry is what is written: the agent as found on PATH, a directory of its
// own under the home named after the profile for its login, and the billing
// guessed from the name.
func (n NewProfile) Entry() ProfileEntry {
	return ProfileEntry{Command: []string{n.Kind}, ConfigDir: "~/." + n.Name, Billing: GuessBilling(n.Name)}
}

// AddProfile returns the list with the profile added. What the file holds
// besides is kept as it is written, and the result is checked as lacia
// reads it, so a list that would not start is not written.
func AddProfile(path string, data []byte, n NewProfile) ([]byte, error) {
	if n.Name == n.Kind {
		title := map[string]string{"codex": "Codex", "claude": "Claude Code"}[n.Kind]
		return nil, fmt.Errorf("「%s」は、この端末にもとからある%sのログインの名前です。%s-teamのように、%s-のあとに名前を足してください", n.Name, title, n.Kind, n.Kind)
	}
	if !strings.HasPrefix(n.Name, n.Kind+"-") {
		return nil, fmt.Errorf("IDは、%s-teamのように、%s-で始めてください", n.Kind, n.Kind)
	}
	list, err := parseList(path, orEmpty(data))
	if err != nil {
		return nil, err
	}
	if _, ok := list.Profiles[n.Name]; ok {
		return nil, fmt.Errorf("プロファイル「%s」は、もうあります。別のIDにしてください", n.Name)
	}
	for _, p := range list.ProfilesOf(n.Kind) {
		if p.Name == n.Name {
			return nil, fmt.Errorf("プロファイル「%s」は、もうあります。別のIDにしてください", n.Name)
		}
	}
	for _, kind := range []string{"codex", "claude"} {
		for _, p := range list.ProfilesOf(kind) {
			if p.ConfigDir != "" && p.ConfigDir == n.Entry().ConfigDir {
				return nil, fmt.Errorf("プロファイル「%s」が、同じ置き場所（%s）を使っています。別のIDにしてください", p.Name, p.ConfigDir)
			}
		}
	}
	return editProfiles(path, data, func(profiles map[string]json.RawMessage) error {
		entry, err := json.Marshal(n.Entry())
		profiles[n.Name] = entry
		return err
	})
}

// RemoveProfile returns the list without the profile. A profile another
// part of the list names (the default, a fallback) is refused.
func RemoveProfile(path string, data []byte, name string) ([]byte, error) {
	list, err := parseList(path, orEmpty(data))
	if err != nil {
		return nil, err
	}
	if _, ok := list.Profiles[name]; !ok {
		return nil, fmt.Errorf("プロファイル「%s」は、logins.jsonのprofilesにありません", name)
	}
	for kind, def := range list.DefaultProfile {
		if def == name {
			return nil, fmt.Errorf("プロファイル「%s」は、%sのdefault_profileです。先にdefault_profileを直してください", name, kind)
		}
	}
	for other, entry := range list.Profiles {
		for _, f := range entry.Fallback {
			if f == name && other != name {
				return nil, fmt.Errorf("プロファイル「%s」は、「%s」のfallbackにあります。先にそちらを直してください", name, other)
			}
		}
	}
	return editProfiles(path, data, func(profiles map[string]json.RawMessage) error {
		delete(profiles, name)
		return nil
	})
}

func orEmpty(data []byte) []byte {
	if len(bytes.TrimSpace(data)) == 0 {
		return []byte("{}")
	}
	return data
}

// editProfiles changes "profiles" alone, keeping the other keys of the file
// as they are, and checks the result.
func editProfiles(path string, data []byte, change func(map[string]json.RawMessage) error) ([]byte, error) {
	top := map[string]json.RawMessage{}
	if err := json.Unmarshal(orEmpty(data), &top); err != nil {
		return nil, fmt.Errorf("%sを読めません: %w", path, err)
	}
	profiles := map[string]json.RawMessage{}
	if raw, ok := top["profiles"]; ok {
		if err := json.Unmarshal(raw, &profiles); err != nil {
			return nil, fmt.Errorf("%sのprofilesを読めません: %w", path, err)
		}
	}
	if err := change(profiles); err != nil {
		return nil, err
	}
	raw, err := json.Marshal(profiles)
	if err != nil {
		return nil, err
	}
	top["profiles"] = raw
	out, err := json.MarshalIndent(top, "", "  ")
	if err != nil {
		return nil, err
	}
	out = append(out, '\n')
	if _, err := parseList(path, out); err != nil {
		return nil, err
	}
	return out, nil
}
