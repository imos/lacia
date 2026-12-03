package login

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
)

// AgentSetting keeps the parent choice apart from an optional subagent default.
type AgentSetting struct {
	Parent string
	Child  string
	// ParentLiteral preserves a model ID that must not be expanded as a series.
	ParentLiteral bool
}

func (s AgentSetting) Overlay(override AgentSetting) AgentSetting {
	if override.Parent != "" {
		s.Parent = override.Parent
		s.ParentLiteral = override.ParentLiteral
	}
	if override.Child != "" {
		s.Child = override.Child
	}
	return s
}

func ParseAgentEffort(kind, value string) (AgentSetting, error) {
	parent, child, paired := strings.Cut(value, "/")
	if !paired {
		return AgentSetting{Parent: parent}, nil
	}
	parent, child = strings.TrimSpace(parent), strings.TrimSpace(child)
	if parent == "" || child == "" || strings.Contains(child, "/") {
		return AgentSetting{}, fmt.Errorf("エフォートはlow/mediumのように、/の両側に1つずつ書いてください")
	}
	if !KnownEffort(kind, parent) {
		return AgentSetting{}, fmt.Errorf("%sで親のエフォート「%s」は使えません（使える値: %s）", kind, parent, strings.Join(efforts(kind), "、"))
	}
	if !KnownEffort(kind, child) {
		return AgentSetting{}, fmt.Errorf("%sで子のエフォート「%s」は使えません（使える値: %s）", kind, child, strings.Join(efforts(kind), "、"))
	}
	return AgentSetting{Parent: parent, Child: child}, nil
}

func KnownCodexSeries(model string) bool {
	switch model {
	case "astra", "sol", "terra", "luna":
		return true
	}
	return false
}

var (
	codexPairModel  = regexp.MustCompile(`^(astra|sol|terra|luna|gpt-[0-9][a-z0-9.-]*|o[0-9][a-z0-9.-]*)$`)
	claudePairModel = regexp.MustCompile(`^(haiku|sonnet|opus|fable|opusplan|claude-[a-z0-9.-]+)(\[1m\])?$`)
)

// ParseAgentModel reserves the short slash form for recognizable model names.
// Other strings can already be native model IDs containing a provider prefix,
// deployment path or ARN, so they must continue to pass through.
func ParseAgentModel(kind, value string) (AgentSetting, error) {
	if model, escaped := strings.CutPrefix(value, "literal:"); escaped {
		if strings.TrimSpace(model) == "" {
			return AgentSetting{}, fmt.Errorf("literal:のあとにモデルを書いてください")
		}
		return AgentSetting{Parent: model, ParentLiteral: true}, nil
	}
	if pair, explicit := strings.CutPrefix(value, "pair:"); explicit {
		var models []string
		if err := json.Unmarshal([]byte(pair), &models); err != nil || len(models) != 2 ||
			strings.TrimSpace(models[0]) == "" || strings.TrimSpace(models[1]) == "" {
			return AgentSetting{}, fmt.Errorf("モデルはpair:[\"親のモデル\",\"子のモデル\"]の形で、空でない名前を2つ書いてください")
		}
		return AgentSetting{Parent: models[0], Child: models[1], ParentLiteral: kind == "codex" && !KnownCodexSeries(models[0])}, nil
	}
	parent, child, paired := strings.Cut(value, "/")
	if !paired {
		return AgentSetting{Parent: value}, nil
	}
	pattern := codexPairModel
	if kind == "claude" {
		pattern = claudePairModel
	}
	parent, child = strings.TrimSpace(parent), strings.TrimSpace(child)
	if pattern.MatchString(parent) && pattern.MatchString(child) {
		return AgentSetting{Parent: parent, Child: child}, nil
	}
	return AgentSetting{Parent: value}, nil
}
