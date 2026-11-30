package task

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestReadyReviewAfterDoingWakeAndAgainInSameSecond(t *testing.T) {
	s := newStore(t)
	dependency, first := readyReviewFixture(t, s, Doing, Done)
	newDependency, err := s.Create(NewTask{Area: "work", Title: "次に待つ相手"})
	if err != nil {
		t.Fatal(err)
	}
	body := Body("次の相手を待ちます。", newDependency.ID+"が結果を出すまで待ちます。")
	result := ReadyReview{Body: body, Note: "次に待つものが分かりました。", After: newDependency.ID}
	if outcome, err := s.ApplyReadyReview(first.ID, first.ReadyWake.Version, "first", result); err != nil || outcome != "updated" {
		t.Fatalf("apply first ready review: %q, %v", outcome, err)
	}
	current, err := s.Get(first.ID)
	if err != nil || current.Status != Waiting || strings.Join(current.After, ",") != newDependency.ID || current.ReadySince != "" {
		t.Fatalf("waiting again: %+v, %v", current, err)
	}
	if _, _, err := s.SetStatus(newDependency.ID, Done, "", ""); err != nil {
		t.Fatal(err)
	}
	second := s.Wake(s.now())
	if len(second) != 1 || second[0].ReadyWake == nil || second[0].ReadyWake.Version == first.ReadyWake.Version {
		t.Fatalf("new wake must have a distinct version: %+v", second)
	}
	if outcome, err := s.ApplyReadyReview(first.ID, first.ReadyWake.Version, "first", result); err != nil || outcome != "stale" {
		t.Fatalf("previous result was not discarded: %q, %v", outcome, err)
	}
	if outcome, err := s.ApplyReadyReview(first.ID, second[0].ReadyWake.Version, "second", ReadyReview{Note: "待っていた相手は完了しました。"}); err != nil || outcome != "kept" {
		t.Fatalf("apply second ready review: %q, %v", outcome, err)
	}
	events, err := ReadEvents(filepath.Join(s.Root(), first.Dir, HistoryFile))
	if err != nil {
		t.Fatal(err)
	}
	var count int
	for _, line := range events {
		if line.Event.Action == ReadyReviewRecorded {
			count++
		}
	}
	if count != 2 || !strings.Contains(first.ReadyWake.Text, dependency.ID) {
		t.Fatalf("ready review history: %+v, wake: %+v", events, first.ReadyWake)
	}
}

func TestReadyReviewRejectsConcurrentChanges(t *testing.T) {
	for _, change := range []string{"claim", "out and back", "body", "notes", "history"} {
		t.Run(change, func(t *testing.T) {
			s := newStore(t)
			_, ready := readyReviewFixture(t, s, Waiting, Cancelled)
			var err error
			switch change {
			case "claim":
				_, _, err = s.Claim(ready.ID, Owner{Label: "work-codex", Session: "test"}, "", "")
			case "out and back":
				if _, _, err := s.SetStatus(ready.ID, Doing, "", ""); err != nil {
					t.Fatal(err)
				}
				_, _, err = s.SetStatus(ready.ID, Review, "", "")
			case "body":
				_, err = s.WriteDoc(ready.ID, TaskFile, Body("本文を変えました。", "案内を読みます。"), "")
			case "notes":
				_, err = s.WriteDoc(ready.ID, NotesFile, "# 補足です。", "")
			case "history":
				err = s.Log(ready.ID, Event{Type: EventNote, Text: "作業を引き受けました。"})
			}
			if err != nil {
				t.Fatal(err)
			}
			before, _ := s.Get(ready.ID)
			proposal := ReadyReview{Body: Body("更新案です。", "見直し案を読みます。"), Note: "見直しました。"}
			if outcome, err := s.ApplyReadyReview(ready.ID, ready.ReadyWake.Version, "request", proposal); err != nil || outcome != "stale" {
				t.Fatalf("old answer: %q, %v", outcome, err)
			}
			after, _ := s.Get(ready.ID)
			if after.Body != before.Body || after.Status != before.Status || after.Owner != before.Owner {
				t.Fatalf("stale result changed the task: %+v", after)
			}
		})
	}
}

func TestReadyReviewRejectsInvalidWaitWithoutWriting(t *testing.T) {
	s := newStore(t)
	closed, ready := readyReviewFixture(t, s, Review, Done)
	dependent, err := s.Create(NewTask{Area: "work", Title: "元のタスクを待つ相手"})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.SetField(dependent.ID, "after", ready.ID, ""); err != nil {
		t.Fatal(err)
	}
	for _, result := range []ReadyReview{
		{Body: ready.Body, After: dependent.ID},
		{After: dependent.ID},
		{Body: Body("もう一度待ちます。", "時刻を待ちます。"), On: s.now().Add(-time.Hour).Format("2006-01-02 15:04")},
		{Body: Body("もう一度待ちます。", "相手を待ちます。"), After: closed.ID},
		{Body: Body("もう一度待ちます。", "相手を待ちます。"), After: dependent.ID},
		{Body: "---\nstatus: done\n---\n" + ready.Body},
		{Body: "## ひとことで\n本文です。\n\n## 次にすること\n"},
	} {
		result.Note = "新しい条件を用意しました。"
		if _, err := s.ApplyReadyReview(ready.ID, ready.ReadyWake.Version, "request", result); err == nil {
			t.Fatalf("invalid result accepted: %+v", result)
		}
		current, _ := s.Get(ready.ID)
		if current.Status != Review || current.Body != ready.Body || current.HasReadyConditions() || s.ReadyReviewVersion(current) != ready.ReadyWake.Version {
			t.Fatalf("invalid result modified the task: %+v", current)
		}
	}
}

func readyReviewFixture(t *testing.T, s *Store, status, dependencyStatus Status) (Task, Task) {
	t.Helper()
	dependency, err := s.Create(NewTask{Area: "work", Title: "先に終えるタスク"})
	if err != nil {
		t.Fatal(err)
	}
	item, err := s.Create(NewTask{Area: "work", Title: "相手を待つタスク", Status: Todo})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.SetField(item.ID, "after", dependency.ID, ""); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.SetStatus(item.ID, status, "", ""); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.SetStatus(dependency.ID, dependencyStatus, "", ""); err != nil {
		t.Fatal(err)
	}
	woken := s.Wake(s.now())
	if len(woken) != 1 || woken[0].Status != Review || woken[0].ReadyWake == nil || woken[0].ReadyWake.Version == "" || woken[0].ReadyWake.Err != nil {
		t.Fatalf("missing ready review: %+v", woken)
	}
	return dependency, woken[0]
}
