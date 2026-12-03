package web

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/imos/lacia-system/internal/handover"
	"github.com/imos/lacia-system/internal/request"
	"github.com/imos/lacia-system/internal/task"
)

func TestServerHandoverTextContract(t *testing.T) {
	for _, c := range []struct{ kind, want string }{
		{"handover", "タスクT1001について、local-codexから申し送りが届きました。最初にlacia wait ack %sを実行してください。受け付けられなかったら、作業を始めないでください。受け取れたら、タスクの本文、補足、直近の履歴を読み、補足にある許可の範囲で続きを進めてください。\n\n結果を確かめてください。\n\n追記です。"},
		{"notice", "タスクT1001について、local-codexから連絡が届きました。最初にlacia wait ack %sを実行して受け取りを知らせてください。連絡を受け取っても、タスクの担当と状態は変わりません。作業の調整が必要なら、担当と確かめてください。\n\n結果を確かめてください。\n\n追記です。"},
	} {
		t.Run(c.kind, func(t *testing.T) {
			_, s, _, _ := setupWaits(t)
			s.Place = "work"
			q, err := request.Open(testDir(t, t.TempDir()))
			if err != nil {
				t.Fatal(err)
			}
			s.Requests = q
			h, _, err := s.Handovers.Add(handover.Handover{TaskID: "T1001", Next: "work-claude", From: "local-codex", Then: "結果を確かめてください。\n\n追記です。", Kind: c.kind})
			if err != nil {
				t.Fatal(err)
			}
			s.TickWaits()
			got, ok := q.Get("handover-" + h.ID)
			if want := fmt.Sprintf(c.want, h.ID); !ok || got.Text != want {
				t.Fatalf("server prompt = %q; want %q", got.Text, want)
			}
		})
	}
}

func TestMacClaudeHandoverKeepsTheExistingClaimRules(t *testing.T) {
	store, s, h, _ := setupWaits(t)
	s.Place = "work"
	item, _, err := s.addHandover(handover.Handover{TaskID: "T1001", Next: "local-claude", From: macCodex.Name(), FromKey: macCodex.Key(), Then: "続けてください。"})
	if err != nil || item.OwnerChanges != nil {
		t.Fatalf("Claude handover = %+v, %v", item, err)
	}
	if _, _, err := store.Claim("T1001", task.Owner{Label: "別の会話", Session: "other"}, "", ""); err != nil {
		t.Fatal(err)
	}
	if got := status(h, macCodex, "/api/handovers/"+item.ID, `{"start":"mac","place":"local"}`); got != http.StatusOK {
		t.Fatalf("starting despite the changed owner: %d", got)
	}
	// When the other conversation stops working, the old handover can
	// still be acknowledged even though ownership changed in between.
	if _, _, err := store.SetStatus("T1001", task.Review, "", ""); err != nil {
		t.Fatal(err)
	}
	if got := status(h, macClaude, "/api/handovers/"+item.ID, `{"ack":true}`); got != http.StatusOK {
		t.Fatalf("receipt despite the changed owner: %d", got)
	}
	got, err := store.Get("T1001")
	if err != nil || got.OwnerSession != macClaude.Key() || got.Status != task.Doing {
		t.Fatalf("task after receipt = %+v, %v", got, err)
	}
}
