package main

import (
	"context"
	"fmt"
	"github.com/imos/lacia-system/internal/agentcli"
	"os"
	"path/filepath"
	"strings"

	"github.com/imos/lacia-system/internal/effect/disk"
	"github.com/imos/lacia-system/internal/effect/program"
	"github.com/imos/lacia-system/internal/schedule"
	"github.com/imos/lacia-system/internal/self"
)

// nightAgent chooses, each night, what the nightly rewrite runs on, so that
// Claude Code or Codex installed after the server started is used from the
// next night (docs/design/self.md).
type nightAgent struct {
	choice string // self-agent: auto, claude or codex
	// agents is the agents setting, which decides where self-agent is
	// left at its default.
	agents       string
	claude       string // self-claude
	conversation string // the claude command of the conversations
	codex        string // the codex command of the conversations
	codexModel   string
	codexEffort  string
}

const (
	nightAuto   = "auto"
	nightClaude = agentcli.Claude
	nightCodex  = agentcli.Codex
)

func nightAgentOf(c *serveConfig) nightAgent {
	n := nightAgent{choice: *c.str("self-agent"), claude: strings.TrimSpace(*c.str("self-claude")), conversation: *c.str("claude"),
		codex: *c.str("codex"), codexModel: c.agentSetting("codex-model").Parent, codexEffort: c.agentSetting("codex-effort").Parent}
	if c.origin["self-agent"] == "" {
		n.agents = *c.str("agents")
	}
	return n
}

// claudeCandidates are the executables of Claude Code tried, in order.
func (n nightAgent) claudeCandidates() []string {
	if n.claude != "" {
		return []string{n.claude}
	}
	var names []string
	if fields := strings.Fields(n.conversation); len(fields) > 0 {
		names = append(names, fields[0])
	}
	names = append(names, "claude")
	// Where the installer of Claude Code puts it, which a server started at
	// login may not have on its PATH.
	if dir, err := os.UserHomeDir(); err == nil {
		names = append(names, filepath.Join(dir, ".local", "bin", "claude"))
	}
	return names
}

// codexCandidates take the executable alone: the arguments the conversations
// start it with may loosen the sandbox the night depends on.
func (n nightAgent) codexCandidates() []string {
	var names []string
	if fields := strings.Fields(n.codex); len(fields) > 0 {
		names = append(names, fields[0])
	}
	return append(names, "codex")
}

func firstFound(names []string, find func(string) program.Program) (string, bool) {
	for _, name := range names {
		if path, err := find(name).Find(); err == nil {
			if abs, err := filepath.Abs(path); err == nil {
				return abs, true
			}
		}
	}
	return "", false
}

// kinds are what the night may run on, in order: a choice holds even when
// it is not found, and auto follows the agents setting, or else prefers
// Claude Code.
func (n nightAgent) kinds() ([]string, error) {
	switch n.choice {
	case nightClaude, nightCodex:
		return []string{n.choice}, nil
	case nightAuto, "":
		if order := agentOrder(n.agents, recommendedAgents.night); order != nil {
			return order, nil
		}
		return []string{nightClaude, nightCodex}, nil
	}
	return nil, fmt.Errorf("self-agentにはauto、claude、codexのどれかを書いてください（いまの値: %s）", n.choice)
}

func (n nightAgent) checkChoice() error {
	_, err := n.kinds()
	return err
}

// find tells what tonight runs on: nightClaude or nightCodex, and where it is.
func (n nightAgent) find() (string, string, error) {
	kinds, err := n.kinds()
	if err != nil {
		return "", "", err
	}
	var titles, tried []string
	for _, kind := range kinds {
		names := n.claudeCandidates()
		if kind == nightCodex {
			names = n.codexCandidates()
		}
		if path, ok := firstFound(names, agentcli.Kind(kind).Info().Program); ok {
			return kind, path, nil
		}
		titles, tried = append(titles, agentcli.Kind(kind).Info().Title), append(tried, names...)
	}
	which, install := titles[0]+" が", titles[0]+" "
	if len(titles) > 1 {
		which, install = strings.Join(titles, " も ")+" も", "どちらか"
	}
	return "", "", fmt.Errorf("夜の処理に使う%s見つかりませんでした（探したもの: %s）。%sを入れると、次の夜から動きます", which, strings.Join(tried, "、"), install)
}

// open starts the night's conversation on what find chose. scratch is a
// directory outside the records the night on Codex may work in.
func (n nightAgent) open(model, root string, readRecords bool, scratch *disk.Dir, private ...string) func(context.Context) (self.Think, func(), error) {
	return func(ctx context.Context) (self.Think, func(), error) {
		kind, executable, err := n.find()
		if err != nil {
			return nil, nil, err
		}
		if kind == nightCodex {
			return self.CodexNight{Executable: executable, Model: n.codexModel, Effort: n.codexEffort, Root: root,
				ReadRecords: readRecords, Private: private, Scratch: scratch}.Open(ctx)
		}
		return self.Claude(executable, model, root, readRecords, private...)(ctx)
	}
}

// nightOff tells why the nightly rewrite does not run with these settings,
// or nothing when it is set to run.
func nightUnavailable(c *serveConfig) string {
	switch {
	case *c.str("codex") == "" && *c.str("claude") == "" && *c.str("agents") != "":
		return "会話に使うCodexもClaude Codeも見つからないので、依頼を受け付けず、夜の処理も動きません。どちらかを入れてログインを済ませたら、lacia restart --when-idleを実行してください。"
	case *c.str("codex") == "" && *c.str("claude") == "":
		return "依頼を受け付ける設定（codexかclaude）がないので、夜の処理は動きません。"
	case *c.str("self") == "" || *c.str("self") == off:
		return "self = offなので、夜の処理と、書き留めと、「レイシアのこと」のページを止めています。"
	}
	return ""
}

func nightOff(c *serveConfig) string {
	def, err := nightDefinition(c, nil)
	if err != nil {
		return err.Error()
	}
	return nightStopped(c, def)
}

func nightStopped(c *serveConfig, def schedule.Definition) string {
	if reason := nightUnavailable(c); reason != "" {
		return reason
	}
	if def.Err != "" {
		return def.Err
	}
	if def.Enabled {
		return ""
	}
	if def.Daily == "" {
		return "self-at = offなので、夜の処理を止めています。書き留めとページは使えます。"
	}
	return "S0001のroutine.local.mdで夜の処理を止めています。書き留めとページは使えます。"
}

// nightSummary tells people whether the nightly rewrite runs with these
// settings, on what, what it sends where, and how to stop it.
func nightSummary(c *serveConfig) string {
	def, err := nightDefinition(c, nil)
	if err != nil {
		return err.Error()
	}
	return nightSummaryFor(c, def)
}

func nightSummaryFor(c *serveConfig, def schedule.Definition) string {
	at := def.Daily
	switch off := nightStopped(c, def); {
	case off != "":
		return off
	default:
		kind, path, err := nightAgentOf(c).find()
		if err != nil {
			return "毎日" + at + "に夜の処理を行う設定ですが、いまは動きません。" + err.Error() + "。"
		}
		sent := "書き留めと、前の「わたしのこと」"
		if *c.on("self-exchanges") {
			sent = "最近のやり取り（最長72時間分）と、記録のフォルダーから読んだファイル"
		}
		name, provider, other := "Claude Code", "Anthropic（Claudeを作っている会社）", "Codexも入れていて、夜の処理をCodexで動かしたいときは、サーバーの設定ファイルに「self-agent = codex」と書きます。"
		if kind == nightCodex {
			name, provider, other = "Codex", "OpenAI（ChatGPTとCodexを作っている会社）", "Codexが、記録のうち読ませない場所を守れない端末では、動かさずに、その理由を夜の記録に残します。"
		}
		stop := fmt.Sprintf("ターミナルで次の1行を実行してください。サーバーが、いまの処理を終えてから、設定を読み直します。\n    echo 'self-at = off' >> '%s' && lacia restart --when-idle", filepath.Join(c.root, recordsConfig))
		if def.Local != "" {
			stop = "`" + def.Local + "`に`enabled: false`を書き、`lacia restart --when-idle`を実行してください。"
		}
		return fmt.Sprintf("毎日%sに、わたし（レイシア）は最近の出来事を整理して、自分について書いている文書（「わたしのこと」、memory/self.md）を書き直します。そのために、%sを、%s（%s）を通して%sへ送ります。止めるときは、%s\n  %s", at, sent, name, path, provider, stop, other)
	}
}
