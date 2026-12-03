package codex

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"sync"

	"github.com/imos/lacia-system/docs/builtin"
	"github.com/imos/lacia-system/internal/agentcli"
	"github.com/imos/lacia-system/internal/chat"
	"github.com/imos/lacia-system/internal/effect/disk"
	"github.com/imos/lacia-system/internal/rules"
	"github.com/imos/lacia-system/internal/task"
)

// Instructions is what the conversation is told about its role. The owner's
// name is still to be filled in where rules.OwnerMark stands.
var Instructions = builtin.CodexInstructions

// SideInstructions is for the second conversation, which runs scheduled
// jobs in parallel with the main one. Like Instructions, it marks the lines
// for a repository with tasks and for one without (rules.Fit).
const SideInstructions = `あなたはレイシアです。この会話では、窓口とは別に、決まった時刻に行う仕事（予約）を受け持ちます。作業ディレクトリーのAGENTS.mdを読み、そこに書かれた決まりと文章の書き方に従ってください。自分についての記録「わたしのこと」（memory/self.md）があれば、あわせて読んでください。

- 今回のメッセージで依頼された仕事だけを進めます。
- 予約の内容は、ふだんの暮らしや仕事をもとに決めています。始める前に、だれが何を必要としているか、ふだんの前提がきょうも成り立つかを確かめてください。依頼に添えられた「いまの状況」や、この仕事で読んでよい予定を参考にします。
- 状況がふだんと違うときは、AGENTS.mdが案内する「目の前の状況に合わせる」に従って仕事の内容を調整し、変えた点と理由を報告に1行で添えます。作業の許可、送り先、読んでよい情報の範囲は変えません。予約そのものをやめるかどうかは、自分では決めません。
<!-- tasks -->
- タスクの操作にはlaciaコマンドを使います。laciaが見つからないときは、環境変数LACIA_BINに入っているパスで実行してください。
<!-- /tasks -->
<!-- no-tasks -->
- 記録の操作にはlaciaコマンドを使います。この記録はタスクを持たないので、タスクは作りません。laciaが見つからないときは、環境変数LACIA_BINに入っているパスで実行してください。
<!-- /no-tasks -->
- 記録のリポジトリーでは、git commitやgit pushを実行しないでください。Gitへの自動保存を使う環境では、サーバーが変更を保存します。ほかのリポジトリーでの操作は、それぞれの決まりと依頼の許可に従います。
- 最後のメッセージが、結果の報告になります。伝えることがなければ、「報告はありません。」とだけ答えてください。伝えることがあるときは、結論から、自然な日本語で書いてください。`

type Config struct {
	Command        []string  // how to start Codex, e.g. ["codex"]
	Workspace      string    // the task repository; Codex works here
	State          *disk.Dir // where the conversation ID and the socket live
	Model          string    // empty keeps the model of Codex's own settings
	Effort         string    // reasoning effort; empty keeps Codex's own
	SubagentModel  string
	SubagentEffort string
	Env            []string // extra environment for Codex, as KEY=value
	Sandbox        string   // Codex sandbox mode; empty keeps Codex's default
	Threads        int      // main conversation plus sub-agents
	DisabledApp    string   // an app reserved for a server-side tool
	Ephemeral      bool     // do not keep the conversation
	ReviewOnly     bool     // classify a message without operation tools

	// AllowWebSearch keeps the configured web search available in ReviewOnly
	// and requires the turn to attempt a search before its reply can be used.
	AllowWebSearch bool
	// Instructions overrides the embedded text.
	Instructions        string
	CurrentInstructions func(context.Context) (string, rules.Revision)
}

// codexHome is CODEX_HOME as Codex is started with it, if set.
func (b *Bridge) codexHome() string {
	home := ""
	for _, entry := range b.cfg.Env {
		if value, ok := strings.CutPrefix(entry, "CODEX_HOME="); ok {
			home = value
		}
	}
	return home
}

// Child reports that a sub-agent started or stopped.
type Child struct {
	ThreadID     string
	Kind         string // started, completed, interrupted, errored, ...
	Path         string // the agent's name within the conversation, if any
	TurnID       string // the main turn during which this was observed
	RequestID    string // original request, bound when the child is observed
	OriginTurnID string // distinguishes a reused child execution
}

// Finished reports whether the sub-agent will do no more work.
func (c Child) Finished() bool {
	switch c.Kind {
	case "completed", "interrupted", "errored", "failed", "shutdown", "notFound":
		return true
	}
	return false
}

// Result is the outcome of one turn of the main conversation.
type Result struct {
	TurnID string
	Reply  string // the final message, addressed to the user
}

// ErrDisconnected means the connection dropped while a turn was running.
// The turn may or may not have finished, so the caller must not resend.
var ErrDisconnected = errors.New("Codexとの接続が切れました。依頼がどこまで進んだかは分かりません")

// Bridge owns the connection and the one main conversation.
type Bridge struct {
	cfg     Config
	OnChild func(Child) // called from the reader; must not block

	setup       sync.Mutex
	mu          sync.Mutex
	client      *client
	threadID    string
	ruleVersion rules.Revision
	turns       map[string]*turn
	routes      childRoutes

	bridgeTransport
}

type turn struct {
	final string
	last  string
	// early is the first commentary, kept until the caller's interim
	// handler is known; told is set once it has been passed on.
	early    string
	interim  func(string)
	told     bool
	status   string
	errMsg   string
	searched bool
	done     chan struct{}
}

// tellEarly passes on the first commentary once both it and the handler are
// known; the commentary may arrive before turn/start has answered.
func (t *turn) tellEarly() {
	if t.told || t.early == "" || t.interim == nil {
		return
	}
	t.told = true
	go t.interim(t.early)
}

// Nothing starts until Run.
func New(cfg Config) *Bridge {
	if cfg.Threads == 0 {
		cfg.Threads = 8
	}
	if cfg.Instructions == "" {
		owner := task.OwnerName
		if cfg.Workspace != "" {
			if record, err := task.LoadConfig(cfg.Workspace); err == nil {
				owner = record.OwnerName()
			}
		}
		cfg.Instructions = chat.WithBehavior(rules.FillPeer(strings.ReplaceAll(Instructions, rules.OwnerMark, owner), ""), owner)
	}
	return &Bridge{cfg: cfg, turns: map[string]*turn{}}
}

// ThreadID returns the main conversation's ID once connected.
func (b *Bridge) ThreadID() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.threadID
}

// connect makes sure an app-server is running and the conversation is open.
// The platform chooses how the app-server and its transport are supervised.
func (b *Bridge) connect(ctx context.Context) error {
	// Setup has its own lock: the reader takes b.mu for every notification,
	// so holding b.mu across a call would stall the reply to that call.
	b.setup.Lock()
	defer b.setup.Unlock()
	return b.connectLocked(ctx)
}

func (b *Bridge) connectLocked(ctx context.Context) error {
	b.mu.Lock()
	current := b.client
	b.mu.Unlock()
	if current != nil {
		select {
		case <-current.closed:
		default:
			return nil
		}
	}
	ctx, cancel := connectDeadline(ctx)
	defer cancel()
	c, err := b.connectTransport(ctx)
	if err != nil {
		return err
	}
	if err := c.call(ctx, "initialize", map[string]any{
		"clientInfo":   map[string]any{"name": "lacia", "version": "1"},
		"capabilities": map[string]any{"experimentalApi": true},
	}, nil); err != nil {
		c.close()
		return err
	}
	if err := c.notifyServer(ctx, "initialized"); err != nil {
		c.close()
		return err
	}
	config := map[string]any{
		"agents.max_threads":              b.cfg.Threads,
		"features.wake_on_agent_messages": false,
	}
	if b.cfg.ReviewOnly {
		mcp, err := disabledMCP(ctx, c, b.cfg.Workspace)
		if err != nil {
			c.close()
			return err
		}
		config["mcp_servers"] = mcp
	}
	if b.cfg.DisabledApp != "" {
		config["apps"] = map[string]any{b.cfg.DisabledApp: map[string]bool{"enabled": false}}
	}
	var ruleVersion rules.Revision
	instructions := b.cfg.Instructions
	if b.cfg.CurrentInstructions != nil {
		instructions, ruleVersion = b.cfg.CurrentInstructions(ctx)
	}
	params := map[string]any{
		"cwd":                   b.cfg.Workspace,
		"approvalPolicy":        "never",
		"config":                config,
		"developerInstructions": instructions,
	}
	// Without these, Codex uses what its own settings say.
	if b.cfg.Model != "" {
		params["model"] = b.cfg.Model
	}
	if b.cfg.Effort != "" {
		config["model_reasoning_effort"] = b.cfg.Effort
	}
	if !b.cfg.ReviewOnly {
		if b.cfg.SubagentModel != "" {
			config["agents.default_subagent_model"] = b.cfg.SubagentModel
		}
		if b.cfg.SubagentEffort != "" {
			config["agents.default_subagent_reasoning_effort"] = b.cfg.SubagentEffort
		}
	}
	if b.cfg.ReviewOnly {
		params["sandbox"] = "read-only"
	} else if b.cfg.Sandbox != "" {
		params["sandbox"] = b.cfg.Sandbox
	}
	if !b.cfg.ReviewOnly && agentcli.CodexOpensNetwork(agentcli.CodexHome(b.codexHome(), os.Getenv), []string{b.cfg.Sandbox}) {
		config[agentcli.CodexNetworkSetting] = true
	}
	var started struct {
		Thread struct {
			ID string `json:"id"`
		} `json:"thread"`
	}
	known, err := b.loadThread()
	if err != nil {
		// Like a missing pointer, an unreadable one cannot be resumed.
		// Keep the normal path for starting a new conversation.
		slog.Warn("reading conversation state", "error", err)
		known = threadRecord{}
	}
	resuming := known.ThreadID != "" && !b.cfg.Ephemeral
	if resuming {
		ruleVersion = known.Rules
		params["threadId"] = known.ThreadID
		params["excludeTurns"] = true // the history is not needed here and can be huge
		err = c.call(ctx, "thread/resume", params, &started)
	} else {
		params["ephemeral"] = b.cfg.Ephemeral
		err = c.call(ctx, "thread/start", params, &started)
	}
	if err != nil {
		c.close()
		return err
	}
	if b.cfg.ReviewOnly {
		if err := checkReviewMCP(ctx, c, started.Thread.ID); err != nil {
			c.close()
			return err
		}
	}
	if !b.cfg.Ephemeral {
		known.ThreadID, known.Rules = started.Thread.ID, ruleVersion
		if err := b.writeThread(known); err != nil {
			c.close()
			return err
		}
	}
	b.mu.Lock()
	b.client, b.threadID, b.ruleVersion = c, started.Thread.ID, ruleVersion
	b.mu.Unlock()
	slog.Info("codex connected", "thread", started.Thread.ID, "resumed", resuming)
	if resuming {
		if err := b.recoverChildren(ctx, c, started.Thread.ID); err != nil {
			slog.Warn("child history recovery", "error", err)
		}
	}
	return nil
}

func (b *Bridge) turn(id string) *turn {
	t := b.turns[id]
	if t == nil {
		t = &turn{done: make(chan struct{})}
		b.turns[id] = t
	}
	return t
}

func (b *Bridge) notify(method string, raw json.RawMessage) {
	var p struct {
		ThreadID string `json:"threadId"`
		TurnID   string `json:"turnId"`
		Turn     struct {
			ID     string `json:"id"`
			Status string `json:"status"`
			Error  *struct {
				Message string `json:"message"`
			} `json:"error"`
		} `json:"turn"`
		Item struct {
			Type          string `json:"type"`
			Text          string `json:"text"`
			Phase         string `json:"phase"`
			Kind          string `json:"kind"`
			AgentThreadID string `json:"agentThreadId"`
			AgentPath     string `json:"agentPath"`
		} `json:"item"`
	}
	if json.Unmarshal(raw, &p) != nil {
		return
	}
	b.mu.Lock()
	if p.ThreadID != b.threadID {
		b.mu.Unlock()
		return
	}
	var child *Child
	switch method {
	case "item/started", "item/completed":
		switch p.Item.Type {
		case "agentMessage":
			if method == "item/completed" && p.Item.Text != "" {
				t := b.turn(p.TurnID)
				t.last = p.Item.Text
				if p.Item.Phase == "final_answer" || p.Item.Phase == "final" {
					t.final = p.Item.Text
				}
				if p.Item.Phase == "commentary" && t.early == "" {
					t.early = p.Item.Text
					t.tellEarly()
				}
			}
		case "webSearch":
			if method == "item/completed" && b.cfg.ReviewOnly && b.cfg.AllowWebSearch {
				b.turn(p.TurnID).searched = true
			}
		case "subAgentActivity":
			if p.Item.AgentThreadID != "" {
				child = &Child{ThreadID: p.Item.AgentThreadID, Kind: p.Item.Kind, Path: p.Item.AgentPath, TurnID: p.TurnID}
			}
		}
	case "turn/completed":
		t := b.turn(p.Turn.ID)
		t.status = p.Turn.Status
		if p.Turn.Error != nil {
			t.errMsg = p.Turn.Error.Message
		}
		select {
		case <-t.done:
		default:
			close(t.done)
		}
	}
	b.mu.Unlock()
	if child != nil {
		b.routeChild(*child)
	}
}

// Run sends one message to the main conversation and waits for the turn to
// end. Callers run one at a time; the conversation takes one turn at a time.
func (b *Bridge) Run(ctx context.Context, text string) (Result, error) {
	return b.RunFor(ctx, text, "")
}

// RunFor associates this turn and its children with a trusted request ID.
func (b *Bridge) RunFor(ctx context.Context, text, requestID string) (Result, error) {
	return b.RunForImages(ctx, text, requestID, nil)
}

// RunForImages attaches verified local images to the same user turn.
func (b *Bridge) RunForImages(ctx context.Context, text, requestID string, images []string) (Result, error) {
	if err := b.connect(ctx); err != nil {
		return Result{}, err
	}
	b.mu.Lock()
	c, threadID, previous := b.client, b.threadID, b.ruleVersion
	b.mu.Unlock()
	var changed rules.Revision
	if !b.cfg.Ephemeral && b.cfg.CurrentInstructions != nil {
		_, current := b.cfg.CurrentInstructions(ctx)
		if note := current.Notice(previous); note != "" {
			text = note + "\n\n" + text
			changed = current
		}
	}
	var started struct {
		Turn struct {
			ID string `json:"id"`
		} `json:"turn"`
	}
	input := []map[string]any{{"type": "text", "text": text}}
	for _, path := range images {
		input = append(input, map[string]any{"type": "localImage", "path": path})
	}
	b.awaitingTurn(true)
	err := c.call(ctx, "turn/start", map[string]any{
		"threadId": threadID,
		"input":    input,
	}, &started)
	if err != nil {
		b.awaitingTurn(false)
		return Result{}, err
	}
	if err := b.bindTurn(started.Turn.ID, requestID); err != nil {
		return Result{TurnID: started.Turn.ID}, fmt.Errorf("%w: サブエージェントの結果をどの依頼に返すか、記録できませんでした: %v", ErrDisconnected, err)
	}
	if changed != nil {
		b.mu.Lock()
		if b.client == c {
			if err := b.saveThread(threadID, changed); err != nil {
				slog.Warn("saving conversation rule version", "error", err)
			}
			b.ruleVersion = changed
		}
		b.mu.Unlock()
	}
	b.mu.Lock()
	t := b.turn(started.Turn.ID)
	t.interim = agentcli.Interim(ctx)
	t.tellEarly()
	b.mu.Unlock()
	select {
	case <-ctx.Done():
		return Result{TurnID: started.Turn.ID}, ctx.Err()
	case <-c.closed:
		return Result{TurnID: started.Turn.ID}, ErrDisconnected
	case <-t.done:
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.turns, started.Turn.ID)
	res := Result{TurnID: started.Turn.ID, Reply: strings.TrimSpace(t.final)}
	if res.Reply == "" {
		res.Reply = strings.TrimSpace(t.last)
	}
	if t.status != "completed" {
		return res, fmt.Errorf("Codexの応答が途中で終わりました（%s）。%s", t.status, t.errMsg)
	}
	if b.cfg.ReviewOnly && b.cfg.AllowWebSearch && !t.searched {
		return res, errors.New("Codexのウェブ検索を確認できませんでした")
	}
	return res, nil
}

// Close releases the active connection.
func (b *Bridge) Close() {
	b.mu.Lock()
	c := b.client
	b.client = nil
	b.mu.Unlock()
	if c != nil {
		c.close()
	}
}

// Stop ends the app-server this bridge started. Sub-agents stop with it.
func (b *Bridge) Stop() {
	b.Close()
	b.stopProcess()
}

func (b *Bridge) launchArgs() []string {
	args := agentcli.CodexWithMemoryDefaults(append(append([]string{}, b.cfg.Command[1:]...), "app-server"))
	if b.cfg.ReviewOnly {
		for _, feature := range []string{"apps", "plugins", "image_generation", "multi_agent", "multi_agent_v2",
			"goals", "browser_use", "browser_use_external", "computer_use", "tool_suggest", "hooks", "shell_tool", "shell_snapshot"} {
			args = append(args, "--disable", feature)
		}
		if !b.cfg.AllowWebSearch {
			args = append(args, "-c", `web_search="disabled"`)
		}
		args = append(args, "-c", "project_doc_max_bytes=0", "-c", "notify=[]",
			"-c", `shell_environment_policy.inherit="core"`)
	} else {
		args = append(args, "--enable", "multi_agent", "--disable", "wake_on_agent_messages")
	}
	return args
}
