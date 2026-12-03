package web

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/imos/lacia-system/internal/handover"
	"github.com/imos/lacia-system/internal/task"
)

func TestTaskPageHandoverPlacement(t *testing.T) {
	for _, tc := range []struct {
		name  string
		item  handover.Handover
		next  bool
		upper bool
	}{
		{name: "queued", item: handover.Handover{State: handover.Queued}, upper: true},
		{name: "delivered", item: handover.Handover{State: handover.Delivered, DeliveredAt: time.Now()}, upper: true},
		{name: "late", item: handover.Handover{State: handover.ToldDelivered, Told: time.Now()}, upper: true},
		{name: "failed before receipt", item: handover.Handover{State: handover.Delivered, Ended: time.Now(), ExitCode: 1}, upper: true},
		{name: "expired", item: handover.Handover{State: handover.Skipped, Told: time.Now(), OwnerAction: "新しい宛先を指定してください。"}, upper: true},
		{name: "destination ended", item: handover.Handover{State: handover.Skipped, Told: time.Now(), TargetEnded: time.Now()}, upper: true},
		{name: "superseded expiry", item: handover.Handover{State: handover.Skipped, Told: time.Now()}, next: true},
		{name: "receipt pending claim", item: handover.Handover{State: handover.Acked, ClaimPending: true}, upper: true},
		{name: "received handover", item: handover.Handover{State: handover.Acked}},
		{name: "received notice", item: handover.Handover{State: handover.Acked, Kind: handover.KindNotice}},
		{name: "undelivered notice", item: handover.Handover{State: handover.Queued, Kind: handover.KindNotice}},
		{name: "delivered notice", item: handover.Handover{State: handover.Delivered, Kind: handover.KindNotice}},
		{name: "notice expired", item: handover.Handover{State: handover.Skipped, Kind: handover.KindNotice, Told: time.Now()}},
		{name: "cancelled", item: handover.Handover{State: handover.Cancelled}},
		{name: "skipped without follow-up", item: handover.Handover{State: handover.Skipped}},
		{name: "received external result", item: handover.Handover{State: handover.Acked, WaitID: "W1234"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, s, handler, now := setupWaits(t)
			item := tc.item
			item.TaskID, item.Next, item.From = "T1001", "local-codex", "work-codex"
			item.Then, item.Created = "ここで申し送りの全文を読みます。", *now
			item, _, err := s.Handovers.Add(item)
			if err != nil {
				t.Fatal(err)
			}
			item, _, err = s.Handovers.Update(item.ID, func(h *handover.Handover) bool {
				h.State = tc.item.State
				return true
			})
			if err != nil {
				t.Fatal(err)
			}
			if tc.next {
				_, _, err := s.Handovers.Add(handover.Handover{
					TaskID: item.TaskID, Next: item.Next, Then: "新しい申し送りです。", Created: now.Add(time.Second),
				})
				if err != nil {
					t.Fatal(err)
				}
			}

			status, page, _ := get(t, handler, "/tasks/"+item.TaskID)
			upper, lower, found := strings.Cut(page, `<article class="markdown">`)
			if status != http.StatusOK || !found {
				t.Fatalf("task page response: %d, body found: %v", status, found)
			}
			if strings.Contains(upper, item.Then) != tc.upper || strings.Contains(lower, item.Then) == tc.upper {
				t.Fatalf("handover %s should appear only in the expected section (upper = %v)", item.ID, tc.upper)
			}
			if !tc.upper {
				summary := "<summary>過去の申し送り</summary>"
				if tc.item.IsNotice() {
					summary = "<summary>連絡</summary>"
				}
				_, after, _ := strings.Cut(lower, summary)
				details, _, _ := strings.Cut(after, "</details>")
				if !strings.Contains(details, item.Then) || !strings.Contains(details, item.StatusText()) {
					t.Fatalf("task page does not show %s with its delivery status under %s", item.ID, summary)
				}
			}
			if !tc.upper && !tc.next && strings.Contains(upper, "<h2>申し送り</h2>") {
				t.Fatal("empty handover section appeared above the task body")
			}
			if item.OwnerAction != "" && !strings.Contains(upper, item.OwnerAction) {
				t.Fatal("required owner action was missing from the task header")
			}

			_, record, _ := get(t, handler, "/api/handovers?task="+item.TaskID+"&all=1")
			if !strings.Contains(record, item.ID) || !strings.Contains(record, item.Then) {
				t.Fatal("handover was missing from the full list")
			}
		})
	}
}

func TestTaskPageSeparatesResultNoticeWhileTaskStatusChanges(t *testing.T) {
	store, s, handler, now := setupWaits(t)
	const id = "T1001"
	add := func(kind, message, state string) handover.Handover {
		t.Helper()
		item, _, err := s.Handovers.Add(handover.Handover{
			TaskID: id, Kind: kind, From: "work-codex", Next: "local-codex",
			Then: message, Created: *now,
		})
		if err != nil {
			t.Fatal(err)
		}
		item, _, err = s.Handovers.Update(item.ID, func(h *handover.Handover) bool {
			h.State = state
			return true
		})
		if err != nil {
			t.Fatal(err)
		}
		return item
	}
	received := add(handover.KindHandover, "元の作業を引き継ぎました。", handover.Acked)
	notice := add(handover.KindNotice, "作業の結果をお知らせします。", handover.Delivered)
	const pendingMessage = "別の作業を引き継いでください。"
	assertPlacement := func(status task.Status, wantActive bool) {
		t.Helper()
		if _, _, err := store.SetStatus(id, status, "test", ""); err != nil {
			t.Fatal(err)
		}
		code, page, _ := get(t, handler, "/tasks/"+id)
		upper, lower, found := strings.Cut(page, `<article class="markdown">`)
		if code != http.StatusOK || !found ||
			strings.Contains(upper, "<h2>申し送り</h2>") != wantActive || strings.Contains(upper, pendingMessage) != wantActive {
			t.Fatalf("%s: response %d, task body found %t, want active handover heading %t", status, code, found, wantActive)
		}
		for _, want := range []struct {
			label string
			item  handover.Handover
		}{
			{"過去の申し送り", received},
			{"連絡", notice},
		} {
			_, after, _ := strings.Cut(lower, "<summary>"+want.label+"</summary>")
			details, _, _ := strings.Cut(after, "</details>")
			if strings.Contains(upper, want.item.Then) || !strings.Contains(details, want.item.Then) ||
				!strings.Contains(details, want.item.StatusText()) {
				t.Fatalf("%s: %s should appear only under %s with its delivery status", status, want.item.ID, want.label)
			}
		}
	}

	assertPlacement(task.Doing, false)
	assertPlacement(task.Closing, false)
	pending := add(handover.KindHandover, pendingMessage, handover.Delivered)
	assertPlacement(task.Closing, true)
	assertPlacement(task.Done, false)
	assertPlacement(task.Doing, true)
	if got, err := s.Handovers.Get(pending.ID); err != nil || got.State != handover.Delivered {
		t.Fatalf("viewing the page changed the pending handover: %+v, %v", got, err)
	}
}
