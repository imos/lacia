package login

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

var (
	seriesName    = regexp.MustCompile(`^[a-z]+$`)
	versionNumber = regexp.MustCompile(`^[0-9]+(\.[0-9]+)*$`)
	codexSlug     = regexp.MustCompile(`^gpt-([0-9]+(?:\.[0-9]+)*)-([a-z]+)$`)
)

// efforts are the levels lacia accepts, from the lowest. Both agents take
// the first five; Codex has more above them.
func efforts(kind string) []string {
	common := []string{"low", "medium", "high", "xhigh", "max"}
	if kind == "codex" {
		return append(common, "ultra")
	}
	return common
}

// KnownEffort reports whether lacia passes the level on. Codex would take
// a misspelt one as it is, so lacia stops before starting it.
func KnownEffort(kind, effort string) bool { return slices.Contains(efforts(kind), effort) }

// Recommended is the model and effort used when neither the start nor the
// profile names one: the strongest series on a flat plan, a cheaper one
// when the use is paid for. It changes with lacia's releases, not in the
// owner's settings.
func Recommended(kind string, metered bool) (model, effort string) {
	switch {
	case kind == "claude" && metered:
		return "sonnet", "medium"
	case kind == "claude":
		return "opus", "medium"
	case metered:
		return "terra", "medium"
	default:
		return "sol", "medium"
	}
}

// IsSeries reports whether a model is named by its series alone ("sol",
// "fable"), not by a version.
func IsSeries(model string) bool { return seriesName.MatchString(model) }

// ClaudeModel is what Claude Code is given. A series stays an alias, which
// Claude Code reads as its newest version, unless versions pins it:
// "fable" with "5.1" is "claude-fable-5-1".
func ClaudeModel(model string, versions map[string]string) string {
	if version := versions[model]; IsSeries(model) && version != "" {
		return "claude-" + model + "-" + strings.ReplaceAll(version, ".", "-")
	}
	return model
}

// CodexModel is one model of a profile's catalog (codex debug models).
type CodexModel struct {
	Slug, Visibility string
	Efforts          []string
}

// ParseCodexModels reads the catalog codex debug models prints.
func ParseCodexModels(data []byte) ([]CodexModel, error) {
	var catalog struct {
		Models []struct {
			Slug       string `json:"slug"`
			Visibility string `json:"visibility"`
			Levels     []struct {
				Effort string `json:"effort"`
			} `json:"supported_reasoning_levels"`
		} `json:"models"`
	}
	if err := json.Unmarshal(data, &catalog); err != nil {
		return nil, fmt.Errorf("Codexのモデルの一覧を読めません: %w", err)
	}
	var out []CodexModel
	for _, m := range catalog.Models {
		model := CodexModel{Slug: m.Slug, Visibility: m.Visibility}
		for _, level := range m.Levels {
			model.Efforts = append(model.Efforts, level.Effort)
		}
		out = append(out, model)
	}
	return out, nil
}

// PickCodex chooses the model of a series a profile can use: the pinned
// version if the profile has it, otherwise the newest of those the catalog
// lists. The order the catalog shows them in differs between logins, so
// the version numbers decide. note says what was changed, if anything.
func PickCodex(series, pinned string, models []CodexModel) (chosen CodexModel, note string, err error) {
	var newest []int
	for _, m := range models {
		match := codexSlug.FindStringSubmatch(m.Slug)
		if m.Visibility != "list" || match == nil || match[2] != series {
			continue
		}
		if match[1] == pinned {
			return m, "", nil
		}
		if version := numbers(match[1]); newest == nil || slices.Compare(version, newest) > 0 {
			chosen, newest = m, version
		}
	}
	if newest == nil {
		return CodexModel{}, "", fmt.Errorf("このプロファイルで使える「%s」のモデルが、Codexのモデルの一覧にありません", series)
	}
	if pinned != "" {
		note = fmt.Sprintf("versionsで決めたgpt-%s-%sは、このプロファイルでは使えないので、使える最新の%sにします", pinned, series, chosen.Slug)
	}
	return chosen, note, nil
}

func numbers(version string) []int {
	var out []int
	for _, part := range strings.Split(version, ".") {
		n, _ := strconv.Atoi(part)
		out = append(out, n)
	}
	return out
}

// ClampEffort keeps the effort when the model takes it. Otherwise it is
// the highest level the model takes below the one asked for: never raised,
// since a higher level costs more.
func ClampEffort(kind, effort string, supported []string) (string, string) {
	if len(supported) == 0 || slices.Contains(supported, effort) {
		return effort, ""
	}
	order := efforts(kind)
	asked := slices.Index(order, effort)
	best := ""
	for _, level := range supported {
		if at := slices.Index(order, level); at >= 0 && at < asked && (best == "" || at > slices.Index(order, best)) {
			best = level
		}
	}
	if best == "" {
		return effort, ""
	}
	return best, fmt.Sprintf("このモデルはエフォート%sを受け付けないので、%sにします", effort, best)
}
