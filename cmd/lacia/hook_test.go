package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/imos/lacia-system/internal/login"
)

func TestTheClaudeHook(t *testing.T) {
	var calls []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		calls = append(calls, r.Method+" "+r.URL.Path+" "+string(body))
		if strings.HasSuffix(r.URL.Path, "/H000000000000000000000002") {
			w.WriteHeader(http.StatusConflict)
			io.WriteString(w, `{"error":"連絡 H000000000000000000000002は、すでにlocal-codexが受け取りました。この会話では、続きを始めないでください。"}`)
			return
		}
		io.WriteString(w, `{}`)
	}))
	defer srv.Close()
	t.Setenv("LACIA_API", srv.URL)

	message := func(id string) claudeHookInput {
		return claudeHookInput{Event: "UserPromptSubmit", Prompt: "<cross-session-message from=\"uds:/tmp/x.sock\">\nタスクT1について、連絡（" + id + "）が届きました。\n</cross-session-message>"}
	}
	if out := claudeHook(message("H000000000000000000000001")); !strings.Contains(out["additionalContext"], "受け取りを記録しました") {
		t.Errorf("received = %v", out)
	}
	if out := claudeHook(message("H000000000000000000000002")); !strings.Contains(out["additionalContext"], "続きを始めないでください") {
		t.Errorf("refused = %v", out)
	}
	// What the user types is not a message, even with an ID in it.
	if out := claudeHook(claudeHookInput{Event: "UserPromptSubmit", Prompt: "H000000000000000000000003 を見て"}); out != nil {
		t.Errorf("typed = %v", out)
	}
	claudeHook(claudeHookInput{Event: "SessionStart", Source: "clear"})
	claudeHook(claudeHookInput{Event: "SessionStart", Source: "startup"})
	want := []string{`PATCH /api/handovers/H000000000000000000000001 {"ack":true}`, `PATCH /api/handovers/H000000000000000000000002 {"ack":true}`, `POST /api/sessions/moved {}`}
	if strings.Join(calls, "\n") != strings.Join(want, "\n") {
		t.Errorf("calls = %q", calls)
	}

	wait := claudeHookInput{Event: "PreToolUse", Tool: "Agent"}
	if out := claudeHook(wait); out["permissionDecision"] != "deny" {
		t.Errorf("a main conversation waiting for its subagent = %v", out)
	}
	background := wait
	background.ToolInput.Background = true
	inside := wait
	inside.AgentID = "a1"
	if claudeHook(background) != nil || claudeHook(inside) != nil {
		t.Error("refused a subagent in the background, or one started by a subagent")
	}
}

func TestNotifyMainUsesTheLoginOfItsCodex(t *testing.T) {
	list := &login.List{Default: "work", Logins: map[string]login.Entry{
		"work":     {Codex: []string{"codex-work"}, CodexHome: "/u/.codex-work"},
		"personal": {Codex: []string{"codex-personal"}, CodexHome: "/u/.codex-personal"},
	}}
	for _, c := range []struct{ name, home, want string }{
		{"personal", "", "codex-personal"},
		{"", "/u/.codex-personal/", "codex-personal"},
		{"", "/elsewhere", "codex-work"},
	} {
		if got := codexCommandFor(list, c.name, c.home); strings.Join(got, " ") != c.want {
			t.Errorf("%q %q: %v", c.name, c.home, got)
		}
	}
	if got := codexCommandFor(&login.List{}, "", ""); got[0] != "codex" {
		t.Errorf("no list: %v", got)
	}
	t.Setenv("CODEX_SESSION_ID", "main")
	t.Setenv("CODEX_THREAD_ID", "main")
	if err := runNotifyMain([]string{"終わりました"}); err != nil {
		t.Errorf("from the main conversation: %v", err)
	}
}
