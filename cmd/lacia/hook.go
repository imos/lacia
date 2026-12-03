package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"
	"unicode"

	"github.com/imos/lacia-system/internal/agentcli"
	"github.com/imos/lacia-system/internal/caller"
	"github.com/imos/lacia-system/internal/handover"
	"github.com/imos/lacia-system/internal/login"
)

// claudeHookInput is what Claude Code gives a hook on standard input; only
// the fields lacia uses.
type claudeHookInput struct {
	Event     string `json:"hook_event_name"`
	Prompt    string `json:"prompt"`
	Source    string `json:"source"`
	Tool      string `json:"tool_name"`
	AgentID   string `json:"agent_id"`
	SessionID string `json:"session_id"`
	ToolInput struct {
		Background *bool  `json:"run_in_background"`
		AgentType  string `json:"subagent_type"`
	} `json:"tool_input"`
}

// crossSession is how Claude Code puts a message from another conversation
// into this one.
const crossSession = "<cross-session-message"

var handoverID = regexp.MustCompile(`\bH[0-9a-f]{24}\b`)

// runHook is run by Claude Code for the hooks `lacia claude` sets up
// (agentcli.ClaudeSettings). It never fails the hook: a hook that fails would stop
// the conversation over something lacia only records.
func runHook(args []string) error {
	if len(args) != 1 || args[0] != "claude" {
		return errors.New("使い方: lacia hook claude（lacia claudeで起動したClaude Codeが、フックとして実行します）")
	}
	var in claudeHookInput
	data, err := io.ReadAll(io.LimitReader(os.Stdin, 4<<20))
	if err != nil || json.Unmarshal(data, &in) != nil {
		return nil
	}
	if out := claudeHook(in); out != nil {
		data, _ := json.Marshal(map[string]any{"hookSpecificOutput": out})
		fmt.Println(string(data))
	}
	return nil
}

func claudeHook(in claudeHookInput) map[string]string {
	switch in.Event {
	case "UserPromptSubmit":
		return receiveMessage(in.Prompt)
	case "SessionStart":
		// /clear gives the same conversation a new ID. What it kept and
		// was working on follows it.
		if in.Source == "clear" && apiBase() != "" {
			apiCall("POST", "/api/sessions/moved", map[string]string{}, nil)
		}
	case "PreToolUse":
		return guardClaudeDelegation(in, func() bool {
			here := me()
			return here.Known() && here.Agents[0].Kind == agentcli.Claude &&
				(agentcli.ClaudeCode{}).ImplicitAgentBackground(here.Agents[0].PID, in.SessionID)
		})
	}
	return nil
}

// A main conversation that waits for its subagent cannot receive handovers.
func guardClaudeDelegation(in claudeHookInput, implicitBackground func() bool) map[string]string {
	if in.Tool != "Agent" || in.AgentID != "" {
		return nil
	}
	reason := "メインの会話では、バックグラウンドでサブエージェントを起動します。Agentに指定欄があれば、`run_in_background: true`で呼び出してください。起動したら、これからすることを短く返事してターンを終えます。"
	switch {
	case (agentcli.ClaudeCode{}).AgentBackgroundDisabled():
		reason = "この会話は、Claude Codeのバックグラウンドの作業を無効にしています。サブエージェントの終わりを待つ間は、ほかの会話からの連絡を受け取れません。委任が必要なときは、バックグラウンドで動かせる会話を使います。"
	case in.ToolInput.Background != nil:
		if *in.ToolInput.Background {
			return nil
		}
	case !claudeWebFetch(in.ToolInput.AgentType) && implicitBackground():
		return nil
	}
	return map[string]string{"hookEventName": "PreToolUse", "permissionDecision": "deny", "permissionDecisionReason": reason}
}

func claudeWebFetch(agentType string) bool {
	// Claude Code also resolves spelling variants of the built-in agent name.
	normalized := strings.Map(func(r rune) rune {
		if r == '_' || unicode.IsSpace(r) || unicode.Is(unicode.Pd, r) {
			return -1
		}
		return unicode.ToLower(r)
	}, agentType)
	return normalized == "webfetch"
}

// receiveMessage records the receipt of a message lacia sent, as soon as it
// comes in. Only the first conversation to record it may act on it.
func receiveMessage(prompt string) map[string]string {
	if !strings.HasPrefix(prompt, crossSession) || apiBase() == "" {
		return nil
	}
	_, message, _ := strings.Cut(prompt, ">")
	if strings.HasPrefix(strings.TrimSpace(message), handover.FailureNoticeHeading) {
		return nil
	}
	id := handoverID.FindString(prompt)
	if id == "" {
		return nil
	}
	err := apiCall("PATCH", "/api/handovers/"+id, map[string]bool{"ack": true}, nil)
	var status *apiStatusError
	refused := errors.As(err, &status) && status.code < 500
	return map[string]string{"hookEventName": "UserPromptSubmit", "additionalContext": handover.ReceiptMessage(id, err, refused)}
}

// runNotifyMain is run by a Codex subagent when its work is done. A Codex
// main conversation that is waiting for input does not start a turn when
// its subagent ends; a message put into it does.
func runNotifyMain(args []string) error {
	text := strings.TrimSpace(strings.Join(args, " "))
	if text == "" {
		return errors.New("使い方: lacia notify-main \"要点\"（Codexのサブエージェントが、作業を終えたときに実行します）")
	}
	cli := agentcli.Kind(agentcli.Codex).CLI()
	identity := cli.Identify(os.Getenv)
	main, thread := identity.Session, identity.Thread
	if me := me(); !me.Known() || me.Agents[0].Kind != string(cli.Kind()) || cli.Guards().SubagentDone != agentcli.Command || main == "" || thread == "" {
		fmt.Println("Codexのサブエージェントから実行したときだけ、メインの会話へ知らせます。この会話では、何もしませんでした。")
		return nil
	}
	list, err := login.LoadList(login.ListPath(os.Getenv))
	if err != nil {
		return err
	}
	message := fmt.Sprintf("サブエージェント（%s）から: %s", caller.ShortThread(thread), text)
	command := agentcli.CodexQueue(list.CurrentCodex(os.Getenv("LACIA_LOGIN"), identity.Home), main, message)
	cmd := cli.Kind().Info().Program(command[0]).Command(context.Background(), command[1:]...)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("メインの会話へ知らせられませんでした（%s queue）: %w", command[0], err)
	}
	fmt.Println("メインの会話へ知らせました。")
	return nil
}
