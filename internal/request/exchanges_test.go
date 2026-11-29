package request

import (
	"context"
	"strings"
	"testing"
)

func TestExchangeStagesAndNoticeOrigin(t *testing.T) {
	dir := t.TempDir()
	q, err := Open(testDir(t, dir))
	if err != nil {
		t.Fatal(err)
	}
	const original = "original-request"
	const progress = "child-progress"
	const result = "child-final"
	for _, r := range []Request{
		{ID: original, TaskID: "T1001", ReplyTo: "discord:a", Text: "長い依頼"},
		{ID: "other-request", TaskID: "T1001", ReplyTo: "discord:a", Text: "別の依頼"},
		{ID: progress, ParentID: original, Kind: System, Source: "Codex", TaskID: "T1001", ReplyTo: "discord:a", Text: "一部終了"},
		{ID: "child-mismatch", ParentID: original, Kind: System, Source: "Codex", TaskID: "T1001", ReplyTo: "discord:b", Text: "別の送り先"},
		{ID: "forged-notice", ParentID: original, Kind: User, Source: "Codex", TaskID: "T1001", ReplyTo: "discord:a", Text: "別の依頼"},
		{ID: "child-missing", ParentID: "unavailable-parent", Kind: System, Source: "Codex", TaskID: "T1001", ReplyTo: "discord:a", Text: "元の依頼がない"},
	} {
		if _, _, err := q.Add(r); err != nil {
			t.Fatal(err)
		}
	}
	view := func(q *Queue, id string) Exchange {
		t.Helper()
		r, ok := q.Get(id)
		if !ok {
			t.Fatalf("request %s was not found", id)
		}
		return q.Exchanges([]Request{r})[0]
	}
	reply := map[string]string{original: "[lacia-start]\n始めます。", progress: "[lacia-progress]\n一部を調べました。", "other-request": "すぐ分かりました。"}
	drain := func(q *Queue) {
		t.Helper()
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		q.Finished = func(r Request) {
			if got, _ := q.Get(r.ID); got.Reply != r.Reply || got.ReplyStage != r.ReplyStage {
				t.Error("callback did not receive the stored reply")
			}
			switch r.ID {
			case original:
				if got := view(q, original); got.Label != "着手のお知らせ・作業中" || got.Result != nil || r.Reply != "始めます。" {
					t.Fatalf("initial outcome: %+v", got)
				}
			case progress:
				if got := view(q, original); got.Label != "途中のお知らせ・作業中" || got.Result != nil || got.Progress == nil || got.Progress.ID != progress {
					t.Fatalf("partial outcome: %+v", got)
				}
			}
			if q.Pending() == 0 {
				cancel()
			}
		}
		q.Work(ctx, false, func(ctx context.Context, prompt string) (string, string, error) {
			r := Current(ctx)
			if r.ID == original && !strings.Contains(prompt, "[lacia-start]") || r.ID == progress && !strings.Contains(prompt, "[lacia-result]") {
				t.Fatalf("missing reply instructions: %s", prompt)
			}
			if text := reply[r.ID]; text != "" {
				return text, "", nil
			}
			return "[lacia-result]\n別の結果です。", "", nil
		}, nil)
	}
	drain(q)
	if got := view(q, "other-request"); got.Label != "結果あり" || len(got.Notices) != 0 {
		t.Fatalf("ordinary outcome: %+v", got)
	}
	q, err = Open(testDir(t, dir))
	if err != nil {
		t.Fatal(err)
	}
	if got := view(q, original); got.Label != "結果未確認" || len(got.Notices) != 1 {
		t.Fatalf("after restarting before result: %+v", got)
	}
	for _, r := range []Request{
		{ID: result, ParentID: progress, Kind: System, Source: "Codex", TaskID: "T1001", ReplyTo: "discord:a", Text: "孫の結果"},
		{ID: "child-late", ParentID: original, Kind: System, Source: "Codex", TaskID: "T1001", ReplyTo: "discord:a", Text: "遅く届いた途中のお知らせ"},
	} {
		if _, created, err := q.Add(r); err != nil || !created {
			t.Fatalf("could not queue notice: %v", err)
		}
		if _, created, err := q.Add(r); err != nil || created {
			t.Fatalf("duplicate notice was not deduplicated: %v", err)
		}
	}
	reply[result] = "[lacia-result]\n全体の結果です。"
	reply["child-late"] = "[lacia-progress]\n古い経過です。"
	drain(q)
	q, err = Open(testDir(t, dir))
	if err != nil {
		t.Fatal(err)
	}
	if got := view(q, original); got.Label != "結果あり" || got.Result == nil || got.Result.ID != result || got.Result.Reply != "全体の結果です。" || len(got.Notices) != 3 {
		t.Fatalf("final outcome after restarting: %+v", got)
	}
}

func TestOldChildNoticeDoesNotBecomeAResult(t *testing.T) {
	q, err := Open(testDir(t, t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	parent, _, _ := q.Add(Request{ID: "old-request", Text: "調べてください。"})
	q.Add(Request{ID: "child-old", ParentID: parent.ID, Kind: System, Source: "Codex", Text: "子のお知らせ"})
	q.Resolve(parent.ID, Done, "当時の返事", "", false)
	ordinary, _, _ := q.Add(Request{ID: "old-ordinary", Text: "別の過去の依頼"})
	q.Resolve(ordinary.ID, Done, "当時の別の返事", "", false)
	if got := q.Exchanges([]Request{ordinary})[0]; got.Label != "返事あり" {
		t.Fatalf("old reply should keep its original label: %+v", got)
	}
	q.Resolve("child-old", Done, "当時の結果らしい返事", "", false)
	got := q.Exchanges([]Request{parent})[0]
	if got.Result != nil || len(got.Notices) != 1 || got.Notices[0].Reply != "当時の結果らしい返事" || got.Reply != "当時の返事" || got.Label != "結果未確認" {
		t.Fatalf("legacy outcome: %+v", got)
	}
}

func TestUnsavedResultDoesNotReachDelivery(t *testing.T) {
	dir := t.TempDir()
	q, err := Open(testDir(t, dir))
	if err != nil {
		t.Fatal(err)
	}
	r, _, err := q.Add(Request{ID: "write-failure", Text: "依頼です。", ReplyTo: "discord:original"})
	if err != nil {
		t.Fatal(err)
	}
	q.Finished = func(Request) { t.Error("delivery ran without a stored result") }
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	q.Work(ctx, false, func(context.Context, string) (string, string, error) {
		if err := q.dir.Close(); err != nil {
			t.Fatal(err)
		}
		cancel()
		return "[lacia-result]\n確認しました。", "", nil
	}, nil)
	restored, err := Open(testDir(t, dir))
	if err != nil {
		t.Fatal(err)
	}
	got, _ := restored.Get(r.ID)
	if got.Status != Unknown || got.Reply != "" || got.ReplyStage != "" {
		t.Fatalf("interrupted save: %+v", got)
	}
}
