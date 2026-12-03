package web

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/imos/lacia-system/internal/caller"
	"github.com/imos/lacia-system/internal/handover"
	"github.com/imos/lacia-system/internal/task"
)

func TestKnownCodexChildCannotBeChosenAsHandoverDestination(t *testing.T) {
	_, s, h, now := setupWaits(t)
	setDestinationTestServer(s)
	s.Sessions.Now = s.Now
	parent := caller.Caller{Place: "local", Host: "mac", Agents: []caller.Agent{{Kind: caller.Codex, PID: 30, Session: "parent"}}}
	legacy, _ := s.Sessions.Seen(macCodex)
	independent := caller.Caller{Place: "local", Host: "mac", Agents: []caller.Agent{{Kind: caller.Codex, PID: 30, Session: "independent"}}}
	other, _ := s.Sessions.Seen(independent)
	old := addMacHandover(t, h, macClaude, fmt.Sprintf("local-codex %d", legacy.Number), handover.KindNotice)
	parent.Agents[0].Thread = macCodex.Agents[0].Session
	main, _ := s.Sessions.Seen(parent)

	_, list, _ := get(t, h, "/api/sessions")
	if strings.Contains(list, legacy.Key) || !strings.Contains(list, main.Key) || !strings.Contains(list, other.Key) {
		t.Fatalf("unexpected candidates: %s", list)
	}
	req := httptest.NewRequest("POST", "/api/handovers", strings.NewReader(fmt.Sprintf(`{"task":"T1001","next":"local-codex %d","then":"確かめてください。"}`, legacy.Number)))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "lacia whoで別の宛先を選んでください") {
		t.Fatalf("known child accepted: %d %s", rec.Code, rec.Body.String())
	}
	addMacHandover(t, h, macClaude, fmt.Sprintf("local-codex %d", other.Number), handover.KindNotice)
	s.tickHandovers(*now)
	stopped, _ := s.Handovers.Get(old)
	if stopped.State != handover.Failed || stopped.Attempts != 0 {
		t.Fatalf("old queued message = %+v", stopped)
	}
}

func TestSubagentRejectionClosesAndNotifiesTheExactSender(t *testing.T) {
	store, s, h, now := setupWaits(t)
	setDestinationTestServer(s)
	s.Sessions.Now = s.Now
	persisted := testDir(t, t.TempDir())
	open := func() *handover.Store {
		t.Helper()
		items, err := handover.Open(persisted)
		if err != nil {
			t.Fatal(err)
		}
		items.Now = s.Now
		return items
	}
	s.Handovers = open()
	s.Sessions.Seen(macCodex)
	as(t, h, macClaude, "POST", "/api/tasks/T1001", `{"status":"doing"}`)
	id := addMacHandover(t, h, macClaude, "local-codex 1", handover.KindNotice)
	report := func(id, body string, want int) {
		t.Helper()
		if got := dispatchMacHandover(h, id, body); got != want {
			t.Fatalf("report %s got HTTP %d, want %d", body, got, want)
		}
	}
	report(id, `{"start":"mac","place":"local","attempt":"one"}`, http.StatusOK)
	rejection := `{"end":1,"attempt":"one","rejected_subagent":true}`
	report(id, `{"end":1,"attempt":"old","rejected_subagent":true}`, http.StatusConflict)
	report(id, rejection, http.StatusOK)
	report(id, rejection, http.StatusOK)
	report(id, `{"start":"mac","place":"local","attempt":"two"}`, http.StatusConflict)
	item, _ := s.Handovers.Get(id)
	if item.State != handover.Failed || item.Attempts != 1 || !item.Acked.IsZero() || !item.DeliveredAt.IsZero() {
		t.Fatalf("failed handover = %+v", item)
	}
	_, ordinary, _ := get(t, h, "/api/handovers?task=T1001")
	_, all, _ := get(t, h, "/api/handovers?task=T1001&all=1")
	if strings.Contains(ordinary, `"id":"`+id+`"`) || !strings.Contains(all, `"id":"`+id+`"`) {
		t.Fatalf("ordinary = %s, all = %s", ordinary, all)
	}
	notices := func() []handover.Handover {
		return s.Handovers.List(func(h handover.Handover) bool { return h.FailureFor == id })
	}
	got := notices()
	if len(got) != 1 || got[0].Conversation != macClaude.Key() || got[0].Next != "local-claude" || strings.Contains(got[0].Then, item.Then) {
		t.Fatalf("notices = %+v", got)
	}
	notice := got[0]
	message := handover.QueueMessage(notice, "試験担当")
	if !strings.Contains(message, "受け取りの記録は不要です。") || !strings.Contains(message, "lacia wait show "+id) {
		t.Fatalf("failure notice offered the wrong next step: %s", message)
	}
	report(notice.ID, `{"start":"mac","place":"local","attempt":"notice"}`, http.StatusOK)
	report(notice.ID, `{"via":"指定した会話に届けました。","attempt":"notice"}`, http.StatusOK)
	// Recover after the notice and history were saved but before the final marker.
	if _, _, err := s.Handovers.Update(id, func(h *handover.Handover) bool {
		h.FailureHandled = false
		return true
	}); err != nil {
		t.Fatal(err)
	}
	s.Handovers = open()
	*now = now.Add(handover.AckWithin)
	s.tickHandovers(*now)
	report(id, rejection, http.StatusOK)
	if got := notices(); len(got) != 1 || got[0].ID != notice.ID || got[0].State != handover.Notified || !got[0].Acked.IsZero() {
		t.Fatalf("reopened notice = %+v", got)
	}
	taskAfter, _ := store.Get("T1001")
	if taskAfter.OwnerSession != macClaude.Key() || taskAfter.Status != task.Doing || strings.Count(logOf(t, store, "T1001"), item.StatusText()) != 1 {
		t.Fatalf("recovery changed owner or repeated the failure: %+v", taskAfter)
	}
}

func TestFailureNoticeDoesNotMoveWhenTheSenderEnds(t *testing.T) {
	_, s, h, now := setupWaits(t)
	setDestinationTestServer(s)
	s.Sessions.Now = s.Now
	s.Sessions.Seen(macCodex)
	id := addMacHandover(t, h, macClaude, "local-codex 1", handover.KindNotice)
	dispatchMacHandover(h, id, `{"start":"mac","place":"local","attempt":"one"}`)
	dispatchMacHandover(h, id, `{"end":1,"attempt":"one","rejected_subagent":true}`)
	items := s.Handovers.List(func(h handover.Handover) bool { return h.FailureFor != "" })
	if len(items) != 1 {
		t.Fatalf("notifications = %+v", items)
	}
	if got := dispatchMacHandover(h, items[0].ID, `{"target_ended":true}`); got != http.StatusOK {
		t.Fatalf("ended = %d", got)
	}
	*now = now.Add(handover.StartWithin)
	s.tickHandovers(*now)
	if notice, _ := s.Handovers.Get(items[0].ID); !notice.Closed() || notice.Conversation != macClaude.Key() || len(notice.Tried) != 0 {
		t.Fatalf("closed sender redirected: %+v", notice)
	}
}
