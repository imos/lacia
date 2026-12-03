package login

import (
	"fmt"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/imos/lacia-system/internal/agentcli"
	"github.com/imos/lacia-system/internal/home"
)

// The kinds of billing a profile is written with. A profile without one is
// treated as flat, which is how the logins of the older list were used.
const (
	Flat    = "flat"
	Metered = "metered"
)

// ProfileEntry is one profile as the owner writes it in logins.json: an
// agent of one kind, started with one login, and how its model is chosen.
// The name says the kind: "claude-enterprise", "codex-personal".
type ProfileEntry struct {
	Label   string   `json:"label,omitempty"`
	Command []string `json:"command"`
	// ConfigDir is where this login keeps its settings and credentials:
	// CLAUDE_CONFIG_DIR for Claude Code, CODEX_HOME for Codex. Empty
	// leaves the agent's own default.
	ConfigDir  string `json:"config_dir,omitempty"`
	Billing    string `json:"billing,omitempty"`
	Model      string `json:"model,omitempty"`
	Effort     string `json:"effort,omitempty"`
	Unattended bool   `json:"unattended,omitempty"`
	// Account is "work" or "personal": what a question to the profile may
	// carry, and how much of an answer comes back.
	Account string `json:"account,omitempty"`
	// Can names what the login can read, such as "slack"; the owner
	// chooses the words. Auto are those of them a profile paid for by use
	// may be asked about without asking the owner first.
	Can  []string `json:"can,omitempty"`
	Auto []string `json:"auto,omitempty"`
	// Fallback are tried, in order, when the profile is not logged in or
	// a question to it fails.
	Fallback []string `json:"fallback,omitempty"`
	// ConsultTools are the tools a question to Claude Code may use without
	// asking, such as the read-only tools of a connector.
	ConsultTools []string `json:"consult_tools,omitempty"`
}

// Profile is a profile ready to start: one written in "profiles", one made
// from a login of the older list ("work" with a codex command is
// "codex-work"), or the agent as it is installed.
type Profile struct {
	ProfileEntry
	Name, Kind string
	// Login is the name in "logins" the profile was made from.
	Login string
	// Installed is the agent as installed, when nothing is configured.
	Installed bool
}

var profileName = regexp.MustCompile(`^(codex|claude)-[a-z0-9][a-z0-9_-]{0,31}$`)

// validateProfiles checks what lacia start reads before anything starts:
// names, kinds, billing, efforts, and that a name means one profile.
func (l *List) validateProfiles(path string) error {
	for name, entry := range l.Profiles {
		kind, rest, _ := strings.Cut(name, "-")
		if !profileName.MatchString(name) || reserved[rest] {
			return fmt.Errorf("%s: プロファイルの名前「%s」は使えません。codex-かclaude-で始め、英小文字、数字、-、_で書いてください。codex-login、codex-stop、codex-probeのように、laciaのコマンドと重なる名前は避けてください", path, name)
		}
		if len(entry.Command) == 0 {
			return fmt.Errorf("%s: プロファイル「%s」に、起動するコマンド（command）を書いてください", path, name)
		}
		if entry.Billing != "" && entry.Billing != Flat && entry.Billing != Metered {
			return fmt.Errorf("%s: プロファイル「%s」のbillingは、flat（定額）かmetered（従量課金）で書いてください", path, name)
		}
		if _, err := ParseAgentModel(kind, entry.Model); err != nil {
			return fmt.Errorf("%s: プロファイル「%s」のmodel: %w", path, name, err)
		}
		effort, err := ParseAgentEffort(kind, entry.Effort)
		if err != nil {
			return fmt.Errorf("%s: プロファイル「%s」のeffort: %w", path, name, err)
		}
		if effort.Parent != "" && !KnownEffort(kind, effort.Parent) {
			return fmt.Errorf("%s: プロファイル「%s」のeffort「%s」は使えません（使えるもの: %s）", path, name, entry.Effort, strings.Join(efforts(kind), "、"))
		}
		if err := l.validateUse(name, entry); err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
	}
	for kind, name := range l.DefaultProfile {
		if !agentcli.Kind(kind).Known() {
			return fmt.Errorf("%s: default_profileの種類は、codexかclaudeで書いてください", path)
		}
		if _, err := l.Profile(kind, name); err != nil {
			return fmt.Errorf("%s: default_profile: %w", path, err)
		}
	}
	for series, version := range l.Versions {
		if !seriesName.MatchString(series) || !versionNumber.MatchString(version) {
			return fmt.Errorf("%s: versionsには、「\"fable\": \"5.1\"」のように、シリーズの名前とバージョンを書いてください", path)
		}
	}
	return nil
}

func (e Entry) command(kind string) []string {
	if kind == "claude" {
		return e.Claude
	}
	return e.Codex
}

// all is every profile of a kind, keyed by name: one for each login of
// the older list that can start it, and those written in "profiles". A
// profile of the same name as such a login takes its place and keeps its
// login's name, so that the list can stay readable by an older lacia while
// a newer one reads the billing and the model.
func (l *List) all(kind string) map[string]Profile {
	out := map[string]Profile{}
	for name, entry := range l.Logins {
		if command := entry.command(kind); len(command) > 0 {
			p := Profile{Name: kind + "-" + name, Kind: kind, Login: name, ProfileEntry: ProfileEntry{Label: entry.Label, Command: command, Unattended: entry.Unattended}}
			if kind == "codex" {
				p.ConfigDir = entry.CodexHome
			}
			out[p.Name] = p
		}
	}
	for name, entry := range l.Profiles {
		if strings.HasPrefix(name, kind+"-") {
			out[name] = Profile{ProfileEntry: entry, Name: name, Kind: kind, Login: out[name].Login}
		}
	}
	return out
}

// Profile finds the profile to start an agent of a kind with. The name may
// be the whole name ("claude-enterprise") or what follows the kind
// ("enterprise", as --login and the older list write it). Without a name,
// it is the default: default_profile, then the default login, then the
// agent as installed.
func (l *List) Profile(kind, name string) (Profile, error) {
	all := l.all(kind)
	if name == "" {
		if name = l.DefaultProfile[kind]; name == "" {
			if _, ok := all[kind+"-"+l.Default]; l.Default != "" && ok {
				name = kind + "-" + l.Default
			}
		}
		if name == "" {
			return Profile{Name: kind, Kind: kind, Installed: true, ProfileEntry: ProfileEntry{Command: []string{kind}}}, nil
		}
	}
	for _, candidate := range []string{name, kind + "-" + name} {
		if p, ok := all[candidate]; ok {
			return p, nil
		}
	}
	var names []string
	for name := range all {
		names = append(names, name)
	}
	sort.Strings(names)
	if len(names) == 0 {
		names = []string{"なし"}
	}
	return Profile{}, fmt.Errorf("プロファイル「%s」は、定義されていません（%sのプロファイル: %s）", name, kind, strings.Join(names, "、"))
}

// ProfilesOf lists the profiles of a kind, the default one first.
func (l *List) ProfilesOf(kind string) []Profile {
	all := l.all(kind)
	first := ""
	if p, err := l.Profile(kind, ""); err == nil && !p.Installed {
		first = p.Name
	}
	var out []Profile
	for _, p := range all {
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool {
		if (out[i].Name == first) != (out[j].Name == first) {
			return out[i].Name == first
		}
		return out[i].Name < out[j].Name
	})
	return out
}

// Metered reports whether using the profile is paid for by use.
func (p Profile) Metered() bool { return p.Billing == Metered }

// Title is how the profile is named to people.
func (p Profile) Title() string {
	if p.Label != "" {
		return p.Label
	}
	return p.Name
}

// LoginName is the name a conversation records as its login (LACIA_LOGIN):
// the login of the older list it was made from, so that records stay the
// same, or the profile's own name.
func (p Profile) LoginName() string {
	if p.Installed {
		return ""
	}
	if p.Login != "" {
		return p.Login
	}
	return p.Name
}

// Home is the profile's settings directory with "~/" expanded, or "" when
// the agent keeps its default.
func (p Profile) Home(getenv func(string) string) string {
	dir := p.ConfigDir
	if rest, ok := strings.CutPrefix(dir, "~/"); ok {
		if user := home.User(getenv); user != "" {
			dir = filepath.Join(user, rest)
		}
	}
	return dir
}

// Env is what the agent is started with so that it uses the profile's
// login. Claude Code given its default directory as CLAUDE_CONFIG_DIR keeps
// a second settings file there (~/.claude/.claude.json), so the default is
// left unsaid.
func (p Profile) Env(getenv func(string) string) []string {
	dir := p.Home(getenv)
	if dir == "" {
		return nil
	}
	if p.Kind == "claude" {
		if user := home.User(getenv); user != "" && filepath.Clean(dir) == filepath.Join(user, ".claude") {
			return nil
		}
		return []string{"CLAUDE_CONFIG_DIR=" + dir}
	}
	return []string{"CODEX_HOME=" + dir}
}
