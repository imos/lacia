package agent

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/imos/lacia-system/internal/agentcli"
	"github.com/imos/lacia-system/internal/effect/program"
	"github.com/imos/lacia-system/internal/handover"
)

func TestDedicatedHandoverRecoversItsReservationAfterRestart(t *testing.T) {
	t.Setenv("CODEX_THREAD_ID", "old-codex")
	t.Setenv("CLAUDE_CODE_SESSION_ID", "old-claude")
	ctx := context.Background()
	dir := t.TempDir()
	logs := testDir(t, dir)
	var mu sync.Mutex
	item := handover.Handover{ID: "H123", TaskID: "T1", Next: "local-codex", State: handover.Queued, From: "work-codex", Then: "依頼です。"}
	var reservations []string
	var ends []string
	srv := httptest.NewServer(http.HandlerFunc(func(out http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch r.Method + " " + r.URL.Path {
		case "GET /api/waits":
			json.NewEncoder(out).Encode([]any{})
		case "GET /api/handovers":
			json.NewEncoder(out).Encode([]handover.Handover{item})
		case "PATCH /api/handovers/H123":
			var in struct {
				Start, Attempt, Via string
				End                 *int
			}
			json.NewDecoder(r.Body).Decode(&in)
			switch {
			case in.Start != "":
				reservations = append(reservations, in.Attempt)
				if item.Attempt == "" {
					item.Attempt, item.State = in.Attempt, handover.Delivered
					dropReply(t, out)
					return
				}
			case in.Via != "":
				item.Via = in.Via
			case in.End != nil:
				ends = append(ends, in.Attempt)
				if len(ends) == 1 {
					dropReply(t, out)
					return
				}
			}
			if in.Attempt != item.Attempt || in.Attempt == "" {
				t.Errorf("attempt changed from %q to %q", item.Attempt, in.Attempt)
			}
			json.NewEncoder(out).Encode(item)
		default:
			t.Errorf("unexpected call: %s %s", r.Method, r.URL.Path)
			http.NotFound(out, r)
		}
	}))
	defer srv.Close()
	watcher := func() *Watcher {
		return &Watcher{Base: func() string { return srv.URL }, Client: srv.Client(), Host: "mac", Dir: dir, Logs: logs, LogDir: "waits", Logins: codexLogins(agentcli.Login{Command: []string{"sh", "-c",
			`printf '%s:%s\n' "${CODEX_THREAD_ID:-}" "${CLAUDE_CODE_SESSION_ID:-}" >> started; cat > prompt`}})}
	}
	w := watcher()
	w.Tick(ctx) // the server received the reservation but the response was lost
	w.Stop()
	if _, err := os.Stat(filepath.Join(dir, "started")); !os.IsNotExist(err) {
		t.Fatalf("conversation started without a reservation response: %v", err)
	}
	w = watcher()
	w.Tick(ctx) // the restarted watcher retries the same reservation and launches once
	waitForDelivery(t, w, "H123")
	w.Stop()
	w = watcher()
	defer w.Stop()
	w.Tick(ctx) // the next restart retries only the missing end report
	data, err := os.ReadFile(filepath.Join(dir, "started"))
	if err != nil || string(data) != ":\n" {
		t.Fatalf("new conversation count or inherited session IDs: %q, %v", data, err)
	}
	prompt, err := os.ReadFile(filepath.Join(dir, "prompt"))
	if err != nil || !strings.Contains(string(prompt), "lacia wait ack H123") || !strings.Contains(string(prompt), "同じ会話で同じ受け取りを再試行") {
		t.Fatalf("new conversation prompt: %q, %v", prompt, err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(reservations) != 2 || len(ends) != 2 || reservations[0] != reservations[1] || ends[0] != ends[1] || ends[0] != reservations[0] || item.Via == "" {
		t.Fatalf("reservations=%v end reports=%v via=%q", reservations, ends, item.Via)
	}
}

func dropReply(t *testing.T, out http.ResponseWriter) {
	t.Helper()
	conn, _, err := out.(http.Hijacker).Hijack()
	if err != nil {
		t.Error(err)
		return
	}
	conn.Close()
}

func waitForDelivery(t *testing.T, w *Watcher, id string) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); {
		w.mu.Lock()
		running := w.running[id]
		w.mu.Unlock()
		if !running {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("delivery did not finish")
}

func TestNamedNoticeQueuesForItsThreadOnlyAndFlagsItsExit(t *testing.T) {
	ctx := context.Background()
	var queued atomic.Bool
	var ended atomic.Int32
	rows := []map[string]any{
		{"key": "recent", "label": "local-codex 2", "active": true, "caller": map[string]any{"place": "local", "host": "mac", "dir": "/tasks", "agents": []map[string]any{{"kind": "codex", "pid": 22, "session": "recent", "codex_home": "/work"}}}},
		{"key": "named", "label": "local-codex", "active": true, "caller": map[string]any{"place": "local", "host": "mac", "dir": "/tasks", "agents": []map[string]any{{"kind": "codex", "pid": 11, "session": "named", "codex_home": "/work"}}}},
	}
	srv := httptest.NewServer(http.HandlerFunc(func(out http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET /api/waits":
			json.NewEncoder(out).Encode([]any{})
		case "GET /api/sessions":
			json.NewEncoder(out).Encode(rows)
		case "GET /api/handovers":
			state := handover.Queued
			if queued.Load() {
				state = handover.Delivered
			}
			json.NewEncoder(out).Encode([]handover.Handover{{ID: "H123", TaskID: "T1", From: "local-codex", Next: "local-codex", State: state, Conversation: "named", Kind: handover.KindNotice}})
		case "PATCH /api/handovers/H123":
			var in map[string]any
			json.NewDecoder(r.Body).Decode(&in)
			if in["via"] != nil {
				queued.Store(true)
			}
			if in["target_ended"] == true {
				ended.Add(1)
			}
			json.NewEncoder(out).Encode(map[string]any{})
		default:
			t.Errorf("unexpected call: %s %s", r.Method, r.URL.Path)
			http.NotFound(out, r)
		}
	}))
	defer srv.Close()
	var calls [][]string
	namedAlive := true
	t.Setenv("LACIA_USER", "持ち主さん")
	w := &Watcher{Base: func() string { return srv.URL }, Client: srv.Client(), Host: "mac", Dir: "/tasks",
		Logins: codexLogins(agentcli.Login{Home: "/work", Command: []string{"codex-work", "--flag", "value"}}),
		Alive:  func(pid int) bool { return pid == 22 || namedAlive },
		Exec: func(_ context.Context, p program.Program, args ...string) (string, string, int, error) {
			calls = append(calls, append([]string{p.Name()}, args...))
			return "queued", "", 0, nil
		}}
	defer w.Stop()
	w.Tick(ctx)
	w.Tick(ctx)
	message := strings.ReplaceAll(queuedNoticeText, "H1", "H123")
	want := []string{"codex-work", "--flag", "value", "queue", "--thread", "named", "--message", message}
	if len(calls) != 1 || !slices.Equal(calls[0], want) {
		t.Fatalf("calls = %q; want %q", calls, want)
	}
	namedAlive = false
	w.Tick(ctx)
	if ended.Load() != 1 || len(calls) != 1 {
		t.Fatalf("target exit reports=%d calls=%v", ended.Load(), calls)
	}
}

func TestANoticeGoesIntoTheRunningClaudeConversation(t *testing.T) {
	t.Run("legacy default directory", func(t *testing.T) { testClaudeNotice(t, false) })
	t.Run("custom destination and default sender", func(t *testing.T) { testClaudeNotice(t, true) })
}

func testClaudeNotice(t *testing.T, custom bool) {
	ctx := context.Background()
	var via atomic.Value
	var ended atomic.Int32
	fallback := t.TempDir()
	agent := map[string]any{"kind": "claude", "pid": 70, "session": "s-7"}
	dir := fallback
	if custom {
		dir = filepath.Join(t.TempDir(), "settings with an arbitrary name")
		agent["codex_home"], agent["login"] = dir, "claude-another-login"
		writeClaudeDeliverySession(t, fallback, "s-7", "/tmp/wrong.sock")
	}
	writeClaudeDeliverySession(t, dir, "s-7", "/tmp/cc-socks/70.sock")
	rows := []map[string]any{
		{"key": "main", "label": "local-claude 7", "active": true, "caller": map[string]any{"place": "local", "host": "mac", "dir": "/tasks", "agents": []map[string]any{agent}}},
	}
	srv := httptest.NewServer(http.HandlerFunc(func(out http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET /api/waits":
			json.NewEncoder(out).Encode([]any{})
		case "GET /api/sessions":
			json.NewEncoder(out).Encode(rows)
		case "GET /api/handovers":
			state := handover.Queued
			if via.Load() != nil {
				state = handover.Delivered
			}
			json.NewEncoder(out).Encode([]handover.Handover{{ID: "H123456789012345678901234", TaskID: "T1", From: "local-codex", Next: "local-claude", State: state, Conversation: "main", Kind: handover.KindNotice}})
		case "PATCH /api/handovers/H123456789012345678901234":
			var in map[string]any
			json.NewDecoder(r.Body).Decode(&in)
			if v, ok := in["via"].(string); ok {
				via.Store(v)
			}
			if in["target_ended"] == true {
				ended.Add(1)
			}
			json.NewEncoder(out).Encode(map[string]any{})
		default:
			t.Errorf("unexpected call: %s %s", r.Method, r.URL.Path)
			http.NotFound(out, r)
		}
	}))
	defer srv.Close()
	var mu sync.Mutex
	var calls [][]string
	t.Setenv("LACIA_USER", "持ち主さん")
	alive := true
	w := &Watcher{Base: func() string { return srv.URL }, Client: srv.Client(), Host: "mac", Dir: "/tasks", ClaudeDir: fallback,
		Logins: claudeLogins("claude", "--settings", "sender-settings"), Alive: func(pid int) bool { return pid == 70 && alive },
		Exec: func(_ context.Context, p program.Program, args ...string) (string, string, int, error) {
			mu.Lock()
			defer mu.Unlock()
			calls = append(calls, append([]string{p.Name()}, args...))
			return `{"success":true,"message":"in that session's inbox"}`, "", 0, nil
		}}
	defer w.Stop()
	w.Tick(ctx)
	w.Tick(ctx)
	message := strings.ReplaceAll(queuedNoticeText, "H1", "H123456789012345678901234")
	prompt := `Call the SendMessage tool exactly once, with to set to the exact string "uds:/tmp/cc-socks/70.sock" and message set to the text between the lines below. Do not call ListAgents. Report the SendMessage result verbatim.` + "\n---\n" + message + "\n---"
	want := []string{"claude", "--settings", "sender-settings", "-p", "--model", "haiku", "--permission-mode", "auto", prompt}
	if len(calls) != 1 || !slices.Equal(calls[0], want) {
		t.Fatalf("calls = %q; want %q", calls, want)
	}
	if v, _ := via.Load().(string); !strings.Contains(v, "local-claude 7") {
		t.Fatalf("via = %q", v)
	}
	if custom {
		// A PID reused by another Claude must not receive the old notice.
		writeClaudeDeliverySession(t, dir, "other-session", "/tmp/reused.sock")
	} else {
		alive = false
	}
	w.Tick(ctx)
	if ended.Load() != 1 || len(calls) != 1 {
		t.Fatalf("ended = %d, calls = %q", ended.Load(), calls)
	}
}

func writeClaudeDeliverySession(t *testing.T, dir, session, socket string) {
	t.Helper()
	dir = filepath.Join(dir, "sessions")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(map[string]any{"pid": 70, "sessionId": session, "messagingSocketPath": socket})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "70.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
}
