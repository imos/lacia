package web

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/imos/lacia-system/internal/request"
	"github.com/imos/lacia-system/internal/task"
)

func TestReadyReviewQueuesOnceAndOnlyShowsWhilePending(t *testing.T) {
	const owner = `設定名"さん`
	previousOwner := task.OwnerName
	task.OwnerName = owner
	t.Cleanup(func() { task.OwnerName = previousOwner })
	for _, finish := range []string{"success", "worker failed", "invalid reply", "stale"} {
		t.Run(finish, func(t *testing.T) {
			store, _ := setup(t)
			q, err := request.Open(testDir(t, t.TempDir()))
			if err != nil {
				t.Fatal(err)
			}
			s := &Server{Store: store, Requests: q}
			h, err := s.Handler()
			if err != nil {
				t.Fatal(err)
			}
			if _, _, err := store.SetField("T1002", "after", "T1001", "test"); err != nil {
				t.Fatal(err)
			}
			if _, _, err := store.SetStatus("T1001", task.Cancelled, "test", ""); err != nil {
				t.Fatal(err)
			}
			woken := store.Wake(time.Now())
			if len(woken) != 1 {
				t.Fatalf("wake: %+v", woken)
			}
			item := woken[0]
			s.ReviewReady(item)
			s.ReviewReady(item)
			if q.Pending() != 1 || q.TaskActivity()[item.ID] != "" || len(store.Wake(time.Now())) != 0 {
				t.Fatal("the review is ordinary activity, duplicated, or was not queued")
			}
			assertBadge := func(want bool) {
				t.Helper()
				for _, page := range []string{"/", "/tasks/" + item.ID} {
					code, body, _ := get(t, h, page)
					if code != 200 || strings.Contains(body, "見直しています") != want {
						t.Fatalf("review badge on %s: status %d, want badge %t", page, code, want)
					}
					if page == "/" && !strings.Contains(body, "要対応") {
						t.Fatal("the task is missing from the home review section")
					}
				}
			}
			assertBadge(true)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			q.Finished = func(r request.Request) {
				if !s.FinishReadyReview(r) {
					t.Error("the worker's saved result was not handled")
				}
				cancel()
			}
			body := task.Body("先に待っていたタスクの結果を読みました。", "オーナーさんに続け方をうかがいます。")
			q.Work(ctx, true, func(ctx context.Context, prompt string) (string, string, error) {
				r := request.Current(ctx)
				if !r.Side || r.Kind != request.System || r.StatusPolicy != request.KeepStatus || r.TaskID != item.ID ||
					!strings.Contains(prompt, "T1001") || !strings.Contains(prompt, "取りやめ") {
					t.Fatalf("wrong request: %+v", r)
				}
				_, example, _ := strings.Cut(r.Text, "例: ")
				var sample task.ReadyReview
				if err := json.Unmarshal([]byte(example), &sample); err != nil ||
					!strings.Contains(sample.Note, owner+"にうかがいます") {
					t.Fatalf("見直しの返事の例が呼び名を使っていません: %q (%v)", example, err)
				}
				assertBadge(true)
				switch finish {
				case "worker failed":
					return "", "", errors.New("fake failure")
				case "invalid reply":
					return `{"status":"done","note":"結果です。"}`, "", nil
				case "stale":
					if err := store.Log(item.ID, task.Event{Type: task.EventNote, Text: "ほかの会話が引き継ぎました。"}); err != nil {
						t.Fatal(err)
					}
					assertBadge(false)
				}
				data, _ := json.Marshal(task.ReadyReview{Note: "取りやめになったことを確かめました。", Body: body})
				return string(data), "turn", nil
			}, nil)
			assertBadge(false)
			got, _ := store.Get(item.ID)
			r := q.Recent(1, item.ID, true)[0]
			if got.Status != task.Review || got.Owner != item.Owner || got.OwnerSession != item.OwnerSession {
				t.Fatalf("review started or closed work: %+v", got)
			}
			if finish == "success" {
				if r.Status != request.Done || !strings.Contains(got.Body, "続け方をうかがいます") || !strings.Contains(r.Reply, "本文と履歴") {
					t.Fatalf("review was not recorded: %q, %+v", got.Body, r)
				}
			} else if got.Body != item.Body || (finish == "stale" && r.Status != request.Done) || (finish != "stale" && r.Status != request.Failed) {
				t.Fatalf("failed or stale review: %q, %+v", got.Body, r)
			}
		})
	}
}

func TestReadyReviewDispatchKeepsDateAndRoutineBehavior(t *testing.T) {
	store, _ := setup(t)
	q, err := request.Open(testDir(t, t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{Store: store, Requests: q}
	set := func(id, key, val string) {
		t.Helper()
		if _, _, err := store.SetField(id, key, val, "test"); err != nil {
			t.Fatal(err)
		}
	}
	set("T1001", "review_at", "2020-01-01")
	set("T1002", "after_run", "S1001")
	set("T1002", "on_ready", "start local-codex")
	const runRef = "/routines/S1001?month=2026-11#run-test"
	for _, item := range store.WakeWithRuns(time.Now(), func(string, time.Time) (task.RoutineCompletion, bool) {
		return task.RoutineCompletion{ID: "run-test", Reference: runRef, Failed: true, Outcome: "一部未確認"}, true
	}) {
		if item.StartsWhenReady() {
			t.Fatalf("a routine failure or a date alone asked to start: %+v", item)
		}
		s.ReviewReady(item)
	}
	r := q.Recent(0, "", true)
	failed, _ := store.Get("T1002")
	if len(r) != 1 || r[0].TaskID != "T1002" || !strings.Contains(r[0].Text, runRef) ||
		!strings.Contains(r[0].Text, "一部未確認") || failed.Status != task.Review || failed.ReadyRunRef != runRef {
		t.Fatalf("expected one review for the failed routine: requests %+v, task %+v", r, failed)
	}
}
