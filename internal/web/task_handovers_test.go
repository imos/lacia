package web

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/imos/lacia-system/internal/handover"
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
		{name: "undelivered notice", item: handover.Handover{State: handover.Queued, Kind: handover.KindNotice}, upper: true},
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
			if !tc.upper && !strings.Contains(lower, "<summary>過去の申し送り</summary>") {
				t.Fatal("task page does not provide access to past handovers")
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
