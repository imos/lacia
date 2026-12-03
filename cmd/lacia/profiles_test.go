package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/imos/lacia-system/internal/login"
)

// fakeCatalog is what a mock Codex prints for codex debug models: two
// versions of sol, one of terra, and a hidden newer sol.
const fakeCatalog = `{"models":[` +
	`{"slug":"gpt-6.1-sol","visibility":"list","supported_reasoning_levels":[{"effort":"low"},{"effort":"medium"},{"effort":"high"}]},` +
	`{"slug":"gpt-6.2-sol","visibility":"list","supported_reasoning_levels":[{"effort":"low"},{"effort":"medium"},{"effort":"high"},{"effort":"xhigh"}]},` +
	`{"slug":"gpt-6.1-terra","visibility":"list","supported_reasoning_levels":[{"effort":"medium"}]},` +
	`{"slug":"gpt-9-sol","visibility":"hide"}]}`

func loadProfiles(t *testing.T, text string) *login.List {
	t.Helper()
	path := filepath.Join(t.TempDir(), "logins.json")
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	list, err := login.LoadList(path)
	if err != nil {
		t.Fatal(err)
	}
	return list
}

func TestChooseModel(t *testing.T) {
	list := loadProfiles(t, `{"versions":{"fable":"5.1","sol":"6.1"},"profiles":{
		"claude-flat":{"command":["claude"],"billing":"flat"},
		"claude-enterprise":{"command":["claude"],"config_dir":"~/.claude-enterprise","billing":"metered","effort":"high"},
		"codex-work":{"command":["codex-work"],"billing":"flat"},
		"codex-metered":{"command":["codex-metered"],"billing":"metered","effort":"max"},
		"codex-new":{"command":["codex-new"],"model":"astra"}}}`)
	catalog := func(login.Profile) ([]login.CodexModel, error) { return login.ParseCodexModels([]byte(fakeCatalog)) }
	broken := func(login.Profile) ([]login.CodexModel, error) { return nil, errors.New("no catalog") }
	for _, c := range []struct {
		profile, model, effort string
		rest                   []string
		want                   string
		notes                  int
	}{
		// The recommendation follows the billing; the start and the profile come first.
		{"claude-flat", "", "", nil, "claude --model opus --effort medium", 0},
		{"claude-enterprise", "", "", nil, "claude --model sonnet --effort high", 0},
		{"claude-flat", "fable", "low", nil, "claude --model claude-fable-5-1 --effort low", 0},
		{"claude-flat", "claude-opus-5-5", "", nil, "claude --model claude-opus-5-5 --effort medium", 0},
		// A pinned version is used where the profile has it.
		{"codex-work", "", "", nil, "codex -m gpt-6.1-sol -c model_reasoning_effort=\"medium\"", 0},
		// Without a pin, the newest listed one; a level the model lacks is lowered.
		{"codex-metered", "", "", nil, "codex -m gpt-6.1-terra -c model_reasoning_effort=\"medium\"", 1},
		{"codex-work", "gpt-6.2-sol", "xhigh", nil, "codex -m gpt-6.2-sol -c model_reasoning_effort=\"xhigh\"", 0},
		// The agent's own arguments are left as they are.
		{"codex-work", "", "", []string{"-m", "gpt-5.5"}, "codex -c model_reasoning_effort=\"medium\"", 0},
		{"claude-flat", "", "", []string{"--effort", "max", "--", "--model"}, "claude --model opus", 0},
	} {
		p, err := list.Profile(strings.SplitN(c.profile, "-", 2)[0], c.profile)
		if err != nil {
			t.Fatal(err)
		}
		choice, err := chooseModel(list, p, c.model, c.effort, c.rest, catalog)
		if got := strings.Join(append([]string{p.Kind}, modelArgs(p.Kind, choice)...), " "); err != nil || got != c.want || len(choice.notes) != c.notes {
			t.Errorf("%s %q %q %v: %q %v %v, want %q", c.profile, c.model, c.effort, c.rest, got, choice.notes, err, c.want)
		}
	}
	p, _ := list.Profile("codex", "codex-new")
	if _, err := chooseModel(list, p, "", "", nil, catalog); err == nil {
		t.Error("a series the catalog lacks was started")
	}
	if _, err := chooseModel(list, p, "sol", "", nil, broken); err == nil || !strings.Contains(err.Error(), "no catalog") {
		t.Errorf("without a catalog: %v", err)
	}
	if choice, err := chooseModel(list, p, "gpt-6.1-sol", "", nil, broken); err != nil || choice.model != "gpt-6.1-sol" {
		t.Errorf("a version needs no catalog: %+v %v", choice, err)
	}
	if _, err := chooseModel(list, p, "", "hihg", nil, catalog); err == nil {
		t.Error("a misspelt effort was passed on")
	}
}

func TestChooseParentAndChild(t *testing.T) {
	list := loadProfiles(t, `{"profiles":{
		"codex-work":{"command":["codex-work"],"model":"terra/sol","effort":"low/xhigh"},
		"claude-work":{"command":["claude"],"model":"haiku/sonnet","effort":"low/medium"}
	}}`)
	catalog := func(login.Profile) ([]login.CodexModel, error) { return login.ParseCodexModels([]byte(fakeCatalog)) }
	codex, _ := list.Profile("codex", "work")
	got, err := chooseModel(list, codex, "gpt-6.2-sol", "high", nil, catalog)
	if err != nil || got.model != "gpt-6.2-sol" || got.effort != "high" ||
		got.subagentModel != "gpt-6.2-sol" || got.subagentEffort != "xhigh" {
		t.Fatalf("single overrides: %+v, %v", got, err)
	}
	got, err = chooseModel(list, codex, `pair:["custom","proxy/worker"]`, "low/medium",
		[]string{"-c", `agents.default_subagent_reasoning_effort="high"`, "--", "-c", `agents.default_subagent_model="ignored"`}, catalog)
	if err != nil || got.model != "custom" || got.subagentModel != "proxy/worker" || got.subagentEffort != "" {
		t.Fatalf("literal ID and native override: %+v, %v", got, err)
	}
	claude, _ := list.Profile("claude", "work")
	got, err = chooseModel(list, claude, "", "high/low", []string{"--model", "opus"}, catalog)
	env := strings.Join(modelEnv("claude", got, nil), "\n")
	if err != nil || !got.modelGiven || got.effort != "high" ||
		!strings.Contains(env, "CLAUDE_CODE_SUBAGENT_MODEL=sonnet") || !strings.Contains(env, "CLAUDE_CODE_SUBAGENT_EFFORT=low") {
		t.Fatalf("Claude override: %+v, %q, %v", got, env, err)
	}
}

func TestLaunchLineAndOptions(t *testing.T) {
	list := loadProfiles(t, `{"logins":{"work":{"label":"仕事用","codex":["codex-work"]}},
		"profiles":{"claude-enterprise":{"command":["claude"],"billing":"metered"}}}`)
	for _, c := range []struct{ kind, name, want string }{
		{"claude", "enterprise", "「claude-enterprise」（従量課金）で起動します。モデルはm、エフォートはeです。"},
		{"codex", "work", "「仕事用」（codex-work、課金の種類は未設定で、定額として扱います）で起動します。モデルはm、エフォートはeです。"},
		{"claude", "", "インストールしたままのclaude（課金の種類は未設定で、定額として扱います）で起動します。モデルはm、エフォートはeです。"},
	} {
		p, err := list.Profile(c.kind, c.name)
		if got := launchLine(p, modelChoice{model: "m", effort: "e"}); err != nil || got != c.want {
			t.Errorf("%s %s: %q %v", c.kind, c.name, got, err)
		}
	}
	options, err := parseLaunchOptions("", []string{"--model", "fable", "--effort=high", "--login", "enterprise", "--resume"})
	if err != nil || options.model != "fable" || options.effort != "high" || options.login != "enterprise" || strings.Join(options.args, " ") != "--resume" {
		t.Errorf("options: %+v %v", options, err)
	}
	for _, args := range [][]string{{"--model"}, {"--effort", "--"}, {"--effort="}, {"--model="}} {
		if _, err := parseLaunchOptions("", args); err == nil {
			t.Errorf("%v was accepted", args)
		}
	}
}

// TestProfileSetupAndStart runs lacia as the owner would: login, status
// and logout reach the agent's own commands with the profile's directory,
// and a profile that is not logged in does not start.
func TestProfileSetupAndStart(t *testing.T) {
	const child = "LACIA_TEST_PROFILE_SETUP_CHILD"
	if os.Getenv(child) == "1" {
		if err := run(os.Args[3:]); err != nil {
			os.Stderr.WriteString(err.Error() + "\n")
			os.Exit(3)
		}
		return
	}
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	records := makeRecords(t, filepath.Join(base, "records"))
	agent := filepath.Join(base, "agent")
	// The mock is logged in once a login has made a mark in its directory.
	script := `#!/bin/sh
dir="${CLAUDE_CONFIG_DIR:-${CODEX_HOME:-none}}"
case "$*" in
  "auth login"*|"login"|"login --device-auth") touch "$dir/logged-in"; echo "login $dir ${ANTHROPIC_API_KEY-nokey}" ;;
  "auth status"|"login status") test -f "$dir/logged-in" ;;
  "auth logout"|"logout") rm -f "$dir/logged-in"; echo "logout $dir" ;;
  "debug models") echo '` + fakeCatalog + `' ;;
  *) echo "start $dir $*"; if [ -n "${CLAUDE_CODE_SUBAGENT_MODEL-}" ]; then echo "child ${CLAUDE_CODE_SUBAGENT_MODEL}/${CLAUDE_CODE_SUBAGENT_EFFORT-}"; fi ;;
esac
`
	agent = fakeScript(t, agent, script)
	logins := `{"profiles":{
		"claude-enterprise":{"command":[` + strconv.Quote(agent) + `],"config_dir":` + strconv.Quote(filepath.Join(base, "enterprise")) + `,"billing":"metered"},
		"codex-personal":{"command":[` + strconv.Quote(agent) + `],"config_dir":` + strconv.Quote(filepath.Join(base, "personal")) + `,"model":"gpt-6.1-sol"}}}`
	if err := os.WriteFile(filepath.Join(base, "logins.json"), []byte(logins), 0o600); err != nil {
		t.Fatal(err)
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	lacia := func(args ...string) (string, error) {
		cmd := exec.Command(self, append([]string{"-test.run=^TestProfileSetupAndStart$", "--"}, args...)...)
		cmd.Dir = records
		cmd.Env = append(cmd.Environ(), child+"=1", "LACIA_TASKS="+records, "LACIA_CONFIG_DIR="+base, "ANTHROPIC_API_KEY=secret")
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	enterprise := filepath.Join(base, "enterprise")
	for _, step := range []struct {
		args []string
		ok   bool
		want string
	}{
		{[]string{"claude-enterprise"}, false, "lacia claude-enterprise loginでログインしてから"},
		{[]string{"claude-enterprise", "status"}, false, "まだログインしていません"},
		{[]string{"claude-enterprise", "login"}, true, "login " + enterprise + " nokey"},
		{[]string{"claude-enterprise", "status"}, true, ""},
		{[]string{"claude-enterprise", "--yolo"}, true, "「claude-enterprise」（従量課金）で起動します。モデルはsonnet、エフォートはmediumです。"},
		{[]string{"claude", "--login", "enterprise", "--model", "opus"}, true, "start " + enterprise + " --model opus --effort medium"},
		{[]string{"claude-enterprise", "--model", "haiku/sonnet", "--effort", "low/medium"}, true, "child sonnet/medium"},
		{[]string{"claude-enterprise", "logout"}, true, "logout " + enterprise},
		{[]string{"codex-personal", "login", "--device-auth"}, true, "login " + filepath.Join(base, "personal")},
		{[]string{"codex-personal"}, true, "-m gpt-6.1-sol -c model_reasoning_effort=\"medium\""},
		{[]string{"codex-personal", "--model", "gpt-6.1-sol/gpt-6.2-sol", "--effort=low/medium"}, true, `-c agents.default_subagent_model="gpt-6.2-sol" -c agents.default_subagent_reasoning_effort="medium"`},
		{[]string{"claude-other"}, false, "プロファイル「other」は、定義されていません"},
	} {
		out, err := lacia(step.args...)
		if (err == nil) != step.ok || !strings.Contains(out, step.want) {
			t.Errorf("lacia %v: %q %v", step.args, out, err)
		}
	}
}
