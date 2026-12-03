package task

import (
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/imos/lacia-system/internal/testrecords"
)

func TestResolveRoutineMattersKeepsUnrelatedAndSurvivesReaggregation(t *testing.T) {
	s := newRoutineStore(t)
	now := time.Now().Truncate(time.Second)
	s.now = func() time.Time { return now }
	id := "S1011"
	resolved := RoutineAction{Key: "matter:quota", Text: "容量の上限を上げていただきます。", Revision: "old", Owner: true}
	unrelated := RoutineAction{Key: "matter:other", Text: "別の操作をお願いします。", Owner: true}
	observe := func(at time.Time, actions ...RoutineAction) Task {
		t.Helper()
		got, err := s.MergeRoutineActions(id, RoutineObservation{At: at, Shared: true, Actions: actions})
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	first := observe(now.Add(-time.Hour), resolved, unrelated)
	token := first.routineActions.Items[resolved.Key].resolutionToken()
	if _, changed, err := s.ResolveRoutineMatters(id, []string{token, "stale"}, "テスト"); err == nil || changed {
		t.Fatal("mixed stale batch was accepted")
	}
	if got, changed, err := s.ResolveRoutineMatters(id, []string{token, token}, "テスト"); err != nil ||
		!changed || got.Status != Review || len(got.RoutineActions()) != 1 || strings.Contains(got.Body, resolved.Text) {
		t.Fatalf("resolution: %v, %v, %+v", changed, err, got)
	}
	var err error
	s, err = Open(s.Root())
	if err != nil {
		t.Fatal(err)
	}
	testrecords.CloseLater(t, s)
	s.now = func() time.Time { return now }
	if _, changed, err := s.ResolveRoutineMatters(id, []string{token}, "テスト"); err != nil || changed {
		t.Fatalf("repeat after reopening records: %v, %v", changed, err)
	}
	if got := observe(now.Add(time.Minute), resolved); len(got.RoutineActions()) != 1 {
		t.Fatalf("same revision returned: %+v", got.RoutineActions())
	}
	resolved.Revision = "new"
	if got := observe(now.Add(-time.Minute), resolved); len(got.RoutineActions()) != 1 {
		t.Fatalf("late report returned: %+v", got.RoutineActions())
	}
	if got := observe(now.Add(2*time.Minute), resolved); len(got.RoutineActions()) != 2 {
		t.Fatalf("new revision missing: %+v", got.RoutineActions())
	}
	if got, changed, err := s.ResolveRoutineMatters(id, []string{token}, "テスト"); err != nil || changed || len(got.RoutineActions()) != 2 {
		t.Fatalf("retry removed a new revision: %+v, %v", got.RoutineActions(), err)
	}
}

func TestResolveRoutineMatterConcurrentWithNewRevision(t *testing.T) {
	s := newRoutineStore(t)
	now := time.Now()
	s.now = func() time.Time { return now }
	const id = "S1011"
	item := RoutineAction{Key: "matter:quota", Text: "容量を確かめます。", Revision: "old", Owner: true}
	first, err := s.MergeRoutineActions(id, RoutineObservation{At: now.Add(-time.Minute), Actions: []RoutineAction{item}})
	if err != nil {
		t.Fatal(err)
	}
	token := first.RoutineActions()[0].resolutionToken()
	var wg sync.WaitGroup
	wg.Go(func() {
		_, _, _ = s.ResolveRoutineMatters(id, []string{token}, "テスト")
	})
	wg.Go(func() {
		item.Revision = "new"
		if _, err := s.MergeRoutineActions(id, RoutineObservation{At: now.Add(time.Minute), Actions: []RoutineAction{item}}); err != nil {
			t.Error(err)
		}
	})
	wg.Wait()
	got, err := s.Get(id)
	if err != nil || got.Status != Review || len(got.RoutineActions()) != 1 || got.RoutineActions()[0].Revision != "new" {
		t.Fatalf("concurrent update: %+v, %v", got, err)
	}
}

func TestRoutineReviewRejectsPageThatMissedANewRevision(t *testing.T) {
	s := newRoutineStore(t)
	now := time.Now()
	s.now = func() time.Time { return now }
	const id = "S1011"
	item := RoutineAction{Key: "matter:quota", Text: "容量を確かめてください。", Revision: "old", Owner: true}
	apply := func(at time.Time, items ...RoutineAction) Task {
		t.Helper()
		got, err := s.MergeRoutineActions(id, RoutineObservation{At: at, Actions: items})
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	background := RoutineAction{Key: "health:separate", Text: "別の接続を確かめます。", Technical: true}
	before := apply(now.Add(-2*time.Minute), item, background)
	item.Revision = "new"
	after := apply(now.Add(-time.Minute), item)
	history, err := s.statusHistory(after.Dir)
	if err != nil {
		t.Fatal(err)
	}
	// The text has not changed, but the page may have read the old item
	// immediately before it read the latest history.
	if _, changed, err := s.CompleteRoutineReview(id, RoutineReviewVersion(before, history), "Web"); changed || err != nil {
		t.Fatalf("stale form: %v, %v", changed, err)
	}
	version := RoutineReviewVersion(after, history)
	got, changed, err := s.CompleteRoutineReview(id, version, "Web")
	if !changed || err != nil || got.Status != Waiting || len(got.RoutineActions()) != 1 || got.RoutineActions()[0].Key != background.Key {
		t.Fatalf("current form: %v, %v, %+v", changed, err, got)
	}
	if _, changed, err := s.CompleteRoutineReview(id, version, "Web"); changed || err != nil {
		t.Fatalf("repeat completion: %v, %v", changed, err)
	}
	if got := apply(now.Add(time.Minute), item); got.Status != Waiting || len(got.RoutineActions()) != 1 {
		t.Fatalf("review returned with the same revision: %+v", got)
	}
}
