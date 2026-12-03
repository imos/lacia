package agent

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/imos/lacia-system/internal/agentcli"
	"github.com/imos/lacia-system/internal/caller"
	"github.com/imos/lacia-system/internal/effect/program"
	"github.com/imos/lacia-system/internal/handover"
	"github.com/imos/lacia-system/internal/web"
)

func TestSubagentRefusalAndSenderNotificationSurviveLostResponses(t *testing.T) {
	store, waits, handovers, _ := server(t)
	taskID := store.List()[0].ID
	dir := t.TempDir()
	logs := testDir(t, dir)
	reg := caller.NewRegistry()
	observe := func(thread string) caller.Session {
		s, _ := reg.Seen(caller.Caller{Place: "local", Host: "mac", Dir: dir, Agents: []caller.Agent{{Kind: caller.Codex, PID: 30, Session: thread}}})
		return s
	}
	sender, legacy := observe("main"), observe("legacy-child")
	h, err := (&web.Server{Store: store, Waits: waits, Handovers: handovers, Place: "work", Sessions: reg}).Handler()
	if err != nil {
		t.Fatal(err)
	}
	item, _, err := handovers.Add(handover.Handover{TaskID: taskID, Kind: handover.KindNotice, From: sender.Label(), FromKey: sender.Key,
		Next: "local-codex", Conversation: legacy.Key, ConversationLabel: legacy.Label(), Then: "元の依頼はこの通知に載せません。"})
	if err != nil {
		t.Fatal(err)
	}
	var rejectedReply, notifiedReply atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPatch {
			h.ServeHTTP(w, r)
			return
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, r)
		var saved handover.Handover
		if rec.Code == http.StatusOK {
			if err := json.Unmarshal(rec.Body.Bytes(), &saved); err != nil {
				t.Error(err)
			}
		}
		switch {
		case saved.State == handover.Failed && !rejectedReply.Swap(true):
			dropReply(t, w)
		case saved.State == handover.Notified && !notifiedReply.Swap(true):
			dropReply(t, w)
		default:
			w.WriteHeader(rec.Code)
			w.Write(rec.Body.Bytes())
		}
	}))
	defer srv.Close()
	var queued []string
	watcher := func() *Watcher {
		return &Watcher{Base: func() string { return srv.URL }, Client: srv.Client(), Host: "mac", Dir: dir, Logs: logs, LogDir: "waits",
			Alive: func(int) bool { return true }, Logins: codexLogins(agentcli.Login{Command: []string{"codex"}}),
			Exec: func(_ context.Context, _ program.Program, args ...string) (string, string, int, error) {
				if len(args) != 5 || args[0] != "queue" || args[1] != "--thread" || args[3] != "--message" {
					t.Errorf("unexpected command: %q", args)
					return "", "", 1, nil
				}
				queued = append(queued, args[2])
				if args[2] == "legacy-child" {
					return "", "Error: failed to queue session message: thread/queue/add failed: direct app-server input is not allowed for unloaded spawned sub-agents (code -32600)", 1, nil
				}
				if !strings.Contains(args[4], "lacia wait show "+item.ID) || !strings.Contains(args[4], "配達できませんでした") || strings.Contains(args[4], item.Then) {
					t.Errorf("failure message = %q", args[4])
				}
				return "queued", "", 0, nil
			}}
	}
	for range 3 {
		w := watcher()
		w.Tick(context.Background())
		w.Stop()
	}
	if !slices.Equal(queued, []string{"legacy-child", "main"}) || !rejectedReply.Load() || !notifiedReply.Load() {
		t.Fatalf("calls = %v; lost replies = %v/%v", queued, rejectedReply.Load(), notifiedReply.Load())
	}
}
