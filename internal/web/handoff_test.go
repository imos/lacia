package web

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/imos/lacia-system/internal/caller"
	"github.com/imos/lacia-system/internal/handover"
	"github.com/imos/lacia-system/internal/request"
	"github.com/imos/lacia-system/internal/task"
)

func setupHandoff(t *testing.T) (*task.Store, *Server, http.Handler, *time.Time, func(id, to, text string) (int, handoffReply)) {
	t.Helper()
	store, s, h, now := setupWaits(t)
	var err error
	if s.Requests, err = request.Open(testDir(t, t.TempDir())); err != nil {
		t.Fatal(err)
	}
	sent, err := request.Open(testDir(t, t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	s.Peer = &Peer{Sent: sent}
	if _, _, err := sent.Add(request.Request{ID: "m-told0001", TaskID: "T1001", Text: "お返事があれば引き継いでください。"}); err != nil {
		t.Fatal(err)
	}
	return store, s, h, now, func(id, to, text string) (int, handoffReply) {
		body, _ := json.Marshal(map[string]string{"id": id, "title": "お返事を伝える", "text": text, "from": "Xさん", "task": to})
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("POST", "/api/handoffs", strings.NewReader(string(body))))
		var out handoffReply
		json.Unmarshal(rec.Body.Bytes(), &out)
		return rec.Code, out
	}
}

// With --task, a handoff joins the history of the task and is told to the
// conversation that keeps it. No task is made, and no status changes.
func TestAHandoffCanJoinTheTaskItBelongsTo(t *testing.T) {
	store, s, h, now, send := setupHandoff(t)
	as(t, h, macClaude, "POST", "/api/tasks/T1001", `{"keep":true}`)
	store.SetStatus("T1001", task.Review, "local-claude", "")
	before := len(store.List())

	for range 2 { // sent again, it is taken once
		if code, got := send("h-joined01", "t1001", "氷の中の手紙にしたい。"); code >= 300 || got.TaskID != "T1001" {
			t.Fatalf("handoff = %d %+v", code, got)
		}
	}
	log := logOf(t, store, "T1001")
	if strings.Count(log, "氷の中の手紙にしたい。") != 1 || !strings.Contains(log, "Xさんから「お返事を伝える」という依頼がありました。") {
		t.Errorf("log = %s", log)
	}
	notices := s.Handovers.List(func(h handover.Handover) bool { return h.TaskID == "T1001" })
	if len(notices) != 1 || !notices[0].IsNotice() || notices[0].Next != "local-claude" || !strings.Contains(notices[0].Then, "オーナーさんの指示ではありません") {
		t.Fatalf("notices = %+v", notices)
	}
	if s.Requests.Pending() != 0 {
		t.Error("the main conversation was asked as well")
	}
	if got, _ := store.Get("T1001"); got.Status != task.Review || got.Keeper != "local-claude" || len(store.List()) != before {
		t.Errorf("task = %+v", got)
	}
	if code, body, _ := get(t, h, "/api/handoffs/h-joined01"); code != 200 || !strings.Contains(body, `"task_id":"T1001"`) {
		t.Errorf("status = %d %s", code, body)
	}

	// A keeper that went quiet is not waited for.
	*now = now.Add(caller.Active + time.Hour)
	if code, _ := send("h-joined02", "T1001", "迷路を大きくしたい。"); code != http.StatusCreated {
		t.Fatalf("handoff = %d", code)
	}
	asked, _ := s.Requests.Get("handoff-h-joined02")
	if asked.Status != request.Queued || asked.StatusPolicy != request.KeepStatus || asked.TaskID != "T1001" {
		t.Errorf("request = %+v", asked)
	}
	if got, _ := store.Get("T1001"); got.Status != task.Review {
		t.Errorf("status = %s", got.Status)
	}
	if code, _ := send("h-joined03", "T1001", strings.Repeat("あ", handoffTextLimit)); code != http.StatusBadRequest {
		t.Errorf("a long text = %d", code)
	}
}

// The door checks no sender, so a handoff can name only an open task that
// a message to the chat side was about.
func TestAHandoffCannotJoinOtherTasks(t *testing.T) {
	store, s, _, _, send := setupHandoff(t)
	s.Peer.Sent.Add(request.Request{ID: "m-failed01", TaskID: "T1002", Text: "届かなかった伝言です。"})
	s.Peer.Sent.Resolve("m-failed01", request.Failed, "", "つながりませんでした", false)
	store.SetStatus("T1001", task.Done, "Web", "")
	for i, to := range []string{"T1001", "T1002", "T9999", "../x", ""} {
		code, got := send("h-other000"+string(rune('0'+i)), to, "別の内容です。")
		if code != http.StatusCreated || got.TaskID == "T1001" || got.TaskID == "T1002" || got.TaskID == "" {
			t.Errorf("%q = %d %+v", to, code, got)
		}
	}
	for _, id := range []string{"T1001", "T1002"} {
		if strings.Contains(logOf(t, store, id), "別の内容です。") {
			t.Errorf("%s was written to", id)
		}
	}
}
