package web

import (
	"fmt"
	"sort"
	"time"

	"github.com/imos/lacia-system/internal/request"
	"github.com/imos/lacia-system/internal/schedule"
	"github.com/imos/lacia-system/internal/task"
)

type routineExecutionView struct {
	Running time.Time
	Waiting string
}

func (v routineExecutionView) Label() string {
	if !v.Running.IsZero() {
		return fmt.Sprintf("実行中（%sの回）", v.Running.Format("15:04"))
	}
	if v.Waiting != "" {
		return v.Waiting
	}
	return "いまは動いていません"
}

func (s *Server) routineExecutions(job schedule.Job, executions []schedule.Execution) routineExecutionView {
	var live routineExecutionView
	if job.ID == task.NightRoutineID && s.Self != nil {
		live.Running = s.Self.RunningNight().In(s.Store.Location())
		return live
	}
	for _, e := range executions {
		// Device requests use the same dispatch, but are not routine runs.
		if e.Request != "" || (e.Job.Name != job.Name && e.Job.OccurrenceName() != job.OccurrenceName()) {
			continue
		}
		if e.Device == schedule.LocalDevice && (e.Status == schedule.QueuedLocal || e.Status == schedule.Executing) {
			if queued, ok := s.findRequest(e.ID); ok {
				switch queued.Status {
				case request.Running:
					e.Status, e.Started = schedule.Executing, queued.Started
				case request.Queued:
					e.Status = schedule.QueuedLocal
				default:
					continue
				}
			}
		}
		switch e.Status {
		case schedule.Executing:
			slot := e.Job.Slot
			if slot.IsZero() {
				slot = e.Started
			}
			if slot.IsZero() {
				slot = e.Queued
			}
			if live.Running.IsZero() || slot.Before(live.Running) {
				live.Running = slot.In(s.Store.Location())
			}
		case schedule.QueuedLocal, schedule.WaitingConnection, schedule.WaitingAuth, schedule.WaitingProfile:
			if live.Waiting == "" {
				live.Waiting = e.StatusLabel()
			}
		}
	}
	if s.Runs != nil && live.Running.IsZero() {
		// Older local runs can have a queue request without a dispatch entry.
		for _, p := range s.Runs.Pending(job.Name) {
			if queued, ok := s.findRequest(p.Request); ok {
				switch queued.Status {
				case request.Running:
					if live.Running.IsZero() || p.At.Before(live.Running) {
						live.Running = p.At.In(s.Store.Location())
					}
				case request.Queued:
					if live.Waiting == "" {
						live.Waiting = "順番を待っています"
					}
				}
			}
		}
	}
	return live
}

func (s *Server) activeRoutineDispatches() []schedule.Execution {
	if s.ScheduleDispatch == nil {
		return nil
	}
	return s.ScheduleDispatch.ActiveRoutines()
}

func routineMatterStatus(status task.Status) string {
	switch status {
	case task.Doing:
		return "レイシアが対応中"
	case task.Review:
		return "確認待ち"
	default:
		return "なし"
	}
}

func (s *Server) routineHandoffs(id string, months []string, open map[string]task.Task) []task.Task {
	if len(open) == 0 {
		return nil
	}
	var linked []task.Task
	seen := make(map[string]bool)
	for _, month := range months {
		for _, run := range schedule.ReadRuns(s.Store.Root(), id, month) {
			for _, handoff := range run.Handoffs {
				if t, ok := open[handoff.TaskID]; ok && !seen[t.ID] {
					linked = append(linked, t)
					seen[t.ID] = true
				}
			}
		}
	}
	return linked
}

func unfinishedTasks(tasks []task.Task) map[string]task.Task {
	open := make(map[string]task.Task)
	for _, t := range tasks {
		if !t.Routine && !t.Status.Closed() {
			open[t.ID] = t
		}
	}
	return open
}

func (s *Server) routineOrigins(tasks []task.Task, jobs []schedule.Job) map[string][]string {
	origins := make(map[string][]string)
	open := unfinishedTasks(tasks)
	if len(open) == 0 {
		return origins
	}
	for _, job := range jobs {
		for _, t := range s.routineHandoffs(job.ID, schedule.Months(s.Store.Root(), job.ID), open) {
			origins[t.ID] = append(origins[t.ID], job.ID)
		}
	}
	for _, ids := range origins {
		sort.Strings(ids)
	}
	return origins
}

func (s *Server) addOngoingRoutines(sec *Section, jobs []schedule.Job) {
	const shown = 4
	executions := s.activeRoutineDispatches()
	var running, matters []Row
	for _, job := range jobs {
		if !task.ValidRoutineID(job.ID) {
			continue
		}
		live := s.routineExecutions(job, executions)
		row := Row{Task: task.Task{ID: job.ID, Title: job.Title, Area: job.Area}, Routine: true, URL: schedule.RoutineURL(job.ID)}
		if s.Store.KeepsTasks() {
			if t, ok := s.routineTask(job.ID); ok && t.Status == task.Doing {
				row.RoutineMatterOngoing = true
				row.URL += "#task"
			}
		}
		if !live.Running.IsZero() {
			row.RoutineExecution = live.Label()
			row.URL = schedule.RoutineURL(job.ID)
			running = append(running, row)
		} else if row.RoutineMatterOngoing {
			matters = append(matters, row)
		}
	}
	shownRuns := min(len(running), shown)
	for _, row := range running[:shownRuns] {
		addSectionRow(sec, row)
	}
	for _, row := range running[shownRuns:] {
		sec.MoreRoutineRuns++
		if row.RoutineMatterOngoing {
			row.RoutineExecution = ""
			row.URL += "#task"
			matters = append(matters, row)
		} else {
			sec.Count++
		}
	}
	for _, row := range matters {
		addSectionRow(sec, row)
	}
}
