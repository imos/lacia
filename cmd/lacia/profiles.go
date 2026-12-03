package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/imos/lacia-system/internal/agentcli"
	"github.com/imos/lacia-system/internal/caller"
	"github.com/imos/lacia-system/internal/effect/disk"
	"github.com/imos/lacia-system/internal/effect/program"
	"github.com/imos/lacia-system/internal/login"
)

// setupWords may follow a profile's name to prepare its login instead of
// starting a conversation: lacia claude-enterprise login.
var setupWords = map[string]bool{"login": true, "logout": true, "status": true}

// apiKeys would be used in place of the profile's login, by the agent's
// own order of precedence, so a start leaves them out.
var apiKeys = []string{"ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "CLAUDE_CODE_OAUTH_TOKEN", "OPENAI_API_KEY", "CODEX_API_KEY"}

// profileEnv is the environment an agent of the profile runs in: this
// one, without the API keys, with the profile's settings directory.
func profileEnv(p login.Profile, env []string) []string {
	env = slices.DeleteFunc(slices.Clone(env), func(entry string) bool {
		key, _, _ := strings.Cut(entry, "=")
		return slices.Contains(apiKeys, key)
	})
	return lastWins(append(env, p.Env(os.Getenv)...))
}

func agentProgram(p login.Profile) program.Program {
	return agentcli.Kind(p.Kind).Info().Program(p.Command[0])
}

// setupArgs is how each agent spells the three words.
func setupArgs(kind, word string, rest []string) []string {
	if kind == caller.Claude {
		return append([]string{"auth", word}, rest...)
	}
	if word == "status" {
		return append([]string{"login", "status"}, rest...)
	}
	return append([]string{word}, rest...)
}

// launchName is what the owner types to start the profile.
func launchName(p login.Profile) string {
	return "lacia " + p.Name
}

// runProfileSetup logs the profile in or out, or shows whether it is
// logged in, with the agent's own command and the profile's directory.
func runProfileSetup(p login.Profile, word string, rest []string) error {
	if word == "login" {
		if dir := p.Home(os.Getenv); dir != "" {
			if err := disk.MakeLoginDir(dir); err != nil {
				return fmt.Errorf("「%s」の設定の置き場所（%s）を作れません: %w", p.Name, dir, err)
			}
			fmt.Fprintf(os.Stderr, "「%s」に、設定の置き場所%sでログインします。\n", p.Name, dir)
		} else {
			fmt.Fprintf(os.Stderr, "「%s」に、%sのいつもの設定の置き場所でログインします。\n", p.Name, p.Kind)
		}
	}
	cmd := agentProgram(p).Command(context.Background(), append(slices.Clone(p.Command[1:]), setupArgs(p.Kind, word, rest)...)...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	cmd.Env = profileEnv(p, os.Environ())
	err := cmd.Run()
	if code, ok := program.ExitCode(err); ok && word == "status" {
		return fmt.Errorf("「%s」には、まだログインしていません（終了コード%d）。%s loginでログインしてください", p.Name, code, launchName(p))
	}
	if err != nil {
		return fmt.Errorf("「%s」の%sを終えられませんでした: %w", p.Name, word, err)
	}
	return nil
}

// requireLogin stops a start on a profile that is not logged in, and says
// how to log in. A check that cannot run leaves the agent to say so.
func requireLogin(p login.Profile) error {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := agentProgram(p).Command(ctx, append(slices.Clone(p.Command[1:]), setupArgs(p.Kind, "status", nil)...)...)
	cmd.Env = profileEnv(p, os.Environ())
	code, ok := program.ExitCode(cmd.Run())
	if ok && code != 0 && ctx.Err() == nil {
		return fmt.Errorf("「%s」には、まだログインしていません。%s loginでログインしてから、もう1度起動してください", p.Name, launchName(p))
	}
	return nil
}

// modelChoice is the model and effort a start passes, and what lacia
// changed on the way from what was asked for.
type modelChoice struct {
	model, effort, subagentModel, subagentEffort string
	notes                                        []string
	// given says the agent's own arguments name it, which lacia leaves be.
	modelGiven, effortGiven, modelLiteral bool
}

func launchSetting(kind, flagValue, profileValue, flag string, parse func(string, string) (login.AgentSetting, error)) (login.AgentSetting, error) {
	profile, err := parse(kind, profileValue)
	if err != nil {
		return login.AgentSetting{}, err
	}
	override, err := parse(kind, flagValue)
	if err != nil {
		return login.AgentSetting{}, fmt.Errorf("%s: %w", flag, err)
	}
	return profile.Overlay(override), nil
}

// chooseModel resolves each parent or subagent choice against the selected login.
func chooseModel(list *login.List, p login.Profile, model, effort string, rest []string, catalog func(login.Profile) ([]login.CodexModel, error)) (modelChoice, error) {
	models, err := launchSetting(p.Kind, model, p.Model, "--model", login.ParseAgentModel)
	if err != nil {
		return modelChoice{}, err
	}
	efforts, err := launchSetting(p.Kind, effort, p.Effort, "--effort", login.ParseAgentEffort)
	if err != nil {
		return modelChoice{}, err
	}
	recommended, recommendedEffort := login.Recommended(p.Kind, p.Metered())
	c := modelChoice{
		model: firstOf(models.Parent, recommended), effort: firstOf(efforts.Parent, recommendedEffort),
		subagentModel: models.Child, subagentEffort: efforts.Child, modelLiteral: models.ParentLiteral,
	}
	c.modelGiven, c.effortGiven = modelInArgs(p.Kind, rest)
	if !login.KnownEffort(p.Kind, c.effort) {
		return c, fmt.Errorf("エフォート「%s」は使えません。low、medium、high、xhigh、maxを、Codexではultraも指定できます", c.effort)
	}
	if p.Kind == caller.Claude {
		if !c.modelGiven && !c.modelLiteral {
			c.model = login.ClaudeModel(c.model, list.Versions)
		}
		c.subagentModel = login.ClaudeModel(c.subagentModel, list.Versions)
		return c, nil
	}
	c.subagentModel, c.subagentEffort = codexChildDefaults(c.subagentModel, c.subagentEffort, rest)
	return resolveCodexLaunch(p, list.Versions, c, catalog)
}

// Resolve the parent and child independently, using the same model catalog.
func resolveCodexLaunch(p login.Profile, versions map[string]string, c modelChoice, catalog func(login.Profile) ([]login.CodexModel, error)) (modelChoice, error) {
	parentSeries := !c.modelGiven && !c.modelLiteral && login.IsSeries(c.model)
	childSeries := login.KnownCodexSeries(c.subagentModel)
	if !parentSeries && !childSeries {
		return c, nil
	}
	available, err := catalog(p)
	if err != nil {
		return c, err
	}
	if parentSeries {
		chosen, note, err := login.PickCodex(c.model, versions[c.model], available)
		if err != nil {
			return c, err
		}
		c.model = chosen.Slug
		var effortNote string
		c.effort, effortNote = login.ClampEffort(p.Kind, c.effort, chosen.Efforts)
		for _, value := range []string{note, effortNote} {
			if value != "" {
				c.notes = append(c.notes, value)
			}
		}
	}
	if childSeries {
		chosen, note, err := login.PickCodex(c.subagentModel, versions[c.subagentModel], available)
		if err != nil {
			return c, fmt.Errorf("子のモデル: %w", err)
		}
		c.subagentModel = chosen.Slug
		if note != "" {
			c.notes = append(c.notes, "子のモデル: "+note)
		}
	}
	return c, nil
}

func firstOf(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

// codexArgumentConfig reads a native config override without changing the arguments.
func codexArgumentConfig(args []string, i int) string {
	arg := args[i]
	if (arg == "-c" || arg == "--config") && i+1 < len(args) {
		return args[i+1]
	}
	for _, prefix := range []string{"-c=", "--config="} {
		if value, ok := strings.CutPrefix(arg, prefix); ok {
			return value
		}
	}
	return ""
}

// modelInArgs reports model and effort supplied directly to the agent.
func modelInArgs(kind string, args []string) (model, effort bool) {
	for i, arg := range args {
		if arg == "--" {
			break
		}
		if arg == "--model" || strings.HasPrefix(arg, "--model=") || kind == caller.Codex && arg == "-m" {
			model = true
		}
		if kind == caller.Claude && (arg == "--effort" || strings.HasPrefix(arg, "--effort=")) {
			effort = true
		}
		if kind == caller.Codex {
			config := codexArgumentConfig(args, i)
			model = model || strings.HasPrefix(config, "model=")
			effort = effort || strings.HasPrefix(config, "model_reasoning_effort=")
		}
	}
	return model, effort
}

func codexChildDefaults(model, effort string, args []string) (string, string) {
	for i, arg := range args {
		if arg == "--" {
			break
		}
		config := codexArgumentConfig(args, i)
		if strings.HasPrefix(config, "agents.default_subagent_model=") {
			model = ""
		}
		if strings.HasPrefix(config, "agents.default_subagent_reasoning_effort=") {
			effort = ""
		}
	}
	return model, effort
}

// modelArgs passes the choice in the agent's own options. Both read them
// before what a conversation saved with /model, so a model switched to in
// a conversation does not carry over to the next start.
func modelArgs(kind string, c modelChoice) []string {
	var args []string
	if kind == caller.Claude {
		if !c.modelGiven {
			args = append(args, "--model", c.model)
		}
		if !c.effortGiven {
			args = append(args, "--effort", c.effort)
		}
		return args
	}
	if !c.modelGiven {
		args = append(args, "-m", c.model)
	}
	if !c.effortGiven {
		args = append(args, "-c", fmt.Sprintf("model_reasoning_effort=%q", c.effort))
	}
	if c.subagentModel != "" {
		args = append(args, "-c", fmt.Sprintf("agents.default_subagent_model=%q", c.subagentModel))
	}
	if c.subagentEffort != "" {
		args = append(args, "-c", fmt.Sprintf("agents.default_subagent_reasoning_effort=%q", c.subagentEffort))
	}
	return args
}

func modelEnv(kind string, c modelChoice, env []string) []string {
	if kind != caller.Claude {
		return env
	}
	return agentcli.ClaudeWithSubagentDefaults(env, c.subagentModel, c.subagentEffort)
}

// codexCatalog reads the models the profile's login may use. The list is
// fetched again each time (codex debug models also rewrites its cache in
// the profile's directory); without a connection, the one shipped with
// Codex is used.
func codexCatalog(p login.Profile) ([]login.CodexModel, error) {
	models, err := readCodexCatalog(agentProgram(p), p.Command, profileEnv(p, os.Environ()), "")
	if err != nil {
		return nil, fmt.Errorf("「%s」で、Codexのモデルの一覧（codex debug models）を読めませんでした。--model gpt-6.1-solのように、バージョンまで指定すると起動できます", p.Name)
	}
	return models, nil
}

func readCodexCatalog(agent program.Program, command, env []string, dir string) ([]login.CodexModel, error) {
	for _, args := range [][]string{{"debug", "models"}, {"debug", "models", "--bundled"}} {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		cmd := agent.Command(ctx, append(slices.Clone(command[1:]), args...)...)
		cmd.Env, cmd.Dir = env, dir
		out, err := cmd.Output()
		cancel()
		if err != nil {
			continue
		}
		if models, err := login.ParseCodexModels(out); err == nil && len(models) > 0 {
			return models, nil
		}
	}
	return nil, fmt.Errorf("Codexのモデルの一覧（codex debug models）を読めませんでした")
}

// launchLine is the one line said at every start: which profile, how it
// is paid for, and the model and effort.
func launchLine(p login.Profile, c modelChoice) string {
	var who string
	billing := map[string]string{login.Flat: "定額", login.Metered: "従量課金", "": "課金の種類は未設定で、定額として扱います"}[p.Billing]
	switch {
	case p.Installed:
		who = fmt.Sprintf("インストールしたままの%s（%s）", p.Kind, billing)
	case p.Label != "":
		who = fmt.Sprintf("「%s」（%s、%s）", p.Label, p.Name, billing)
	default:
		who = fmt.Sprintf("「%s」（%s）", p.Name, billing)
	}
	model, effort := c.model, c.effort
	if c.modelGiven {
		model = "引数で指定したもの"
	}
	if c.effortGiven {
		effort = "引数で指定したもの"
	}
	line := fmt.Sprintf("%sで起動します。モデルは%s、エフォートは%sです。", who, model, effort)
	if c.subagentModel != "" {
		line += fmt.Sprintf(" サブエージェントのモデルのデフォルトは%sです。", c.subagentModel)
	}
	if c.subagentEffort != "" {
		line += fmt.Sprintf(" サブエージェントのエフォートのデフォルトは%sです。", c.subagentEffort)
	}
	return line
}

// withModels makes each new Codex conversation of lacia agent decide its
// model and effort as lacia codex does. A choice that fails leaves Codex's
// own settings, and says so in the log.
func withModels(list *login.List, logins []agentcli.Login) {
	for i := range logins {
		p, err := list.Profile(caller.Codex, logins[i].Name)
		if err != nil {
			continue
		}
		logins[i].Model = func() []string {
			choice, err := chooseModel(list, p, "", "", nil, codexCatalog)
			if err != nil {
				slog.Warn("agent: model", "profile", p.Name, "detail", "モデルを決められなかったので、Codexの設定のまま起動します。", "error", err)
				return nil
			}
			return modelArgs(p.Kind, choice)
		}
	}
}

// prefetchCatalog starts reading a Codex profile's catalog at once, and
// returns what chooseModel waits on.
func prefetchCatalog(p login.Profile) func(login.Profile) ([]login.CodexModel, error) {
	if p.Kind != caller.Codex {
		return codexCatalog
	}
	done := make(chan struct{})
	var models []login.CodexModel
	var err error
	go func() {
		defer close(done)
		models, err = codexCatalog(p)
	}()
	return func(login.Profile) ([]login.CodexModel, error) {
		<-done
		return models, err
	}
}
