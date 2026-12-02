package main

import (
	"fmt"

	"github.com/imos/lacia-system/internal/caller"
	"github.com/imos/lacia-system/internal/effect/program"
)

// agentsRecommended is the value of the agents setting for an owner who
// left the choice to Lacia (docs/design/install.md#会話の道具を選ぶ).
const agentsRecommended = "recommended"

// recommendedAgents is what an owner who chose "recommended" runs on in
// this version, each in order of preference: the first one installed is
// used. The settings keep the choice, not the agents, so a new version
// that changes this changes what those owners run on; an owner who chose
// one agent keeps it.
var recommendedAgents = struct{ conversation, night []string }{
	conversation: []string{caller.Codex, caller.Claude},
	night:        []string{caller.Claude, caller.Codex},
}

// agentOrder is what the agents setting runs a part on, in order, given
// the recommended order of that part. It is nil when the setting leaves
// the part to the other settings.
func agentOrder(agents string, recommended []string) []string {
	switch agents {
	case agentsRecommended:
		return recommended
	case caller.Claude, caller.Codex:
		return []string{agents}
	}
	return nil
}

func checkAgents(agents string) error {
	switch agents {
	case "", agentsRecommended, caller.Claude, caller.Codex:
		return nil
	}
	return fmt.Errorf("agentsにはrecommended、claude、codexのどれかを書いてください（いまの値: %s）", agents)
}

// installed reports whether the agent of the kind is on PATH.
func installed(kind string) bool {
	agent := program.Codex(kind)
	if kind == caller.Claude {
		agent = program.ClaudeCode(kind)
	}
	_, err := agent.Find()
	return err == nil
}

// conversationAgent is the agent the agents setting runs the
// conversations on: the first installed one, or one chosen alone even if
// it is not installed, so that lacia doctor tells it is missing. It is ""
// when the setting leaves them to the other settings or finds none.
func conversationAgent(agents string) string {
	order := agentOrder(agents, recommendedAgents.conversation)
	for _, kind := range order {
		if len(order) == 1 || installed(kind) {
			return kind
		}
	}
	return ""
}

// applyAgents sets the conversation the agents setting chooses, when
// neither codex nor claude is set anywhere: a line of either wins.
func (c *serveConfig) applyAgents() error {
	agents := *c.str("agents")
	if err := checkAgents(agents); err != nil {
		return err
	}
	if c.origin[caller.Codex] != "" || c.origin[caller.Claude] != "" {
		return nil
	}
	if kind := conversationAgent(agents); kind != "" {
		*c.str(kind) = kind
		c.origin[kind] = "agents = " + agents + "から"
	}
	return nil
}

// conversationKind is the conversation a request goes to when it names
// none, as the routing of lacia serve decides it.
func conversationKind(c *serveConfig) string {
	switch {
	case *c.str("default-kind") != "":
		return *c.str("default-kind")
	case *c.str("codex") != "":
		return caller.Codex
	case *c.str("claude") != "":
		return caller.Claude
	}
	return ""
}

var agentTitle = map[string]string{caller.Claude: "Claude Code", caller.Codex: "Codex"}

// agentsSummary tells what the agents setting chose, and what the
// conversations and the night run on with it, for lacia config and lacia
// doctor.
func agentsSummary(c *serveConfig) string {
	agents, talk := *c.str("agents"), agentTitle[conversationKind(c)]
	if talk == "" {
		talk = "なし（CodexもClaude Codeも見つかりません）"
	}
	night := "動きません"
	if nightOff(c) == "" {
		if kind, _, err := nightAgentOf(c).find(); err == nil {
			night = agentTitle[kind]
		}
	}
	chosen := "agentsの設定はなく、codex、claude、self-agentの設定のとおりに動かします。"
	switch agents {
	case agentsRecommended:
		chosen = fmt.Sprintf("おすすめ（agents = recommended）です。このバージョンのおすすめは、会話を%s、夜の処理を%sで動かし、入っていないほうの分を、入っているほうで動かすことです。", agentTitle[recommendedAgents.conversation[0]], agentTitle[recommendedAgents.night[0]])
	case caller.Claude, caller.Codex:
		chosen = fmt.Sprintf("%[1]sに決めています（agents = %[2]s）。会話も夜の処理も、%[1]sで動かします。", agentTitle[agents], agents)
	}
	return fmt.Sprintf("%sいまは、会話を%sで受け、夜の処理を%sで動かします。codex、claude、self-agentをはっきり書いた項目があれば、そちらを優先します。", chosen, talk, night)
}
