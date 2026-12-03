package web

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/imos/lacia-system/internal/caller"
	"github.com/imos/lacia-system/internal/handover"
	"github.com/imos/lacia-system/internal/task"
)

var otherMacCodex = caller.Caller{Place: "local", Host: "mac", Agents: []caller.Agent{{Kind: caller.Codex, PID: 31, Session: "other-codex-thread"}}}

func addMacHandover(t *testing.T, h http.Handler, sender caller.Caller, destination, kind string) string {
	t.Helper()
	out := as(t, h, sender, "POST", "/api/handovers",
		fmt.Sprintf(`{"task":"T1001","next":%q,"kind":%q,"then":"結果を確かめてください。"}`, destination, kind))
	return out["handover"].(map[string]any)["id"].(string)
}

func dispatchMacHandover(h http.Handler, id, body string) int {
	req := httptest.NewRequest("PATCH", "/api/handovers/"+id, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer fixture-key")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec.Code
}

func TestMacHandoverWaitsForSenderAndOnlyOneClaimSucceeds(t *testing.T) {
	store, s, h, _ := setupWaits(t)
	setDestinationTestServer(s)
	as(t, h, macClaude, "POST", "/api/tasks/T1001", `{"status":"doing"}`)
	if code := status(h, macCodex, "/api/handovers", `{"task":"T1001","next":"local-codex","then":"引き継いでください。"}`); code != http.StatusBadRequest {
		t.Fatalf("another sender could hand over a task already owned by someone else: %d", code)
	}
	first := addMacHandover(t, h, macClaude, "local-codex", "")
	second := addMacHandover(t, h, macClaude, "local-codex", handover.KindHandover)
	if code := dispatchMacHandover(h, first, `{"start":"mac","place":"local","attempt":"one"}`); code != http.StatusConflict {
		t.Fatalf("start while sender is still working: %d", code)
	}
	if code := status(h, macCodex, "/api/handovers/"+first, `{"ack":true}`); code != http.StatusConflict {
		t.Fatalf("claim while sender is still working: %d", code)
	}
	as(t, h, macClaude, "POST", "/api/tasks/T1001", `{"status":"waiting"}`)
	if code := dispatchMacHandover(h, first, `{"start":"mac","place":"local","attempt":"one"}`); code != http.StatusOK {
		t.Fatalf("start after the sender stopped: %d", code)
	}
	if code := dispatchMacHandover(h, second, `{"start":"mac","place":"local","attempt":"two"}`); code != http.StatusConflict {
		t.Fatalf("another conversation could start for the same task: %d", code)
	}
	var wg sync.WaitGroup
	firstStatus, secondStatus := 0, 0
	wg.Go(func() { firstStatus = status(h, macCodex, "/api/handovers/"+first, `{"ack":true}`) })
	wg.Go(func() { secondStatus = status(h, otherMacCodex, "/api/handovers/"+second, `{"ack":true}`) })
	wg.Wait()
	winner, loser, winnerID, loserID := macCodex, otherMacCodex, first, second
	if firstStatus != http.StatusOK {
		winner, loser, winnerID, loserID = otherMacCodex, macCodex, second, first
		firstStatus, secondStatus = secondStatus, firstStatus
	}
	if firstStatus != http.StatusOK || secondStatus != http.StatusConflict {
		t.Fatalf("competing receipts: %d and %d", firstStatus, secondStatus)
	}
	as(t, h, winner, "POST", "/api/handovers/"+winnerID, `{"ack":true}`)
	got, _ := store.Get("T1001")
	if got.OwnerSession != winner.Key() || strings.Count(logOf(t, store, got.ID), "申し送り "+winnerID+" を受け取りました。") != 1 {
		t.Fatalf("claim or duplicate receipt: %+v", got)
	}
	as(t, h, winner, "POST", "/api/tasks/T1001", `{"status":"review"}`)
	if code := status(h, loser, "/api/handovers/"+loserID, `{"ack":true}`); code != http.StatusConflict {
		t.Fatalf("another receipt after the winner left Doing: %d", code)
	}
	if code := status(h, winner, "/api/handovers/"+winnerID, `{"ack":true}`); code != http.StatusConflict {
		t.Fatalf("an old receipt authorized work a second time: %d", code)
	}
}

func TestMacHandoverRecoversFromLostReceiptSave(t *testing.T) {
	store, s, h, _ := setupWaits(t)
	setDestinationTestServer(s)
	id := addMacHandover(t, h, macClaude, "local-codex", "")
	item, _ := s.Handovers.Get(id)
	// The task write succeeded, but the server stopped before the receipt write.
	if _, _, err := store.ClaimHandover("T1001", task.Owner{Label: "local-codex", Session: macCodex.Key()}, item.FromKey, "local-codex", id, item.OwnerChanges); err != nil {
		t.Fatal(err)
	}
	if code := status(h, otherMacCodex, "/api/handovers/"+id, `{"ack":true}`); code != http.StatusConflict {
		t.Fatalf("another recipient recovered someone else's claim: %d", code)
	}
	as(t, h, macCodex, "POST", "/api/handovers/"+id, `{"ack":true}`)
	item, _ = s.Handovers.Get(id)
	if item.State != handover.Acked || item.AckedKey != macCodex.Key() {
		t.Fatalf("receipt was not recovered: %+v", item)
	}
}

func TestMacHandoverRecoversWhenOnlyTaskWriteSurvives(t *testing.T) {
	store, s, h, _ := setupWaits(t)
	setDestinationTestServer(s)
	id := addMacHandover(t, h, macClaude, "local-codex", "")
	item, _ := s.Handovers.Get(id)
	taskBefore, _ := store.Get("T1001")
	history := filepath.Join(store.Root(), taskBefore.Dir, store.LogName())
	before, err := os.ReadFile(history)
	if err != nil {
		t.Fatal(err)
	}
	owner := task.Owner{Label: "local-codex", Session: macCodex.Key()}
	if _, _, err := store.ClaimHandover("T1001", owner, item.FromKey, "local-codex", id, item.OwnerChanges); err != nil {
		t.Fatal(err)
	}
	// Reproduce interruption after task.md was replaced and before its
	// receipt was appended to the history.
	if err := os.WriteFile(history, before, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := store.Reload(); err != nil {
		t.Fatal(err)
	}
	if code := status(h, otherMacCodex, "/api/handovers/"+id, `{"ack":true}`); code != http.StatusConflict {
		t.Fatalf("another conversation could repair the receipt: %d", code)
	}
	as(t, h, macCodex, "POST", "/api/handovers/"+id, `{"ack":true}`)
	as(t, h, macCodex, "POST", "/api/handovers/"+id, `{"ack":true}`)
	item, _ = s.Handovers.Get(id)
	if item.State != handover.Acked || item.AckedKey != macCodex.Key() ||
		strings.Count(logOf(t, store, "T1001"), "申し送り "+id+" を受け取りました。") != 1 {
		t.Fatalf("receipt was missing or repeated: %+v", item)
	}
}

func TestMacHandoverReturnsRetryableErrorWhenReceiptCannotBeSaved(t *testing.T) {
	_, s, h, _ := setupWaits(t)
	setDestinationTestServer(s)
	dir := t.TempDir()
	var err error
	s.Handovers, err = handover.Open(testDir(t, dir))
	if err != nil {
		t.Fatal(err)
	}
	id := addMacHandover(t, h, macClaude, "local-codex", "")
	path := filepath.Join(dir, id+".json")
	if err := os.Rename(path, path+".backup"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	if code := status(h, macCodex, "/api/handovers/"+id, `{"ack":true}`); code != http.StatusInternalServerError {
		t.Fatalf("failed receipt save did not return a retryable error: %d", code)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(path+".backup", path); err != nil {
		t.Fatal(err)
	}
	as(t, h, macCodex, "POST", "/api/handovers/"+id, `{"ack":true}`)
	item, _ := s.Handovers.Get(id)
	if item.State != handover.Acked || item.AckedKey != macCodex.Key() {
		t.Fatalf("receipt was not saved after retry: %+v", item)
	}
}

func TestMacHandoverRepairsOldReceiptWithoutTakingAnotherConversationsWork(t *testing.T) {
	store, s, h, now := setupWaits(t)
	setDestinationTestServer(s)
	id := addMacHandover(t, h, macClaude, "local-codex", "")
	as(t, h, macClaude, "POST", "/api/tasks/T1001", `{"status":"doing"}`)
	_, _, err := s.Handovers.Update(id, func(item *handover.Handover) bool {
		item.State, item.Acked, item.ClaimPending = handover.Acked, *now, true
		item.AckedKey, item.AckedLabel, item.AckedBy = macCodex.Key(), "local-codex", "local-codex"
		item.OwnerChanges = nil // The earlier format omitted the checkpoint.
		return true
	})
	if err != nil {
		t.Fatal(err)
	}
	s.TickWaits()
	got, _ := store.Get("T1001")
	item, _ := s.Handovers.Get(id)
	if got.OwnerSession != macClaude.Key() || item.ClaimPending || item.State != handover.Skipped {
		t.Fatalf("old pending receipt reassigned the task: %+v %+v", got, item)
	}
}

func TestNamedMacNoticeKeepsOwnerAndShowsDelivery(t *testing.T) {
	store, s, h, _ := setupWaits(t)
	setDestinationTestServer(s)
	as(t, h, macClaude, "POST", "/api/tasks/T1001", `{"status":"doing"}`)
	s.Sessions.Seen(macCodex)
	target, _ := s.Sessions.Seen(otherMacCodex)
	// Registry and handler use the same clock for active sessions.
	id := addMacHandover(t, h, otherMacCodex, target.Label(), handover.KindNotice)
	item, _ := s.Handovers.Get(id)
	if item.Conversation != target.Key || item.Next != "local-codex" {
		t.Fatalf("named recipient was not pinned: %+v", item)
	}
	if s.liveCondition("T1001") {
		t.Fatal("a coordination message became a condition for waiting")
	}
	_, page, _ := get(t, h, "/tasks/T1001")
	if !strings.Contains(page, "手元の端末への到着をまだ確認できていません") {
		t.Fatal("page did not show pending Mac delivery")
	}
	for _, body := range []string{`{"start":"mac","place":"local","attempt":"one"}`, `{"via":"MacのCodexが受け付けました","attempt":"one"}`} {
		if code := dispatchMacHandover(h, id, body); code != http.StatusOK {
			t.Fatalf("dispatch %s: %d", body, code)
		}
	}
	_, page, _ = get(t, h, "/tasks/T1001")
	if !strings.Contains(page, "会話の受け取りを待っています") {
		t.Fatal("page did not show dispatch")
	}
	if code := status(h, macCodex, "/api/handovers/"+id, `{"ack":true}`); code != http.StatusConflict {
		t.Fatalf("a different conversation received the notice: %d", code)
	}
	as(t, h, otherMacCodex, "POST", "/api/handovers/"+id, `{"ack":true}`)
	got, _ := store.Get("T1001")
	_, page, _ = get(t, h, "/tasks/T1001")
	if got.Status != task.Doing || got.OwnerSession != macClaude.Key() || !strings.Contains(page, target.Label()+" が受け取りました") {
		t.Fatalf("notice changed the owner or did not appear after receipt: %+v", got)
	}
}

func TestMacHandoverDispatchRetryAndNamedEnd(t *testing.T) {
	_, s, h, _ := setupWaits(t)
	setDestinationTestServer(s)
	id := addMacHandover(t, h, macClaude, "local-codex", "")
	for _, event := range []struct {
		body string
		code int
	}{
		{`{"start":"mac","place":"local","attempt":"one"}`, http.StatusOK},
		{`{"start":"mac","place":"local","attempt":"one"}`, http.StatusOK},
		{`{"start":"mac","place":"local","attempt":"two"}`, http.StatusConflict},
		{`{"end":0,"attempt":"one"}`, http.StatusOK},
		{`{"start":"mac","place":"local","attempt":"one"}`, http.StatusConflict},
		{`{"start":"mac","place":"local","attempt":"two"}`, http.StatusOK},
		{`{"via":"古い試行の報告です","attempt":"one"}`, http.StatusConflict},
		{`{"end":1,"attempt":"one"}`, http.StatusConflict},
		{`{"end":1,"attempt":"two"}`, http.StatusOK},
		{`{"start":"mac","place":"local","attempt":"three"}`, http.StatusConflict},
	} {
		if code := dispatchMacHandover(h, id, event.body); code != event.code {
			t.Fatalf("dispatch %s = %d, want %d", event.body, code, event.code)
		}
	}
	s.Sessions.Seen(macCodex)
	named := addMacHandover(t, h, macClaude, "local-codex 1", "")
	if code := dispatchMacHandover(h, named, `{"target_ended":true}`); code != http.StatusOK {
		t.Fatalf("target ended = %d", code)
	}
	// With no other conversation for the task, a new one takes it.
	item, _ := s.Handovers.Get(named)
	_, page, _ := get(t, h, "/tasks/T1001")
	if item.State != handover.Queued || item.Conversation != "" || len(item.Tried) != 1 || item.Tried[0].Result != handover.TryEnded ||
		!strings.Contains(page, "受け取る前に終わっていました）。ほかに届ける会話がないので、新しい会話を始めます。") {
		t.Fatalf("named termination not handled: %+v", item)
	}
}

func TestMessagesGoToTheMainConversationThatHasTheTask(t *testing.T) {
	_, s, h, _ := setupWaits(t)
	setDestinationTestServer(s)
	as(t, h, macCodex, "POST", "/api/tasks/T1001", `{"status":"doing"}`)
	holder, _ := s.Sessions.Get(macCodex.Key())
	for _, c := range []struct {
		from             caller.Caller
		to, next, pinned string
	}{
		{macClaude, "", "local-codex", holder.Key},
		{macClaude, "codex", "local-codex", holder.Key},
		{macClaude, "local-codex", "local-codex", holder.Key},
		// Another kind is asked for by name: it is not the holder.
		{macClaude, "claude", "local-claude", ""},
		// The holder itself writes to the other kind, as before.
		{macCodex, "", "local-claude", ""},
	} {
		item, _ := s.Handovers.Get(addMacHandover(t, h, c.from, c.to, handover.KindNotice))
		if item.Next != c.next || item.Conversation != c.pinned {
			t.Errorf("from %s to %q: next %q, conversation %q", c.from.Name(), c.to, item.Next, item.Conversation)
		}
	}
}

func TestAnUnansweredMessageGoesToTheNextConversation(t *testing.T) {
	store, s, h, now := setupWaits(t)
	setDestinationTestServer(s)
	// local-claude keeps the task, local-codex works on it, and another
	// Codex wrote in its history.
	as(t, h, otherMacCodex, "POST", "/api/tasks/T1001", `{"log":"調べました。"}`)
	as(t, h, macClaude, "POST", "/api/tasks/T1001", `{"keep":true}`)
	store.SetStatus("T1001", task.Waiting, "local-claude", "")
	window := caller.Caller{Place: "work", Host: "pod", Agents: []caller.Agent{{Kind: caller.Codex, PID: 1, Session: "window"}}}
	id := addMacHandover(t, h, window, "", handover.KindNotice)
	deliver := func(attempt string) {
		t.Helper()
		for _, body := range []string{`{"start":"mac","place":"local","attempt":"` + attempt + `"}`, `{"via":"届けました","attempt":"` + attempt + `"}`} {
			if code := dispatchMacHandover(h, id, body); code != http.StatusOK {
				t.Fatalf("%s = %d", body, code)
			}
		}
	}
	deliver("one")
	if item, _ := s.Handovers.Get(id); item.Conversation != macClaude.Key() {
		t.Fatalf("first = %+v", item)
	}
	*now = now.Add(handover.AckWithin - time.Second)
	s.tickHandovers(*now)
	if item, _ := s.Handovers.Get(id); item.Conversation != macClaude.Key() || len(item.Tried) != 0 {
		t.Fatalf("moved before three minutes: %+v", item)
	}
	*now = now.Add(time.Second)
	s.tickHandovers(*now)
	item, _ := s.Handovers.Get(id)
	if item.Conversation != otherMacCodex.Key() || item.Next != "local-codex" || item.State != handover.Queued || len(item.Tried) != 1 {
		t.Fatalf("second = %+v", item)
	}
	deliver("two")
	// The first one reads it late: it may still take it, being the first.
	// The second one is then refused.
	as(t, h, macClaude, "POST", "/api/handovers/"+id, `{"ack":true}`)
	if code := status(h, otherMacCodex, "/api/handovers/"+id, `{"ack":true}`); code != http.StatusConflict {
		t.Fatalf("a second receipt = %d", code)
	}
	if log := logOf(t, store, "T1001"); !strings.Contains(log, "local-claude（3分以内に受け取りがありませんでした）。local-codexへ届け直します。") {
		t.Errorf("log = %s", log)
	}
}
