package web

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/imos/lacia-system/internal/caller"
	"github.com/imos/lacia-system/internal/handover"
	"github.com/imos/lacia-system/internal/task"
)

const keptBody = "## ひとことで\n\n謎解きを用意します。\n\n## 次にすること\n\nわたしが続けます。\n"

func TestAKeptTaskStaysWithItsKeeper(t *testing.T) {
	store, _, h, now := setupWaits(t)
	if out := as(t, h, macClaude, "POST", "/api/tasks/T1001", `{"keep":true}`); out["changed"] != true {
		t.Fatalf("keep = %v", out)
	}
	if out := as(t, h, macClaude, "POST", "/api/tasks/T1001", `{"keep":true}`); out["changed"] != false {
		t.Fatalf("keep again = %v", out)
	}
	store.SetStatus("T1001", task.Review, "local-claude", "")
	got, _ := store.Get("T1001")
	if got.Keeper != "local-claude" || got.KeeperSession != macClaude.Key() || got.Status != task.Review {
		t.Fatalf("after the status changed = %+v", got)
	}

	// Another conversation can neither start the task nor save its text,
	// but can add to its history and its files.
	out := as(t, h, macCodex, "POST", "/api/tasks/T1001", `{"status":"doing"}`)
	if warning, _ := out["warning"].(string); out["changed"] != false || !strings.Contains(warning, "local-claudeが受け持っています") {
		t.Fatalf("doing = %v", out)
	}
	for _, doc := range []string{"task.md", "notes.md"} {
		if code, out := putDoc(h, macCodex, "/api/tasks/T1001/doc?name="+doc, keptBody); code != http.StatusConflict {
			t.Errorf("%s = %d %v", doc, code, out)
		}
	}
	if code := status(h, macCodex, "/api/tasks/T1001", `{"check":"調べる"}`); code != http.StatusBadRequest {
		t.Errorf("check = %d", code)
	}
	if code := status(h, macCodex, "/api/tasks/T1001", `{"keep":true}`); code != http.StatusBadRequest {
		t.Errorf("keep by another = %d", code)
	}
	if code := status(h, macCodex, "/api/tasks/T1001", `{"unkeep":true}`); code != http.StatusBadRequest {
		t.Errorf("unkeep by another = %d", code)
	}
	if out := as(t, h, macCodex, "POST", "/api/tasks/T1001", `{"log":"お返事が届きました。"}`); out["changed"] != true {
		t.Errorf("note = %v", out)
	}
	if code, _ := putDoc(h, macClaude, "/api/tasks/T1001/doc?name=task.md", keptBody); code != http.StatusOK {
		t.Errorf("the keeper could not save: %d", code)
	}

	// The lists and the page show it in any status, and say when the
	// conversation has gone quiet.
	for _, path := range []string{"/", "/tasks", "/tasks/T1001"} {
		if _, body, _ := get(t, h, path); !strings.Contains(body, "受け持ちlocal-claude") || strings.Contains(body, "12時間以上") {
			t.Errorf("%s does not show the keeper", path)
		}
	}
	*now = now.Add(caller.Active + time.Hour)
	for _, path := range []string{"/tasks", "/tasks/T1001"} {
		if _, body, _ := get(t, h, path); !strings.Contains(body, "12時間以上、コマンドを使っていません") {
			t.Errorf("%s does not say the keeper is quiet", path)
		}
	}

	// Claiming takes the task over, keeping included.
	as(t, h, macCodex, "POST", "/api/tasks/T1001", `{"claim":true}`)
	if got, _ = store.Get("T1001"); got.Keeper != "local-codex" || got.Owner != "local-codex" {
		t.Fatalf("after claim = %+v", got)
	}
	if log := logOf(t, store, "T1001"); !strings.Contains(log, "受け持ちもlocal-claudeからlocal-codexに替えました。") {
		t.Errorf("log = %s", log)
	}
	if rec := post(h, "/tasks/T1001/unkeep", "", nil); rec.Code != http.StatusSeeOther {
		t.Fatalf("unkeep = %d", rec.Code)
	}
	if got, _ = store.Get("T1001"); got.Keeper != "" || got.KeeperSession != "" || got.Owner != "local-codex" {
		t.Fatalf("after unkeep = %+v", got)
	}

	// Closing the task ends it too.
	as(t, h, macCodex, "POST", "/api/tasks/T1001", `{"keep":true}`)
	store.SetStatus("T1001", task.Done, "Web", "")
	if got, _ = store.Get("T1001"); got.Keeper != "" || got.KeeperSession != "" {
		t.Fatalf("after done = %+v", got)
	}
}

// A handover addressed to Claude begins a new conversation. Its receipt must
// not take the task from the one that has it, unless that one sent it.
func TestAHandoverDoesNotTakeATaskFromAThirdConversation(t *testing.T) {
	window := caller.Caller{Place: "work", Host: "pod", Agents: []caller.Agent{{Kind: caller.Codex, PID: 1, Session: "window"}}}
	newClaude := caller.Caller{Place: "local", Host: "mac", Agents: []caller.Agent{{Kind: caller.Claude, PID: 90, Session: "new"}}}
	tell := func(t *testing.T, h http.Handler, from caller.Caller, kind string) string {
		out := as(t, h, from, "POST", "/api/handovers", `{"task":"T1001","next":"claude","kind":"`+kind+`","then":"続けてください。"}`)
		return out["handover"].(map[string]any)["id"].(string)
	}

	store, s, h, _ := setupWaits(t)
	as(t, h, window, "POST", "/api/tasks/T1001", `{"status":"doing"}`)
	id := tell(t, h, window, "")
	as(t, h, macClaude, "POST", "/api/tasks/T1001", `{"claim":true}`)
	for range 2 {
		if code := status(h, newClaude, "/api/handovers/"+id, `{"ack":true}`); code != http.StatusConflict {
			t.Fatalf("ack = %d", code)
		}
	}
	got, _ := store.Get("T1001")
	item, _ := s.Handovers.Get(id)
	if got.Owner != "local-claude" || got.OwnerSession != macClaude.Key() || item.State != handover.Skipped || item.ClaimPending {
		t.Fatalf("task = %+v, handover = %+v", got, item)
	}
	if log := logOf(t, store, "T1001"); !strings.Contains(log, "を見送りました。別の会話が受け持っている") || strings.Contains(log, "申し送り "+id+" を受け取りました。") {
		t.Errorf("log = %s", log)
	}

	// A kept task is not handed over by others at all; a notice still goes.
	as(t, h, macClaude, "POST", "/api/tasks/T1001", `{"keep":true}`)
	store.SetStatus("T1001", task.Review, "local-claude", "")
	for _, next := range []string{"claude", "local-codex"} {
		if code := status(h, window, "/api/handovers", `{"task":"T1001","next":"`+next+`","then":"続けてください。"}`); code != http.StatusBadRequest {
			t.Errorf("tell %s = %d", next, code)
		}
	}
	// The notice goes to the keeper, and only the keeper receives it.
	id = tell(t, h, window, handover.KindNotice)
	if code := status(h, newClaude, "/api/handovers/"+id, `{"ack":true}`); code != http.StatusConflict {
		t.Fatalf("another conversation received the keeper's notice: %d", code)
	}
	as(t, h, macClaude, "POST", "/api/handovers/"+id, `{"ack":true}`)
	if got, _ = store.Get("T1001"); got.Keeper != "local-claude" || got.Status != task.Review {
		t.Fatalf("after the notice = %+v", got)
	}

	// The keeper itself can hand the task on.
	id = tell(t, h, macClaude, "")
	as(t, h, newClaude, "POST", "/api/handovers/"+id, `{"ack":true}`)
	if got, _ = store.Get("T1001"); got.KeeperSession != newClaude.Key() || got.OwnerSession != newClaude.Key() {
		t.Fatalf("after the keeper's handover = %+v", got)
	}
}

func TestATaskStaysWithTheConversationAfterClear(t *testing.T) {
	store, s, h, _ := setupWaits(t)
	s.Sessions.Seen(otherMacCodex)
	as(t, h, macClaude, "POST", "/api/tasks/T1001", `{"keep":true}`)
	as(t, h, macClaude, "POST", "/api/tasks/T1001", `{"status":"doing"}`)
	// /clear: the same process, a new session ID.
	cleared := macClaude
	cleared.Agents = []caller.Agent{{Kind: caller.Claude, PID: 20, Session: "s-2"}}
	out := as(t, h, cleared, "POST", "/api/sessions/moved", `{}`)
	got, _ := store.Get("T1001")
	if out["label"] != "local-claude" || got.KeeperSession != cleared.Key() || got.OwnerSession != cleared.Key() || got.Owner != "local-claude" {
		t.Fatalf("moved = %v, task = %+v", out, got)
	}
	if _, ok := s.Sessions.Get(macClaude.Key()); ok {
		t.Fatal("the old session is still listed")
	}
	// Another process is another conversation.
	other := caller.Caller{Place: "local", Host: "mac", Agents: []caller.Agent{{Kind: caller.Claude, PID: 21, Session: "s-3"}}}
	if out := as(t, h, other, "POST", "/api/sessions/moved", `{}`); len(out["tasks"].([]any)) != 0 || out["label"] != "local-claude 2" {
		t.Fatalf("another process = %v", out)
	}
}
