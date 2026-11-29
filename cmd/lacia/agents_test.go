package main

import (
	"bufio"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// agentsCase is a machine with some agents installed and the settings it
// was given, and what it runs the conversations and the night on.
type agentsCase struct {
	installed       string // "claude codex", "claude", "codex" or ""
	machine, record string // the lines of each settings file
	talk, night     string // "" for none
}

func checkAgentsCases(t *testing.T, cases []agentsCase) {
	t.Helper()
	for _, c := range cases {
		dir, root := homeEnv(t)
		bin := filepath.Join(dir, "bin")
		for _, kind := range strings.Fields(c.installed) {
			os.Chmod(writeFile(t, filepath.Join(bin, kind), "#!/bin/sh\n"), 0o755)
		}
		t.Setenv("PATH", bin)
		writeFile(t, filepath.Join(dir, ".lacia", "config", "lacia.conf"), "root = "+root+"\n"+c.machine)
		writeFile(t, filepath.Join(root, ".lacia", "serve.conf"), c.record)
		config, err := loadServeConfig(nil)
		if err != nil {
			t.Fatalf("%+v: %v", c, err)
		}
		night, _, err := nightAgentOf(config).find()
		if talk := conversationKind(config); talk != c.talk || night != c.night || (err == nil) != (c.night != "") {
			t.Errorf("%+v: the conversations run on %q and the night on %q (%v)", c, talk, night, err)
		}
		if summary := agentsSummary(config); !strings.Contains(summary, "agents") {
			t.Errorf("%+v: %s", c, summary)
		}
	}
}

// Each choice of lacia setup, on a machine with both agents or one, and
// the lines written by hand that win over it. A machine without the
// setting runs as its codex, claude and self-agent lines say.
func TestAgentsChoice(t *testing.T) {
	checkAgentsCases(t, []agentsCase{
		{installed: "claude codex", machine: "agents = recommended\n", talk: "codex", night: "claude"},
		{installed: "claude", machine: "agents = recommended\n", talk: "claude", night: "claude"},
		{installed: "codex", machine: "agents = recommended\n", talk: "codex", night: "codex"},
		{installed: "", machine: "agents = recommended\n"},
		{installed: "claude codex", machine: "agents = claude\n", talk: "claude", night: "claude"},
		{installed: "claude codex", machine: "agents = codex\n", talk: "codex", night: "codex"},
		// One chosen alone holds where it is missing, and lacia doctor tells.
		{installed: "codex", machine: "agents = claude\n", talk: "claude"},
		// The lines written by hand win.
		{installed: "claude codex", machine: "agents = recommended\nclaude = claude\n", talk: "claude", night: "claude"},
		{installed: "claude codex", machine: "agents = recommended\n", record: "self-agent = codex\n", talk: "codex", night: "codex"},
		// As the template and the servers so far are set up.
		{installed: "claude codex", machine: "codex = codex\n", talk: "codex", night: "claude"},
		{installed: "claude codex", machine: "claude = claude\n", talk: "claude", night: "claude"},
		{installed: "claude codex", machine: "codex = codex\n", record: "self-agent = codex\n", talk: "codex", night: "codex"},
	})
	dir, root := homeEnv(t)
	writeFile(t, filepath.Join(dir, ".lacia", "config", "lacia.conf"), "root = "+root+"\nagents = gpt\n")
	if _, err := loadServeConfig(nil); err == nil || !strings.Contains(err.Error(), "agents") {
		t.Errorf("agents = gpt: %v", err)
	}
}

// A version that changes the recommendation changes what an owner who
// chose it runs on, and not what an owner who chose one agent runs on.
func TestRecommendationFollowsVersion(t *testing.T) {
	saved := recommendedAgents
	defer func() { recommendedAgents = saved }()
	recommendedAgents.conversation, recommendedAgents.night = []string{"claude", "codex"}, []string{"codex", "claude"}
	checkAgentsCases(t, []agentsCase{
		{installed: "claude codex", machine: "agents = recommended\n", talk: "claude", night: "codex"},
		{installed: "codex", machine: "agents = recommended\n", talk: "codex", night: "codex"},
		{installed: "claude codex", machine: "agents = claude\n", talk: "claude", night: "claude"},
		{installed: "claude codex", machine: "agents = codex\n", talk: "codex", night: "codex"},
		{installed: "claude codex", machine: "codex = codex\n", talk: "codex", night: "claude"},
	})
}

// lacia setup asks only where both agents are installed, and keeps asking
// until it understands.
func TestChooseAgents(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("PATH", dir)
	ask := func(input string) (string, string) {
		var out strings.Builder
		a := &asker{in: bufio.NewReader(strings.NewReader(input)), out: &out}
		agents, err := chooseAgents(a, "")
		if err != nil {
			t.Fatal(err)
		}
		return agents, out.String()
	}
	if agents, out := ask(""); agents != agentsRecommended || out != "" {
		t.Errorf("with none: %q %q", agents, out)
	}
	// With one, that one alone, so that installing the other later sends
	// nothing to another company.
	os.Chmod(writeFile(t, filepath.Join(dir, "claude"), "#!/bin/sh\n"), 0o755)
	if agents, out := ask("3\n"); agents != "claude" || out != "" {
		t.Errorf("with Claude Code alone: %q %q", agents, out)
	}
	os.Chmod(writeFile(t, filepath.Join(dir, "codex"), "#!/bin/sh\n"), 0o755)
	for input, want := range map[string]string{"\n": agentsRecommended, "2\n": "claude", "4\n3\n": "codex", "codex\n": "codex"} {
		agents, out := ask(input)
		if agents != want || !strings.Contains(out, "両方を使う（おすすめ）") || strings.Count(out, "番号で答えて") != strings.Count(input, "\n")-1 {
			t.Errorf("%q: %q\n%s", input, agents, out)
		}
	}
}
