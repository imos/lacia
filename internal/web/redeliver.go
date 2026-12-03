package web

import (
	"fmt"
	"log/slog"
	"path/filepath"
	"strings"
	"time"

	"github.com/imos/lacia-system/internal/caller"
	"github.com/imos/lacia-system/internal/handover"
	"github.com/imos/lacia-system/internal/task"
)

// recentLines is how far back the history of a task is read for the
// conversations that worked on it.
const recentLines = 200

// redeliver takes a message that its conversation did not acknowledge, or
// could not take, to the next conversation: the one that keeps the task,
// the one working on it, or one of the two that wrote in its history most
// recently. With none left, a new conversation takes it. The ones tried
// before may still acknowledge it; the first to do so acts on it.
func (s *Server) redeliver(item handover.Handover, now time.Time, result string) {
	next, found := s.nextConversation(item)
	moved := handover.Try{Key: item.Conversation, Label: item.DestinationLabel(), At: item.DeliveredAt, Result: result}
	if moved.At.IsZero() {
		moved.At = now
	}
	destination := item.Next
	if found {
		resolved, err := s.resolveHandover(next.Caller.Name())
		if err != nil {
			found = false
		} else {
			destination = resolved
		}
	}
	updated, changed, err := s.Handovers.Update(item.ID, func(h *handover.Handover) bool {
		if h.Closed() || h.Conversation != item.Conversation || h.Attempt != item.Attempt {
			return false
		}
		h.Tried = append(h.Tried, moved)
		h.Next, h.Conversation, h.ConversationLabel = destination, "", ""
		if found {
			h.Conversation, h.ConversationLabel = next.Key, next.Label()
		} else {
			var labels []string
			for _, t := range h.Tried {
				labels = append(labels, t.Text())
			}
			h.Then += "\n\n（この" + messageType(*h) + "は、" + strings.Join(labels, "、") + "へ届けましたが、受け取られませんでした。）"
		}
		h.State = handover.Queued
		if !h.Told.IsZero() {
			h.State = handover.Told
		}
		h.Started, h.Runner, h.Attempt, h.Attempts, h.Via = time.Time{}, "", "", 0, ""
		h.DeliveredAt, h.Ended, h.ExitCode, h.TargetEnded = time.Time{}, time.Time{}, 0, time.Time{}
		return true
	})
	if err != nil {
		slog.Warn("redeliver handover", "id", item.ID, "error", err)
		return
	}
	if !changed {
		return
	}
	text := fmt.Sprintf("%sは、%s。", subject(updated), moved.Text())
	if found {
		text += updated.ConversationLabel + "へ届け直します。"
	} else {
		text += "ほかに届ける会話がないので、新しい会話を始めます。"
	}
	s.Store.Log(updated.TaskID, task.Event{Type: task.EventHandover, Handover: updated.ID, Text: text})
	s.changed()
}

// nextConversation picks the conversation to try next for a message.
func (s *Server) nextConversation(item handover.Handover) (caller.Session, bool) {
	t, err := s.Store.Get(item.TaskID)
	if err != nil || t.Status.Closed() || s.Sessions == nil {
		return caller.Session{}, false
	}
	skip := map[string]bool{item.Conversation: true, item.FromKey: true}
	for _, tried := range item.Tried {
		skip[tried.Key] = true
	}
	usable := func(key string) (caller.Session, bool) {
		if key == "" || skip[key] {
			return caller.Session{}, false
		}
		skip[key] = true
		sess, ok := s.Sessions.Get(key)
		if !ok || sess.Subagent || !sess.Caller.Known() || s.Now().Sub(sess.Last) >= caller.Active || !s.reachesRunning(sess) {
			return caller.Session{}, false
		}
		return sess, true
	}
	owner := ""
	if t.Status == task.Doing {
		owner = t.OwnerSession
	}
	for _, key := range []string{t.KeeperSession, owner} {
		if sess, ok := usable(key); ok {
			return sess, true
		}
	}
	// The history names conversations by their labels; a label belongs to
	// one active conversation at a time.
	byLabel := map[string]string{}
	for _, sess := range s.Sessions.List() {
		if !sess.Subagent && s.Now().Sub(sess.Last) < caller.Active {
			byLabel[sess.Label()] = sess.Key
		}
	}
	lines, _ := task.ReadEvents(filepath.Join(s.Store.Root(), t.Dir, s.Store.LogName()))
	seen := 0
	for i := len(lines) - 1; i >= 0 && i >= len(lines)-recentLines && seen < 2; i-- {
		label, _, _ := strings.Cut(lines[i].Event.By, "、")
		key := byLabel[label]
		if key == "" || skip[key] {
			continue
		}
		seen++
		if sess, ok := usable(key); ok {
			return sess, true
		}
	}
	return caller.Session{}, false
}
