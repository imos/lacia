package main

import (
	"strings"
	"testing"
	"time"

	"github.com/imos/lacia-system/internal/request"
	"github.com/imos/lacia-system/internal/schedule"
	"github.com/imos/lacia-system/internal/self"
	"github.com/imos/lacia-system/internal/task"
	"github.com/imos/lacia-system/internal/web"
)

func TestNightFailureRecordsAndNotices(t *testing.T) {
	for _, keepsTasks := range []bool{true, false} {
		t.Run(map[bool]string{true: "tasks", false: "inbox"}[keepsTasks], func(t *testing.T) {
			a := newRoutineActionRuntime(t, keepsTasks)
			a.testMode(t, "tasks")
			queue, err := request.Open(testDir(t, t.TempDir()))
			if err != nil {
				t.Fatal(err)
			}
			a.queue = queue
			s := &serveRun{dir: a.tasks.Root(), store: a.tasks, queue: queue, server: &web.Server{}, peerURL: "test-peer"}
			s.server.Runs = &schedule.RunLog{Root: s.dir, Location: s.store.Location(), Observe: a.observe}
			at := time.Date(2026, 11, 30, 4, 0, 0, 0, s.store.Location())
			failure := self.Night{Failure: "書き直しの返事を得られませんでした。", Reason: "private model error"}
			for _, days := range []int{0, 0, 1, 2, 4} {
				s.recordNight(at.AddDate(0, 0, days), failure, nil)
			}
			for _, day := range []int{0, 1, 2, 4} {
				date := at.AddDate(0, 0, day)
				got, exists := queue.Get("night-failed-" + date.Format(time.DateOnly))
				if want := !keepsTasks && day == 1; exists != want || exists && !strings.Contains(got.Text, "lacia handoff") {
					t.Errorf("notice on %s present = %v want %v", date, exists, want)
				}
			}
			runs := schedule.ReadRuns(s.dir, task.NightRoutineID, "2026-11")
			if len(runs) != 1 || strings.Contains(runs[0].Summary, failure.Reason) {
				t.Fatalf("runs = %+v", runs)
			}
			if item, err := s.store.Get(task.NightRoutineID); keepsTasks && (err != nil || item.Status != task.Review) || !keepsTasks && err == nil {
				t.Fatalf("task = %+v, %v", item, err)
			}
		})
	}
}
