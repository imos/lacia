package web

import (
	"crypto/sha256"
	"fmt"
	"log/slog"
	"time"

	"github.com/imos/lacia-system/internal/caller"
	"github.com/imos/lacia-system/internal/handover"
)

const deliveryFailed = "delivery_failed"

func (s *Server) handoverTargetsSubagent(item handover.Handover) bool {
	if s.Sessions == nil || item.Conversation == "" {
		return false
	}
	sess, ok := s.Sessions.Get(item.Conversation)
	return ok && sess.Subagent
}

func (s *Server) failSubagentHandover(id, attempt string, now time.Time, exitCode int) (handover.Handover, error) {
	item, changed, err := s.Handovers.Update(id, func(item *handover.Handover) bool {
		to, err := caller.ParseDestination(item.Next)
		if err != nil || to.Kind != caller.Codex || item.Attempt != attempt || item.Closed() || !item.DeliveredAt.IsZero() || item.Via != "" {
			return false
		}
		if exitCode != 0 && (attempt == "" || item.Started.IsZero() || !item.Ended.IsZero() || item.Runnable()) {
			return false
		}
		item.State, item.Ended, item.ExitCode = handover.Failed, now, exitCode
		return true
	})
	if err != nil {
		return item, err
	}
	if changed {
		s.changed()
	}
	if item.Attempt == attempt && item.State == handover.Failed && !item.FailureHandled {
		err = s.completeHandoverFailure(item)
	}
	return item, err
}

func (s *Server) processHandoverFailure(item handover.Handover, now time.Time) bool {
	if item.State == handover.Failed {
		if !item.FailureHandled {
			if err := s.completeHandoverFailure(item); err != nil {
				slog.Warn("complete handover failure", "id", item.ID, "error", err)
			}
		}
		return true
	}
	if item.Runnable() && s.handoverTargetsSubagent(item) {
		if _, err := s.failSubagentHandover(item.ID, item.Attempt, now, 0); err != nil {
			slog.Warn("reject subagent handover", "id", item.ID, "error", err)
		}
		return true
	}
	if item.FailureFor != "" {
		if !item.Closed() && (item.Stale(now) || !item.Started.IsZero() && now.Sub(item.Started) >= handover.AckWithin) {
			s.skipHandover(item, now, "送り手へのお知らせが届いたか確かめられませんでした。")
		}
		return true
	}
	return false
}

func (s *Server) completeHandoverFailure(item handover.Handover) error {
	why := fmt.Sprintf("タスク%sの%sを%sへ%s", item.TaskID, subject(item), item.DestinationLabel(), item.StatusText())
	if err := s.recordHandoverIssue(item, deliveryFailed, why); err != nil {
		return err
	}
	if item.FailureFor == "" {
		if err := s.queueHandoverFailureNotice(item, why); err != nil {
			return err
		}
	}
	_, changed, err := s.Handovers.Update(item.ID, func(h *handover.Handover) bool {
		h.FailureHandled = true
		return true
	})
	if changed {
		s.changed()
	}
	return err
}

func (s *Server) queueHandoverFailureNotice(item handover.Handover, why string) error {
	t, err := s.Store.Get(item.TaskID)
	if err != nil || t.Status.Closed() || item.FromKey == "" || s.Sessions == nil {
		return nil
	}
	sender, ok := s.Sessions.Get(item.FromKey)
	if !ok || sender.Subagent || !sender.Caller.Known() || s.Now().Sub(sender.Last) >= caller.Active || !s.reachesRunning(sender) {
		return nil
	}
	next, err := s.resolveHandover(sender.Caller.Name())
	if err != nil {
		return nil
	}
	// The state and history can be recovered independently of the outbox save.
	// A stable ID ensures a retry preserves the same delivery reservation.
	sum := sha256.Sum256([]byte("handover failure " + item.ID))
	_, _, err = s.Handovers.Add(handover.Handover{
		ID: fmt.Sprintf("H%x", sum[:12]), TaskID: item.TaskID, Kind: handover.KindNotice,
		Next: next, From: "レイシア", Conversation: sender.Key, ConversationLabel: sender.Label(),
		FailureFor: item.ID,
		Then:       handover.FailureNoticeHeading + fmt.Sprintf("%s受け取りの記録は不要です。詳しい状態は `lacia wait show %s` で確かめられます。", why, item.ID),
	})
	return err
}
