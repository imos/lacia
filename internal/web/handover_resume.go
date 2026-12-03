package web

import (
	"crypto/sha256"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"github.com/imos/lacia-system/internal/caller"
	"github.com/imos/lacia-system/internal/handover"
	"github.com/imos/lacia-system/internal/task"
	"github.com/imos/lacia-system/internal/wait"
)

func matchesResumeOwner(t task.Task, h handover.Handover) bool {
	return t.Status == task.Doing && t.OwnerSession == h.FromKey && t.OwnerHandover == h.Resume.Claim &&
		(t.KeeperSession == "" || t.KeeperSession == h.FromKey)
}

func endedContinuation(h handover.Handover) bool {
	return !h.Ended.IsZero() && h.LaunchProfile != "" && (h.State == handover.Acked && h.AckedLaunch && !h.IsNotice() || h.Resume != nil && h.State == handover.Skipped)
}

func (s *Server) resumeDue(id string, now time.Time) bool {
	since := now.Add(-wait.WakeWindow)
	starts := s.Handovers.List(func(h handover.Handover) bool {
		return h.TaskID == id && h.Resume != nil && h.Started.After(since)
	})
	return len(starts) < wait.WakeLimit
}

// The reservation ID depends only on the exited delivery. Rebuilding the
// outbox after a restart does not schedule a second conversation.
func resumeID(previous string) string {
	sum := sha256.Sum256([]byte("resume handover " + previous))
	return fmt.Sprintf("H%x", sum[:12])
}

func replacementHandover(previous handover.Handover, now time.Time) handover.Handover {
	next, _ := caller.ParseDestination(previous.Next)
	if next.Place == "" {
		next.Place = "local"
	}
	from, actor, claim, original := previous.AckedKey, previous.AckedLabel, previous.ID, previous.ID
	if previous.Resume != nil {
		original = previous.Resume.Original
	}
	if !previous.AckedLaunch && previous.Resume != nil {
		from, actor, claim = previous.FromKey, previous.From, previous.Resume.Claim
	}
	return handover.Handover{
		ID: resumeID(previous.ID), TaskID: previous.TaskID, Next: next.String(), Created: now,
		FromKey: from, From: actor,
		Resume: &handover.Resumption{Previous: previous.ID, Original: original, Claim: claim, Host: previous.Runner, Profile: previous.LaunchProfile, Home: previous.LaunchHome},
		Then:   fmt.Sprintf("タスクの本文、補足、直近の履歴、保存済みの成果物と、元の申し送り（`lacia wait show %s`）を読んでください。許可の範囲とどこまで済んだかを確かめてから、残っている作業を進めてください。前の操作の結果が分からないときは、元のサービスや記録で確かめてください。成果がすでにある手順や、成否が分からない送信、書き込み、申請の操作を繰り返さないでください。結果は元の申し送りで指定された担当へ返し、次にだれが動くのかを確かめてください。", original),
	}
}

func (s *Server) tickResumptions(items []handover.Handover, now time.Time) {
	pending := make(map[string]bool)
	existing := make(map[string]bool)
	for _, h := range items {
		if h.Resume != nil {
			existing[h.Resume.Previous] = true
			if !h.Closed() {
				t, err := s.Store.Get(h.TaskID)
				if err != nil || !matchesResumeOwner(t, h) && (t.Status != task.Doing || t.OwnerHandover != h.ID) {
					_, _, err := s.Handovers.Update(h.ID, func(item *handover.Handover) bool {
						item.State = handover.Skipped
						return true
					})
					if err != nil {
						slog.Warn("skip stale continuation", "error", err)
					}
					continue
				}
			}
		}
		if !h.IsNotice() && !h.Closed() {
			pending[h.TaskID] = true
		}
	}
	for _, h := range items {
		if !endedContinuation(h) || existing[h.ID] || pending[h.TaskID] {
			continue
		}
		next := replacementHandover(h, now)
		t, err := s.Store.Get(next.TaskID)
		if err != nil || !matchesResumeOwner(t, next) {
			continue
		}
		if _, added, err := s.Handovers.Add(next); err != nil {
			slog.Warn("save continuation after a conversation ended", "error", err)
		} else if added {
			pending[h.TaskID] = true
			s.changed()
		}
	}
}

// Operations are grouped by device and agent, independently of task status.
func (s *Server) continuationHealth(now time.Time) []string {
	if s.Handovers == nil {
		return nil
	}
	type environment struct{ host, agent string }
	type totals struct{ abnormal, normal, unknown, awaitingReceipt int }
	counts := make(map[environment]totals)
	started := make(map[string]bool)
	items := s.Handovers.List(nil)
	for _, h := range items {
		if h.Resume != nil && !h.DeliveredAt.IsZero() {
			started[h.Resume.Previous] = true
		}
	}
	for _, h := range items {
		key := environment{h.Runner, h.Next}
		count := counts[key]
		switch {
		case h.Resume != nil && h.State == handover.Delivered && now.Sub(h.Started) >= handover.AckWithin:
			count.awaitingReceipt++
		case !endedContinuation(h) || !h.Ended.After(now.Add(-wait.WakeWindow)):
			continue
		case h.ExitUnobserved:
			count.unknown++
		case h.ExitCode != 0:
			count.abnormal++
		case started[h.ID]:
			count.normal++
		}
		counts[key] = count
	}
	var notices []string
	for key, count := range counts {
		if count.abnormal+count.unknown >= wait.WakeLimit {
			notices = append(notices, fmt.Sprintf("%sの%sで、直近1時間に異常終了が%d件ありました。正常終了のあとに続きを始めたのは%d件、終了コードが分からなかったのは%d件です。", key.host, key.agent, count.abnormal, count.normal, count.unknown))
		}
		if count.awaitingReceipt > 0 {
			notices = append(notices, fmt.Sprintf("%sの%sでは、続きを予約してから3分以上受け取りを確認できていないものが%d件あります。", key.host, key.agent, count.awaitingReceipt))
		}
	}
	slices.Sort(notices)
	return notices
}
