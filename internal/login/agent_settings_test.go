package login

import "testing"

func TestAgentModelSettings(t *testing.T) {
	for _, test := range []struct {
		kind, input string
		want        AgentSetting
	}{
		{"codex", "luna/sol", AgentSetting{Parent: "luna", Child: "sol"}},
		{"codex", "gpt-6-luna/gpt-6.2-sol", AgentSetting{Parent: "gpt-6-luna", Child: "gpt-6.2-sol"}},
		{"claude", "haiku/sonnet", AgentSetting{Parent: "haiku", Child: "sonnet"}},
		{"claude", "claude-haiku-5-5/claude-sonnet-5-5[1m]", AgentSetting{Parent: "claude-haiku-5-5", Child: "claude-sonnet-5-5[1m]"}},
		{"codex", "openai/gpt-6.2-sol", AgentSetting{Parent: "openai/gpt-6.2-sol"}},
		{"claude", "anthropic/claude-sonnet-5-5", AgentSetting{Parent: "anthropic/claude-sonnet-5-5"}},
		{"claude", "arn:aws:bedrock:region:account:inference-profile/provider/model", AgentSetting{Parent: "arn:aws:bedrock:region:account:inference-profile/provider/model"}},
		{"codex", "literal:luna/sol", AgentSetting{Parent: "luna/sol", ParentLiteral: true}},
		{"codex", `pair:["provider/main","provider/worker"]`, AgentSetting{Parent: "provider/main", Child: "provider/worker", ParentLiteral: true}},
	} {
		got, err := ParseAgentModel(test.kind, test.input)
		if err != nil || got != test.want {
			t.Errorf("%s %q = %+v, %v, want %+v", test.kind, test.input, got, err, test.want)
		}
	}
	for _, malformed := range []string{"literal:", `pair:["parent"]`, `pair:["","child"]`, `pair:["parent","child","more"]`} {
		if _, err := ParseAgentModel("codex", malformed); err == nil {
			t.Errorf("accepted %q", malformed)
		}
	}
}

func TestAgentEffortSettings(t *testing.T) {
	fromFile, err := ParseAgentEffort("codex", "low/medium")
	if err != nil {
		t.Fatal(err)
	}
	override, err := ParseAgentEffort("codex", "high")
	if err != nil {
		t.Fatal(err)
	}
	if got := fromFile.Overlay(override); got != (AgentSetting{Parent: "high", Child: "medium"}) {
		t.Fatalf("single override changed the child: %+v", got)
	}
	if got, err := ParseAgentEffort("codex", "high/ultra"); err != nil || got.Child != "ultra" {
		t.Fatalf("Codex ultra: %+v, %v", got, err)
	}
	for _, malformed := range []string{"low/ultra", "/medium", "low/", "low//medium", "low/medum"} {
		if _, err := ParseAgentEffort("claude", malformed); err == nil {
			t.Errorf("accepted %q", malformed)
		}
	}
}
