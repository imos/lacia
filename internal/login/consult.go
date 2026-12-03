package login

import (
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"
)

var capabilityName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,31}$`)

// validateUse checks what decides which profile answers a question.
func (l *List) validateUse(name string, entry ProfileEntry) error {
	if entry.Account != "" && entry.Account != "work" && entry.Account != "personal" {
		return fmt.Errorf("プロファイル「%s」のaccountは、work（仕事用）かpersonal（個人用）で書いてください", name)
	}
	for _, need := range slices.Concat(entry.Can, entry.Auto) {
		if !capabilityName.MatchString(need) {
			return fmt.Errorf("プロファイル「%s」のcanとautoには、slackのように、英小文字、数字、-、_で名前を書いてください", name)
		}
	}
	for _, need := range entry.Auto {
		if !slices.Contains(entry.Can, need) {
			return fmt.Errorf("プロファイル「%s」のautoの「%s」が、canにありません", name, need)
		}
	}
	for _, other := range entry.Fallback {
		kind, _, _ := strings.Cut(other, "-")
		if _, ok := l.all(kind)[other]; !ok || other == name {
			return fmt.Errorf("プロファイル「%s」のfallbackの「%s」は、ほかのプロファイルの名前で書いてください", name, other)
		}
	}
	return nil
}

// Allowed reports whether a question needing need may go to the profile
// without asking the owner: it can read it, and it is flat or the owner
// has allowed its use for it.
func (p Profile) Allowed(need string) bool {
	return slices.Contains(p.Can, need) && (!p.Metered() || slices.Contains(p.Auto, need))
}

// Find looks a profile up by its whole name, of either kind.
func (l *List) Find(name string) (Profile, error) {
	kind, _, _ := strings.Cut(name, "-")
	if p, ok := l.all(kind)[name]; ok {
		return p, nil
	}
	return Profile{}, fmt.Errorf("プロファイル「%s」は、定義されていません。codex-workのように、名前の全体を書いてください", name)
}

// Consult lists the profiles to ask, in order, about something needing
// need: the flat ones first, then those paid for by use that the owner
// allowed for it, each followed by its fallbacks that may also answer.
// held are the profiles that could answer but need the owner's consent.
func (l *List) Consult(need string) (try, held []Profile) {
	var able []Profile
	for _, kind := range []string{"codex", "claude"} {
		for _, p := range l.all(kind) {
			if slices.Contains(p.Can, need) {
				able = append(able, p)
			}
		}
	}
	defaults := map[string]bool{}
	for _, name := range l.DefaultProfile {
		defaults[name] = true
	}
	sort.Slice(able, func(i, j int) bool {
		a, b := able[i], able[j]
		if a.Metered() != b.Metered() {
			return !a.Metered()
		}
		if defaults[a.Name] != defaults[b.Name] {
			return defaults[a.Name]
		}
		return a.Name < b.Name
	})
	seen := map[string]bool{}
	add := func(p Profile) {
		if !seen[p.Name] && p.Allowed(need) {
			seen[p.Name] = true
			try = append(try, p)
		}
	}
	for _, p := range able {
		if !p.Allowed(need) {
			held = append(held, p)
			continue
		}
		add(p)
		for _, name := range p.Fallback {
			if other, err := l.Find(name); err == nil {
				add(other)
			}
		}
	}
	return try, held
}

// Fallbacks are the profiles of the same kind to start instead of p, in
// the order p names them.
func (l *List) Fallbacks(p Profile) []Profile {
	var out []Profile
	for _, name := range p.Fallback {
		if other, err := l.Find(name); err == nil && other.Kind == p.Kind {
			out = append(out, other)
		}
	}
	return out
}
