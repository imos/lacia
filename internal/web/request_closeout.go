package web

import (
	"crypto/sha256"
	"fmt"
	"log/slog"

	"github.com/imos/lacia-system/internal/request"
)

func (s *Server) FinishTaskRequest(r request.Request) {
	if s.Requests == nil || !s.Store.KeepsTasks() {
		return
	}
	s.acceptMu.Lock()
	defer s.acceptMu.Unlock()
	if r.IsTaskCloseout() {
		s.finishTaskCloseout(r)
		return
	}
	original, ok := s.Requests.CompletedTaskRequest(r)
	if !ok || !s.shouldReviewTaskRequest(original) {
		return
	}
	digest := sha256.Sum256([]byte(original.ID))
	_, _, err := s.Requests.Add(request.Request{
		ID: fmt.Sprintf("closeout-%x", digest), TaskID: original.TaskID, ParentID: original.ID,
		Kind: request.System, Source: request.TaskCloseout,
		Text: fmt.Sprintf("依頼全体への返事は済みましたが、担当や再開の条件がないままタスクが進行中です。元の依頼のIDは%sです。タスクの本文、補足、履歴と依頼の結果を読んでください。だれかがすでに引き取ったり、待つ条件を登録したりしていれば、そこで終えてください。済んだことと残っていることに合わせて本文と状態を整えてください。このお知らせでは元の作業を繰り返したり、外部へ送信したりしません。", original.ID),
	})
	if err != nil {
		slog.Warn("task closeout not queued", "task", original.TaskID, "request", original.ID, "error", err)
	}
}

// RecoverTaskCloseouts finishes the bookkeeping left by an interrupted
// notice. It does not send the notice again or revisit old ordinary requests.
func (s *Server) RecoverTaskCloseouts() {
	for _, r := range s.Requests.Recent(0, "", true) {
		if r.IsTaskCloseout() && !r.TaskCloseoutHandled {
			s.FinishTaskRequest(r)
		}
	}
}

func (s *Server) finishTaskCloseout(r request.Request) {
	if r.TaskCloseoutHandled || r.Status == request.Queued || r.Status == request.Running {
		return
	}
	original, ok := s.Requests.Get(r.ParentID)
	if ok && original.Kind == request.User && original.TaskID == r.TaskID && s.shouldReviewTaskRequest(original) {
		changed, err := s.Store.ReviewUnfinishedRequest(r.TaskID, original.ID)
		if err != nil {
			slog.Warn("task closeout review failed", "task", r.TaskID, "request", original.ID, "error", err)
			return
		}
		if changed {
			s.changed()
		}
	}
	if err := s.Requests.MarkTaskCloseout(r.ID); err != nil {
		slog.Warn("task closeout result not saved", "task", r.TaskID, "request", r.ID, "error", err)
	}
}

func (s *Server) shouldReviewTaskRequest(original request.Request) bool {
	item, err := s.Store.Get(original.TaskID)
	if err != nil || item.Routine || !s.taskListContext().requestFinished(item) || !s.Requests.LatestTaskRequest(original) {
		return false
	}
	if s.ScheduleDispatch != nil {
		for _, e := range s.ScheduleDispatch.List("") {
			if e.Request != "" && !e.Result.Settled && (e.Request == original.ID || e.Reservation != nil && e.Reservation.Task == original.TaskID) {
				return false
			}
		}
	}
	return true
}
