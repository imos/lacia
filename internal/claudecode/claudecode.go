// Package claudecode hands requests to Claude Code, for a Lacia whose owner
// uses it in place of Codex.
//
// Each request is one run of `claude -p`. The main conversation is kept by
// resuming the same session on every run; Claude Code compacts it when it
// grows. Unlike the Codex bridge, nothing stays running between requests,
// so sub-agents must finish within the turn that started them.
package claudecode

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"

	"github.com/imos/lacia-system/internal/agentcli"
	"github.com/imos/lacia-system/internal/effect/disk"
	"github.com/imos/lacia-system/internal/effect/program"
	"github.com/imos/lacia-system/internal/rules"
)

// Note is added to the instructions of a conversation run this way. The
// common instructions describe sub-agents that outlive a turn, which holds
// for Codex only.
const Note = `
## Claude Codeで動いているとき

Claude Codeは依頼ごとに起動し、返事を出すと終了します。窓口では前の会話を再開します。予約などで毎回新しい会話を使う設定のときは、その依頼専用の会話を始めます。

- サブエージェントに任せた作業は、返事を終える前に結果を受け取ってください。作業中に返事を終えると、その作業も途中で止まります。
- 完了の知らせがあとから別のメッセージで届くことはありません。受け取った結果は、今回の返事で伝えてください。
- 長くかかる作業は、区切りごとにタスクの記録へ書いてから進めます。
- 決まりに、作業を任せたら着手の返事で終えるとあっても、Claude Codeでは結果を受け取ってから返事を終えます。コマンドやサブエージェントを使う前に書いた最初の文は、Webのチャットでは「取りかかること」として、先に画面に出ます。
`

type Config struct {
	Command   []string  // how to start Claude Code, e.g. ["claude"]
	Workspace string    // the task repository; Claude Code works here
	State     *disk.Dir // where the session ID is kept; unused when Ephemeral
	Env       []string  // extra environment, as KEY=value
	// Instructions are appended to Claude Code's own system prompt.
	Instructions        string
	CurrentInstructions func(context.Context) (string, rules.Revision)
	// Permission is the permission mode (acceptEdits, bypassPermissions,
	// ...). Empty means acceptEdits: files may be edited, and of the shell
	// only the lacia command runs unasked. The repository's own
	// .claude/settings.json can allow more.
	Permission     string
	Model          string
	Effort         string
	SubagentModel  string
	SubagentEffort string
	// Ephemeral starts a new conversation on every run.
	Ephemeral      bool
	ReviewOnly     bool // answer without operation tools
	AllowWebSearch bool // make only WebSearch available and require a search in ReviewOnly
}

// Runner sends requests to one conversation, one at a time.
type Runner struct {
	cfg Config
	mu  sync.Mutex
}

// Nothing starts until Run.
func New(cfg Config) *Runner {
	if len(cfg.Command) == 0 {
		cfg.Command = []string{"claude"}
	}
	if cfg.Permission == "" {
		cfg.Permission = "acceptEdits"
	}
	return &Runner{cfg: cfg}
}

// Session returns the conversation that the next run resumes, if any.
func (r *Runner) Session() string {
	if r.cfg.Ephemeral {
		return ""
	}
	data, _ := r.cfg.State.ReadFile("session")
	return strings.TrimSpace(string(data))
}

// result is the last line `claude -p --output-format stream-json` prints.
type result struct {
	Type      string `json:"type"`
	IsError   bool   `json:"is_error"`
	Result    string `json:"result"`
	SessionID string `json:"session_id"`
	UUID      string `json:"uuid"`
	Usage     struct {
		ServerToolUse struct {
			WebSearchRequests int `json:"web_search_requests"`
		} `json:"server_tool_use"`
	} `json:"usage"`
	ModelUsage map[string]struct {
		WebSearchRequests int `json:"webSearchRequests"`
	} `json:"modelUsage"`
}

// errNoSession means the saved session is gone, so a new one must start.
var errNoSession = errors.New("Claude Codeの保存された会話が見つかりません")

// Run sends one message and waits for the reply. The second value names
// the turn, for the request's record.
func (r *Runner) Run(ctx context.Context, text string) (reply, turn string, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	session := r.Session()
	instructions := r.cfg.Instructions
	var current rules.Revision
	if r.cfg.CurrentInstructions != nil {
		instructions, current = r.cfg.CurrentInstructions(ctx)
	}
	message := text
	if session != "" && len(current) > 0 {
		var previous rules.Revision
		data, _ := r.cfg.State.ReadFile("rules.json")
		_ = json.Unmarshal(data, &previous)
		if note := current.Notice(previous); note != "" {
			message = note + "\n\n" + message
		}
	}
	res, err := r.run(ctx, message, session, instructions)
	if errors.Is(err, errNoSession) && session != "" {
		// The conversation was cleared away. Losing its memory is better
		// than refusing every request from here on.
		r.cfg.State.Remove("session")
		res, err = r.run(ctx, text, "", instructions)
	}
	if err != nil {
		return "", "", err
	}
	if !r.cfg.Ephemeral && res.SessionID != "" && res.SessionID != session {
		r.cfg.State.WriteFileNoSync("session", []byte(res.SessionID+"\n"), 0o600)
	}
	if !r.cfg.Ephemeral && len(current) > 0 && res.SessionID != "" {
		if data, err := json.Marshal(current); err == nil {
			_ = r.cfg.State.WriteFileNoSync("rules.json", data, 0o600)
		}
	}
	if r.cfg.ReviewOnly && r.cfg.AllowWebSearch && !res.searched() {
		return "", res.UUID, errors.New("Claude Codeのウェブ検索を確認できませんでした")
	}
	return res.Result, res.UUID, nil
}

// WebSearch usage may be reported by a separate model that executes the tool.
func (r result) searched() bool {
	if r.Usage.ServerToolUse.WebSearchRequests > 0 {
		return true
	}
	for _, usage := range r.ModelUsage {
		if usage.WebSearchRequests > 0 {
			return true
		}
	}
	return false
}

func (r *Runner) args(session, instructions string) []string {
	args := append([]string{}, r.cfg.Command[1:]...)
	// stream-json shows what is said before each tool while the turn goes
	// on; it requires --verbose with -p.
	args = append(args, "-p", "--output-format", "stream-json", "--verbose")
	if r.cfg.ReviewOnly {
		args = append(args, "--permission-mode", "dontAsk", "--safe-mode", "--restricted", "--no-session-persistence",
			"--strict-mcp-config", "--disallowedTools", "mcp__*")
		if r.cfg.AllowWebSearch {
			args = append(args, "--tools", "WebSearch", "--allowedTools", "WebSearch")
		} else {
			args = append(args, "--tools", "")
		}
	} else {
		args = append(args, "--permission-mode", r.cfg.Permission, "--allowedTools", "Bash(lacia:*)")
	}
	if instructions != "" {
		args = append(args, "--append-system-prompt", instructions)
	}
	if r.cfg.Model != "" {
		args = append(args, "--model", r.cfg.Model)
	}
	if r.cfg.Effort != "" {
		args = append(args, "--effort", r.cfg.Effort)
	}
	if session != "" {
		args = append(args, "--resume", session)
	}
	return args
}

func (r *Runner) run(ctx context.Context, text, session, instructions string) (result, error) {
	cmd := program.ClaudeCodeConversation(r.cfg.Command[0]).Command(ctx, r.args(session, instructions)...)
	cmd.Dir = r.cfg.Workspace
	cmd.Env = agentcli.ClaudeWithMemoryDefault(append(os.Environ(), r.cfg.Env...))
	if !r.cfg.ReviewOnly {
		cmd.Env = agentcli.ClaudeWithSubagentDefaults(cmd.Env, r.cfg.SubagentModel, r.cfg.SubagentEffort)
	}
	// The message goes in on standard input: it can be long, and arguments
	// are visible to other processes.
	cmd.Stdin = strings.NewReader(text)
	var stderr bytes.Buffer
	out := &stream{interim: agentcli.Interim(ctx)}
	cmd.Stdout, cmd.Stderr = out, &stderr
	runErr := cmd.Run()
	if ctx.Err() != nil {
		return result{}, ctx.Err()
	}
	out.flush()
	rest := strings.TrimSpace(string(out.rest))
	if strings.Contains(rest, "No conversation found") || strings.Contains(stderr.String(), "No conversation found") {
		return result{}, errNoSession
	}
	res := out.result
	switch {
	case res.Type != "result" && runErr != nil:
		return result{}, fmt.Errorf("Claude Codeを実行できませんでした: %w: %s", runErr, tail(stderr.String()))
	case res.Type != "result":
		return result{}, fmt.Errorf("Claude Codeの返事を読めませんでした: %s", tail(rest))
	case res.IsError:
		return result{}, fmt.Errorf("Claude Codeがエラーを返しました: %s", tail(res.Result))
	}
	return res, nil
}

// stream reads the events of `claude -p --output-format stream-json` as
// they are written. It keeps the result, passes on the first text of the
// main conversation that is followed by a tool, and keeps the end of
// anything else for error messages.
type stream struct {
	interim func(string)
	partial []byte
	said    string // the last text of the main conversation since a tool
	told    bool
	result  result
	rest    []byte
}

const restLimit = 8 << 10

func (s *stream) Write(p []byte) (int, error) {
	s.partial = append(s.partial, p...)
	for {
		i := bytes.IndexByte(s.partial, '\n')
		if i < 0 {
			return len(p), nil
		}
		s.line(s.partial[:i])
		s.partial = s.partial[i+1:]
	}
}

func (s *stream) flush() {
	if len(s.partial) > 0 {
		s.line(s.partial)
		s.partial = nil
	}
}

func (s *stream) line(line []byte) {
	var event struct {
		Type    string  `json:"type"`
		Parent  *string `json:"parent_tool_use_id"`
		Message struct {
			Content []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
		} `json:"message"`
	}
	if json.Unmarshal(line, &event) != nil {
		s.keep(line)
		return
	}
	switch event.Type {
	case "result":
		s.result = result{}
		json.Unmarshal(line, &s.result)
		s.keep(line)
	case "assistant":
		if event.Parent != nil {
			return // a sub-agent's words
		}
		for _, c := range event.Message.Content {
			switch {
			case c.Type == "text" && strings.TrimSpace(c.Text) != "":
				s.said = strings.TrimSpace(c.Text)
			case c.Type == "tool_use" && s.said != "" && !s.told:
				s.told = true
				if s.interim != nil {
					s.interim(s.said)
				}
			}
		}
	}
}

func (s *stream) keep(line []byte) {
	s.rest = append(append(s.rest, line...), '\n')
	if len(s.rest) > restLimit {
		s.rest = s.rest[len(s.rest)-restLimit:]
	}
}

func tail(s string) string {
	s = strings.TrimSpace(s)
	if r := []rune(s); len(r) > 300 {
		return "…" + string(r[len(r)-300:])
	}
	return s
}
