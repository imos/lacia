package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/imos/lacia-system/internal/caller"
	"github.com/imos/lacia-system/internal/codex"
	"github.com/imos/lacia-system/internal/effect/program"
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
	ToolInput struct {
		Background bool `json:"run_in_background"`
	} `json:"tool_input"`
}

// crossSession is how Claude Code puts a message from another conversation
// into this one.
const crossSession = "<cross-session-message"

var handoverID = regexp.MustCompile(`\bH[0-9a-f]{24}\b`)

// runHook is run by Claude Code for the hooks `lacia claude` sets up
// (claudeSettings). It never fails the hook: a hook that fails would stop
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
		// A main conversation that waits for its subagent takes in no
		// message until the subagent ends.
		if in.Tool == "Agent" && in.AgentID == "" && !in.ToolInput.Background {
			return map[string]string{"hookEventName": "PreToolUse", "permissionDecision": "deny",
				"permissionDecisionReason": "メインの会話では、サブエージェントを`run_in_background: true`で起動し、終わりを待たずに、これからすることを短く返事してターンを終えます。ターンが続くあいだは、ほかの会話からの連絡がこの会話に入らないためです。"}
		}
	}
	return nil
}

// receiveMessage records the receipt of a message lacia sent, as soon as it
// comes in. Only the first conversation to record it may act on it.
func receiveMessage(prompt string) map[string]string {
	id := handoverID.FindString(prompt)
	if !strings.HasPrefix(prompt, crossSession) || id == "" || apiBase() == "" {
		return nil
	}
	text := fmt.Sprintf("%sの受け取りを記録しました。`lacia wait ack`は済んでいます。`lacia wait show %s`で内容を読んで、続けてください。", id, id)
	err := apiCall("PATCH", "/api/handovers/"+id, map[string]bool{"ack": true}, nil)
	var status *apiStatusError
	switch {
	case errors.As(err, &status) && status.code < 500:
		text = status.message
		if !strings.Contains(text, "続きを始めないでください") {
			text += "この会話では、続きを始めないでください。"
		}
	case err != nil:
		text = fmt.Sprintf("%sの受け取りを記録できませんでした（%v）。最初に`lacia wait ack %s`を実行してください。断られたら、続きを始めないでください。", id, err, id)
	}
	return map[string]string{"hookEventName": "UserPromptSubmit", "additionalContext": text}
}

// runNotifyMain is run by a Codex subagent when its work is done. A Codex
// main conversation that is waiting for input does not start a turn when
// its subagent ends; a message put into it does.
func runNotifyMain(args []string) error {
	text := strings.TrimSpace(strings.Join(args, " "))
	if text == "" {
		return errors.New("使い方: lacia notify-main \"要点\"（Codexのサブエージェントが、作業を終えたときに実行します）")
	}
	main, thread := os.Getenv("CODEX_SESSION_ID"), os.Getenv("CODEX_THREAD_ID")
	if me := me(); !me.Known() || me.Agents[0].Kind != caller.Codex || main == "" || thread == "" || main == thread {
		fmt.Println("Codexのサブエージェントから実行したときだけ、メインの会話へ知らせます。この会話では、何もしませんでした。")
		return nil
	}
	list, err := login.LoadList(login.ListPath(os.Getenv))
	if err != nil {
		return err
	}
	command := codexCommandFor(list, os.Getenv("LACIA_LOGIN"), os.Getenv("CODEX_HOME"))
	message := fmt.Sprintf("サブエージェント（%s）から: %s", caller.ShortThread(thread), text)
	cmd := program.Codex(command[0]).Command(context.Background(), append(command[1:], "queue", "--thread", main, "--message", message)...)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("メインの会話へ知らせられませんでした（%s queue）: %w", command[0], err)
	}
	fmt.Println("メインの会話へ知らせました。")
	return nil
}

// codexCommandFor finds how the Codex that runs this command was started:
// the login lacia started it with, the login that keeps its settings in
// home, the default login, or Codex as installed.
func codexCommandFor(list *login.List, name, home string) []string {
	if command, err := list.Command(name, caller.Codex); name != "" && err == nil {
		return command
	}
	for _, entry := range list.Logins {
		if home != "" && entry.CodexHome != "" && len(entry.Codex) > 0 && filepath.Clean(codex.Home(entry.CodexHome, os.Getenv)) == filepath.Clean(home) {
			return entry.Codex
		}
	}
	if _, command, err := list.DefaultCommand(caller.Codex); err == nil {
		return command
	}
	return []string{"codex"}
}
