package web

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/imos/lacia-system/internal/caller"
	"github.com/imos/lacia-system/internal/handover"
	"github.com/imos/lacia-system/internal/request"
	"github.com/imos/lacia-system/internal/task"
)

func (s *Server) apiAddHandover(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Task        string `json:"task"`
		Next        string `json:"next"`
		Kind        string `json:"kind"`
		Then        string `json:"then"`
		OwnerAction string `json:"owner_action"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&in); err != nil {
		writeJSON(w, 400, map[string]string{"error": invalidJSONMessage})
		return
	}
	t, err := s.Store.Get(in.Task)
	if err != nil {
		writeJSON(w, 404, map[string]string{"error": "指定したタスクが見つかりません。タスクのIDを確かめてください"})
		return
	}
	if t.Status.Closed() {
		writeJSON(w, 409, map[string]string{"error": "このタスクはすでに閉じているので、申し送りを作れません"})
		return
	}
	sess, known := s.session(r)
	actor := actorFor("", sess, known)
	next := in.Next
	holder, held := s.taskHolder(t, sess.Key)
	held = held && holderMatches(next, holder)
	if held {
		next = holder.Caller.Name()
	} else if next == "" && known && len(sess.Caller.Agents) > 0 {
		next = "codex"
		if sess.Caller.Agents[0].Kind == "codex" {
			next = "claude"
		}
	}
	next, target, err := s.handoverDestination(next)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if held && s.reachesRunning(holder) {
		target = holder
	}
	h := handover.Handover{TaskID: t.ID, Next: next, Kind: in.Kind, Then: in.Then, OwnerAction: summary(in.OwnerAction, 300), From: actor, FromKey: sess.Key}
	if target.Key != "" {
		h.Conversation, h.ConversationLabel = target.Key, target.Label()
	}
	item, added, err := s.addHandover(h)
	if err != nil {
		writeJSON(w, 400, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, 201, map[string]any{"handover": item, "added": added})
}

// taskHolder is the conversation that keeps the task, or else the one
// working on it, when it ran a command lately and is not the one asking.
// Messages about the task go to it, so that they reach the main
// conversation the user talks to.
func (s *Server) taskHolder(t task.Task, asking string) (caller.Session, bool) {
	key := t.KeeperSession
	if key == "" && t.Status == task.Doing {
		key = t.OwnerSession
	}
	if key == "" || key == asking || s.Sessions == nil {
		return caller.Session{}, false
	}
	sess, ok := s.Sessions.Get(key)
	if !ok || sess.Subagent || !sess.Caller.Known() || s.Now().Sub(sess.Last) >= caller.Active {
		return caller.Session{}, false
	}
	return sess, true
}

// holderMatches reports whether a destination without a number names the
// holder: no destination at all, its kind, or its name.
func holderMatches(value string, holder caller.Session) bool {
	if value == "" {
		return true
	}
	to, err := caller.ParseDestination(value)
	return err == nil && to.Kind == holder.Caller.Agents[0].Kind && (to.Place == "" || to.Place == holder.Caller.Place)
}

// reachesRunning reports whether a message can be put into the running
// conversation itself, rather than into a new one. A device's agent does
// that, with `codex queue` or with Claude Code's messages between
// conversations; the server starts a conversation of its own.
func (s *Server) reachesRunning(sess caller.Session) bool {
	return sess.Caller.Place != s.Place
}

func (s *Server) handoverDestination(value string) (string, caller.Session, error) {
	parts := strings.Fields(value)
	if len(parts) != 2 {
		next, err := s.resolveHandover(value)
		return next, caller.Session{}, err
	}
	number, err := strconv.Atoi(parts[1])
	to, _ := caller.ParseDestination(parts[0])
	if err != nil || number < 1 || to.Kind == "" || to.Place == "" || to.Place == s.Place {
		return "", caller.Session{}, errors.New("会話を指定するときは、local-codex 2やlocal-claude 7のように、登録した端末の会話の名前と番号を書いてください")
	}
	if s.Sessions != nil {
		for _, candidate := range s.Sessions.List() {
			if candidate.Name == parts[0] && candidate.Number == number && s.Now().Sub(candidate.Last) < caller.Active {
				if candidate.Subagent {
					return "", caller.Session{}, fmt.Errorf("%sはCodexのサブエージェントです。lacia whoで別の宛先を選んでください", value)
				}
				next, err := s.resolveHandover(parts[0])
				return next, candidate, err
			}
		}
	}
	return "", caller.Session{}, fmt.Errorf("%sの会話が見つかりません。lacia whoで会話の名前を確かめてください", value)
}

func (s *Server) addHandover(h handover.Handover) (handover.Handover, bool, error) {
	if s.Handovers == nil {
		return handover.Handover{}, false, errors.New("申し送りを受け付けていません")
	}
	if !h.IsNotice() && h.WaitID == "" {
		if t, err := s.Store.Get(h.TaskID); err == nil && t.KeeperSession != "" && t.KeeperSession != h.FromKey {
			return handover.Handover{}, false, fmt.Errorf("%sは、%sが受け持っています。用件をlacia task note %sで履歴に書いてください。知らせるときは、--noticeを付けてください", t.ID, t.Keeper, t.ID)
		}
	}
	if h.Next == "local-codex" && !h.IsNotice() {
		n, err := s.Store.HandoverCheckpoint(h.TaskID, h.FromKey)
		if err != nil {
			return handover.Handover{}, false, err
		}
		h.OwnerChanges = &n
	}
	item, added, err := s.Handovers.Add(h)
	if err == nil && added {
		label := nextLabel(item.Next)
		if item.ConversationLabel != "" {
			label = item.ConversationLabel
		}
		s.Store.Log(item.TaskID, task.Event{Type: task.EventHandover, Handover: item.ID, By: item.From, Text: fmt.Sprintf("%sから%sへの%s%sを預かりました。\n%s", item.From, label, messageType(item), item.ID, summary(item.Then, 200))})
		s.changed()
	}
	return item, added, err
}
func (s *Server) apiHandovers(w http.ResponseWriter, r *http.Request) {
	id, all := r.URL.Query().Get("task"), r.URL.Query().Get("all") != ""
	place := r.URL.Query().Get("place")
	if place != "" && !s.workerAllowed(r, place) {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "登録した端末の認証が必要です"})
		return
	}
	if v, ok := s.Store.Resolve(id); ok {
		id = v
	}
	items := s.Handovers.List(func(h handover.Handover) bool {
		to, _ := caller.ParseDestination(h.Next)
		return (place == "" || to.Place == place || to.Place == "" && place == "local") &&
			(id == "" || h.TaskID == id) && (all || !h.Closed())
	})
	for i := range items {
		items[i] = s.handoverView(r, items[i])
	}
	writeJSON(w, 200, items)
}

// Only the registered worker needs the dispatch credential to reconcile its
// journal. A conversation's caller header does not authenticate that worker.
func (s *Server) handoverView(r *http.Request, item handover.Handover) handover.Handover {
	to, _ := caller.ParseDestination(item.Next)
	if s.AuthorizeHandover == nil || to.Place == "" || to.Place == s.Place || !s.workerAllowed(r, to.Place) {
		item.Attempt = ""
	}
	return item
}

func (s *Server) workerAllowed(r *http.Request, place string) bool {
	if s.AuthorizeHandover == nil {
		return true
	}
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	return ok && token != "" && s.AuthorizeHandover(place, token)
}

func (s *Server) apiHandover(w http.ResponseWriter, r *http.Request) {
	item, err := s.Handovers.Get(r.PathValue("id"))
	if err != nil {
		writeJSON(w, 404, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, 200, s.handoverView(r, item))
}

// handoverUpdate is the body of a request that moves a handover along. One
// of Start, Via, End, Ack and Cancel says which step it reports.
type handoverUpdate struct {
	Start            string // the host whose runner takes the continuation
	Place            string // the configured place requesting the handover
	End              *int   // exit code of the runner's process
	Tail             string // last words of that process
	LaunchProfile    string `json:"launch_profile"`
	LaunchHome       string `json:"launch_home"`
	ExitUnobserved   bool   `json:"exit_unobserved"`
	Via              string // where the runner delivered the continuation
	Attempt          string // identifies a dispatch attempt across connection failures
	TargetEnded      bool   `json:"target_ended"`
	RejectedSubagent bool   `json:"rejected_subagent"`
	Ack, Cancel      bool
}

// apiUpdateHandover moves a handover one step along. A step returns replied
// when it has already written the response; otherwise this function answers
// with the item or the error.
func (s *Server) apiUpdateHandover(w http.ResponseWriter, r *http.Request) {
	s.handoverMu.Lock()
	defer s.handoverMu.Unlock()
	var in handoverUpdate
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&in); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": invalidJSONMessage})
		return
	}
	id := r.PathValue("id")
	sess, known := s.session(r)
	actor := actorFor("", sess, known)
	now := s.Now()
	var item handover.Handover
	var replied bool
	var err error
	switch {
	case in.Start != "":
		item, replied, err = s.startHandover(w, r, id, in, now)
	case in.Via != "":
		item, replied, err = s.recordHandoverVia(w, r, id, in, now)
	case in.TargetEnded:
		item, replied, err = s.recordHandoverTargetEnded(w, r, id, now)
	case in.End != nil:
		item, replied, err = s.recordHandoverEnd(w, r, id, in, now)
	case in.Ack:
		item, replied, err = s.ackHandover(w, id, sess, known, actor, in.Attempt, now)
	case in.Cancel:
		item, err = s.cancelHandover(id, actor)
	default:
		err = errors.New("start、via、end、target_ended、ack、cancelのどれかを指定してください")
	}
	if replied {
		return
	}
	if errors.Is(err, handover.ErrNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, s.handoverView(r, item))
}

func (s *Server) startHandover(w http.ResponseWriter, r *http.Request, id string, in handoverUpdate, now time.Time) (handover.Handover, bool, error) {
	existing, getErr := s.Handovers.Get(id)
	if getErr != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": getErr.Error()})
		return handover.Handover{}, true, nil
	}
	to, _ := caller.ParseDestination(existing.Next)
	if to.Place != "" && in.Place == to.Place && to.Place != s.Place && !s.workerAllowed(r, to.Place) {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "登録した端末の認証が必要です"})
		return handover.Handover{}, true, nil
	}
	if existing.Resume != nil {
		t, err := s.Store.Get(existing.TaskID)
		if err != nil || !matchesResumeOwner(t, existing) || in.Start != existing.Resume.Host || in.Attempt == "" || in.LaunchProfile != existing.Resume.Profile ||
			existing.Runnable() && !s.resumeDue(existing.TaskID, now) {
			return staleHandoverAttempt(w, existing)
		}
	}
	if in.Attempt != "" && existing.Attempt == in.Attempt {
		if existing.Runner == in.Start && (in.Place == to.Place || to.Place == "") &&
			!existing.Closed() && !existing.Runnable() && existing.Ended.IsZero() {
			return existing, false, nil
		}
		return staleHandoverAttempt(w, existing)
	}
	if existing.Stale(now) && (to.Place == "" || to.Place == in.Place && to.Place != s.Place) {
		if err := s.expireHandover(existing, now); err != nil {
			slog.Warn("record expired handover", "id", id, "error", err)
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "期限を過ぎた申し送りの結果を保存できませんでした"})
			return handover.Handover{}, true, nil
		}
		writeJSON(w, http.StatusConflict, map[string]string{"error": "申し送りから24時間を過ぎたため、続きを始めません"})
		return handover.Handover{}, true, nil
	}
	if existing.Runnable() && to.Place == in.Place && to.Place != s.Place && s.handoverTargetsSubagent(existing) {
		item, err := s.failSubagentHandover(existing.ID, existing.Attempt, now, 0)
		if err != nil {
			return item, false, err
		}
		return staleHandoverAttempt(w, item)
	}
	if (existing.Next == "local-codex" || existing.Resume != nil) && !existing.IsNotice() &&
		len(s.Handovers.List(func(other handover.Handover) bool {
			return other.ID != id && other.TaskID == existing.TaskID && !other.IsNotice() &&
				!other.Closed() && !other.Runnable() && !other.Started.IsZero() && other.Ended.IsZero()
		})) > 0 {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "このタスクの別の申し送りが受け取りを待っています"})
		return existing, true, nil
	}
	skipped := ""
	item, changed, err := s.Handovers.Update(id, func(item *handover.Handover) bool {
		to, err := caller.ParseDestination(item.Next)
		if !item.Runnable() || err != nil || to.Place != "" && (to.Place != in.Place || to.Place == s.Place) {
			return false
		}
		// The user, or another conversation, may have taken the task
		// up while the destination was offline.
		t, terr := s.Store.Get(item.TaskID)
		if item.Resume != nil && (terr != nil || !matchesResumeOwner(t, *item)) {
			return false
		}
		if terr != nil || t.Status.Closed() {
			item.State = handover.Skipped
			item.Skipped, skipped = closedHandover, item.ID
			return true
		}
		// One conversation at a time works on a task. While another
		// is at it, the continuation waits its turn.
		if item.Resume == nil && t.Status == task.Doing && !item.IsNotice() && (item.WaitID != "" || item.Next == "local-codex" && t.OwnerSession != "") {
			return false
		}
		if item.OwnerChanges != nil {
			changes, err := s.Store.HandoverCheckpoint(item.TaskID, item.FromKey)
			if err != nil || changes != *item.OwnerChanges {
				return false
			}
		}
		item.State = handover.Delivered
		item.Started, item.Runner = now, in.Start
		item.Attempt, item.Via = in.Attempt, ""
		if in.Attempt != "" {
			item.Attempts++
		}
		item.DeliveredAt, item.Ended, item.ExitCode = time.Time{}, time.Time{}, 0
		return true
	})
	if err == nil && skipped != "" {
		s.Store.Log(item.TaskID, task.Event{Type: task.EventHandover, Handover: item.ID, Text: fmt.Sprintf("申し送り%sの続きは、始めませんでした。%s", item.ID, item.Skipped)})
		s.changed()
		changed = false
	}
	if err == nil && !changed {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "この申し送りの続きは、いまは始められません"})
		return item, true, nil
	}
	return item, false, err
}

func (s *Server) recordHandoverVia(w http.ResponseWriter, r *http.Request, id string, in handoverUpdate, now time.Time) (handover.Handover, bool, error) {
	if !s.handoverReportAllowed(w, r, id) {
		return handover.Handover{}, true, nil
	}
	item, changed, err := s.Handovers.Update(id, func(item *handover.Handover) bool {
		if item.Attempt != in.Attempt || item.Started.IsZero() || !item.Ended.IsZero() || item.Via != "" || item.State == handover.Failed {
			return false
		}
		item.Via, item.DeliveredAt = summary(in.Via, 200), now
		if item.FailureFor != "" && item.State != handover.Cancelled {
			item.State, item.Skipped = handover.Notified, ""
		}
		return true
	})
	if err == nil && item.Attempt != in.Attempt {
		return staleHandoverAttempt(w, item)
	}
	if err == nil && changed && item.Resume == nil {
		s.Store.Log(item.TaskID, task.Event{Type: task.EventHandover, Handover: item.ID, Text: fmt.Sprintf("%sの届け方を記録しました。\n%s", subject(item), item.Via)})
		s.changed()
	}
	return item, false, err
}

func (s *Server) recordHandoverEnd(w http.ResponseWriter, r *http.Request, id string, in handoverUpdate, now time.Time) (handover.Handover, bool, error) {
	if !s.handoverReportAllowed(w, r, id) {
		return handover.Handover{}, true, nil
	}
	if in.RejectedSubagent && *in.End != 0 {
		item, err := s.failSubagentHandover(id, in.Attempt, now, *in.End)
		if err == nil && item.Attempt != in.Attempt {
			return staleHandoverAttempt(w, item)
		}
		return item, false, err
	}
	item, changed, err := s.Handovers.Update(id, func(item *handover.Handover) bool {
		if item.Attempt != in.Attempt || item.Started.IsZero() || !item.Ended.IsZero() {
			return false
		}
		item.Ended, item.ExitCode, item.ExitUnobserved = now, *in.End, in.ExitUnobserved
		if len(in.LaunchProfile) == 64 {
			if _, err := hex.DecodeString(in.LaunchProfile); err == nil && (in.LaunchHome == item.AckedHome && item.AckedHome != "" || item.Resume != nil && in.LaunchHome == item.Resume.Home && in.LaunchProfile == item.Resume.Profile) {
				item.LaunchProfile, item.LaunchHome = in.LaunchProfile, in.LaunchHome
			}
		}
		if item.Resume != nil {
			if !item.Closed() {
				// The task write may have survived a restart before the receipt.
				t, err := s.Store.Get(item.TaskID)
				if err == nil && t.Status == task.Doing && t.OwnerHandover == item.ID {
					item.Acked, item.AckedKey, item.AckedLabel = now, t.OwnerSession, t.Owner
					item.AckedBy, item.AckedLaunch, item.AckedHome, item.State = t.Owner, true, item.Resume.Home, handover.Acked
					return true
				}
				item.State = handover.Skipped
			}
			return true
		}
		if item.FailureFor != "" && !item.Closed() {
			item.State, item.Skipped = handover.Skipped, "送り手へのお知らせを届けられませんでした。"
		}
		if item.Attempt != "" && item.Attempts < 2 && item.IsMacCodex() && !item.Closed() &&
			(item.Conversation == "" || item.Via == "") {
			if item.Told.IsZero() {
				item.State = handover.Queued
			} else {
				item.State = handover.Told
			}
		}
		return true
	})
	if err == nil && item.Attempt != in.Attempt {
		return staleHandoverAttempt(w, item)
	}
	if err == nil && changed {
		if item.Resume == nil && !(item.AckedLaunch && item.LaunchProfile != "" && !item.IsNotice()) {
			s.logHandoverExit(item, in.Tail)
		}
		s.tickHandoversLocked(now)
		s.changed()
	}
	return item, false, err
}

func (s *Server) logHandoverExit(item handover.Handover, output string) {
	entry := fmt.Sprintf("%sのために始めた会話が、終了コード%dで終わりました。", subject(item), item.ExitCode)
	if item.FailureFor != "" {
		entry = fmt.Sprintf("%sを送り手の会話に届けられませんでした。", subject(item))
	}
	if tail := summary(output, 300); tail != "" && item.Acked.IsZero() {
		entry += "最後の出力は、次のとおりです。\n" + tail
	}
	s.Store.Log(item.TaskID, task.Event{Type: task.EventHandover, Handover: item.ID, Text: entry})
}

func staleHandoverAttempt(w http.ResponseWriter, item handover.Handover) (handover.Handover, bool, error) {
	writeJSON(w, http.StatusConflict, map[string]string{"error": "この配送の試行はすでに終わっています"})
	return item, true, nil
}

func (s *Server) recordHandoverTargetEnded(w http.ResponseWriter, r *http.Request, id string, now time.Time) (handover.Handover, bool, error) {
	if !s.handoverReportAllowed(w, r, id) {
		return handover.Handover{}, true, nil
	}
	item, err := s.Handovers.Get(id)
	if err != nil || item.Closed() || item.Conversation == "" {
		return item, false, err
	}
	if item.FailureFor != "" {
		s.skipHandover(item, now, "送り手の会話が終了しました。")
	} else {
		s.redeliver(item, now, handover.TryEnded)
	}
	item, err = s.Handovers.Get(id)
	return item, false, err
}

func (s *Server) ackHandover(w http.ResponseWriter, id string, sess caller.Session, known bool, actor, attempt string, now time.Time) (handover.Handover, bool, error) {
	item, err := s.Handovers.Get(id)
	if err != nil {
		return item, false, err
	}
	to, err := caller.ParseDestination(item.Next)
	tried := known && item.TriedBy(sess.Key)
	launched := known && !sess.Subagent && attempt != "" && attempt == item.Attempt &&
		sess.Caller.Host == item.Runner && item.Conversation == "" && !item.Started.IsZero() && sess.Caller.Place != s.Place
	home := ""
	if launched {
		home = handover.HomeFingerprint(sess.Caller.Agents[0].Home)
	}
	if item.Resume != nil && (!launched || !item.Ended.IsZero() || home != item.Resume.Home) {
		return staleHandoverAttempt(w, item)
	}
	if item.Closed() || item.FailureFor != "" || err != nil || !tried && (to.Place != "" && (!known || sess.Caller.Name() != to.String()) ||
		item.Conversation != "" && item.Conversation != sess.Key) {
		s.refuseHandoverAck(w, item, sess, actor)
		return item, true, nil
	}
	guarded := item.Resume != nil || item.Next == "local-codex" && !item.IsNotice()
	if guarded {
		owner := task.Owner{Label: sess.Label(), Session: sess.Key}
		var changed bool
		var err error
		if item.Resume != nil {
			_, changed, err = s.Store.ResumeHandover(item.TaskID, owner, item.FromKey, actor, id, item.Resume.Claim)
		} else {
			_, changed, err = s.Store.ClaimHandover(item.TaskID, owner, item.FromKey, actor, id, item.OwnerChanges)
		}
		if changed {
			s.changed()
		}
		if err != nil {
			if errors.Is(err, task.ErrHandoverClosed) && item.Resume == nil {
				s.skipHandover(item, now, closedHandover)
			}
			if errors.Is(err, task.ErrTaken) && item.Resume == nil {
				s.skipHandover(item, now, task.ErrTaken.Error()+"。")
			}
			if errors.Is(err, task.ErrHandoverBusy) || errors.Is(err, task.ErrHandoverChanged) || errors.Is(err, task.ErrHandoverClosed) || errors.Is(err, task.ErrTaken) {
				writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
			} else {
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			}
			return item, true, nil
		}
	} else if t, err := s.Store.Get(item.TaskID); err != nil || t.Status.Closed() {
		s.refuseHandoverAck(w, item, sess, actor)
		return item, true, nil
	}
	item, changed, err := s.Handovers.Update(id, func(item *handover.Handover) bool {
		item.ClaimPending = known && !guarded && !item.IsNotice()
		item.AckedLabel = sess.Label()
		item.State = handover.Acked
		item.AckedKey = sess.Key
		item.Acked, item.AckedBy = now, actor
		item.AckedLaunch, item.AckedHome = launched, home
		return true
	})
	if err != nil {
		slog.Warn("save handover receipt", "id", id, "error", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "申し送りの受け取りを保存できませんでした。同じ会話から受け取りを再試行してください"})
		return item, true, nil
	}
	if changed {
		if err := s.applyHandoverClaim(item); err != nil {
			writeJSON(w, 500, map[string]string{"error": err.Error()})
			return item, true, nil
		}
		if now, err := s.Handovers.Get(id); err == nil && now.State == handover.Skipped {
			writeJSON(w, http.StatusConflict, map[string]string{"error": now.Skipped})
			return now, true, nil
		}
		if !guarded {
			s.Store.Log(item.TaskID, task.Event{Type: task.EventHandover, Handover: item.ID, By: actor, Text: subject(item) + " を受け取りました。"})
		}
		s.changed()
	}
	return item, false, err
}

// refuseHandoverAck answers an ack that changed nothing.
func (s *Server) refuseHandoverAck(w http.ResponseWriter, item handover.Handover, sess caller.Session, actor string) {
	message := "申し送り " + item.ID + " は、いまは受け取れません。タスクと申し送りの状態を確かめてください。"
	switch {
	case item.State == handover.Cancelled:
		message = subject(item) + " は、取り消されています。続きを始めないでください。"
	case item.State == handover.Skipped:
		message = subject(item) + " は、見送りになりました。続きを始めないでください。"
	case item.State == handover.Acked && item.AckedKey == sess.Key && (sess.Key != "" || item.AckedBy == actor):
		if item.Resume != nil || item.Next == "local-codex" && !item.IsNotice() {
			t, err := s.Store.Get(item.TaskID)
			if err != nil || t.Status != task.Doing || t.OwnerSession != sess.Key {
				writeJSON(w, http.StatusConflict, map[string]string{"error": "受け取りは記録されています。タスクの現在の担当と状態を確かめてください"})
				return
			}
		}
		if err := s.applyHandoverClaim(item); err != nil {
			writeJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
		item.Attempt = ""
		writeJSON(w, http.StatusOK, item) // said twice by the same conversation
		return
	case !item.Acked.IsZero():
		// Two conversations must not both do the work.
		message = fmt.Sprintf("%sは、すでに%sが受け取りました。この会話では、続きを始めないでください。", subject(item), item.AckedBy)
	}
	writeJSON(w, http.StatusConflict, map[string]string{"error": message})
}

func (s *Server) cancelHandover(id, actor string) (handover.Handover, error) {
	item, changed, err := s.Handovers.Update(id, func(item *handover.Handover) bool {
		if item.Closed() {
			return false
		}
		item.State = handover.Cancelled

		return true
	})
	if err == nil && changed {
		s.Store.Log(item.TaskID, task.Event{Type: task.EventHandover, Handover: item.ID, By: actor, Text: fmt.Sprintf("申し送り%sを取り消しました。", item.ID)})
		s.changed()
	}
	return item, err
}

func (s *Server) handoverReportAllowed(w http.ResponseWriter, r *http.Request, id string) bool {
	h, err := s.Handovers.Get(id)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
		return false
	}
	to, err := caller.ParseDestination(h.Next)
	if err == nil && (to.Place == "" || to.Place != s.Place && s.workerAllowed(r, to.Place)) {
		return true
	}
	writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "登録した端末の認証が必要です"})
	return false
}

func messageType(item handover.Handover) string {
	if item.FailureFor != "" {
		return "配達失敗のお知らせ"
	}
	if item.IsNotice() {
		return "連絡"
	}
	return "申し送り"
}

func subject(item handover.Handover) string { return messageType(item) + " " + item.ID }
func (s *Server) applyHandoverClaim(h handover.Handover) error {
	if !h.ClaimPending {
		return nil
	}
	t, err := s.Store.Get(h.TaskID)
	if err != nil {
		return err
	}
	owner := task.Owner{Label: h.AckedLabel, Session: h.AckedKey}
	var skipped string
	switch {
	case h.IsNotice():
	case h.Next == "local-codex" && (t.Status != task.Doing || t.OwnerSession != h.AckedKey):
		_, _, err = s.Store.ClaimHandover(h.TaskID, owner, h.FromKey, h.AckedBy, h.ID, h.OwnerChanges)
		if errors.Is(err, task.ErrHandoverBusy) || errors.Is(err, task.ErrHandoverClosed) || errors.Is(err, task.ErrHandoverChanged) || errors.Is(err, task.ErrTaken) {
			skipped, err = err.Error()+"。", nil
		}
	case h.Next != "local-codex" && !t.Status.Closed():
		_, _, err = s.Store.ClaimFrom(h.TaskID, owner, h.FromKey, h.AckedBy, subject(h)+" を受け取りました。", h.ID)
		if errors.Is(err, task.ErrTaken) {
			skipped, err = err.Error()+"。", nil
		}
	}
	if err != nil {
		return err
	}
	_, changed, err := s.Handovers.Update(h.ID, func(h *handover.Handover) bool {
		if !h.ClaimPending {
			return false
		}
		h.ClaimPending = false
		if skipped != "" {
			h.State, h.Skipped = handover.Skipped, skipped
			if h.Told.IsZero() {
				h.Told = s.Now()
			}
		}
		return true
	})
	if changed {
		if skipped != "" {
			s.Store.Log(h.TaskID, task.Event{Type: task.EventHandover, Handover: h.ID, By: h.AckedBy, Text: subject(h) + "を見送りました。" + skipped})
		}
		s.changed()
	}
	return err
}

const closedHandover = "タスクは、すでに閉じていました。"

func (s *Server) skipHandover(item handover.Handover, now time.Time, why string) {
	_, changed, err := s.Handovers.Update(item.ID, func(item *handover.Handover) bool {
		if item.Closed() {
			return false
		}
		item.State, item.Skipped, item.Told = handover.Skipped, why, now
		return true
	})
	if err != nil {
		slog.Warn("record skipped handover", "id", item.ID, "error", err)
	}
	if changed {
		s.Store.Log(item.TaskID, task.Event{Type: task.EventHandover, Handover: item.ID, Text: subject(item) + "を見送りました。" + why})
		s.changed()
	}
}
func (s *Server) tickHandovers(now time.Time) {
	s.handoverMu.Lock()
	defer s.handoverMu.Unlock()
	s.tickHandoversLocked(now)
}
func (s *Server) tickHandoversLocked(now time.Time) {
	if s.Handovers == nil {
		return
	}
	items := s.Handovers.List(nil)
	s.tickResumptions(items, now)
	for _, item := range items {
		if item.Resume != nil {
			continue
		}
		if s.processHandoverFailure(item, now) {
			continue
		}
		if item.State == handover.Acked {
			if err := s.applyHandoverClaim(item); err != nil {
				slog.Error("repair handover claim", "id", item.ID, "error", err)
			}
			continue
		}
		if item.Stale(now) {
			if err := s.expireHandover(item, now); err != nil {
				slog.Warn("record expired handover", "id", item.ID, "error", err)
			}
			continue
		}
		if item.Unanswered(now) {
			s.redeliver(item, now, handover.TryTimeout)
			continue
		}

		item = s.deliverServerHandover(item)
		if !item.Late(now) {
			continue
		}
		why := subject(item) + " の受け取りの知らせが、まだ届いていません。"
		switch {
		case !item.Ended.IsZero():
			why += "続きの会話は、受け取りを知らせないまま終わりました。"
		case item.Via != "":
			why += "\n届け方の記録\n" + item.Via
		case item.Runnable() && !item.IsNotice() && s.doing(item.TaskID):
			why += "タスクが進行中なので、続きの会話は始めていません。lacia wait ack " + item.ID + " で受け取れます。"
		default:
			why += "宛先の会話へまだ届けられていません。"
		}
		why += "\n申し送りの内容\n" + summary(item.Then, 500)
		if err := s.recordHandoverIssue(item, "delayed", why); err != nil {
			slog.Warn("record delayed handover", "id", item.ID, "error", err)
			continue
		}
		if _, changed, err := s.Handovers.Update(item.ID, func(h *handover.Handover) bool {
			if !h.Late(now) {
				return false
			}
			if h.State == handover.Delivered {
				h.State = handover.ToldDelivered
			} else {
				h.State = handover.Told
			}
			if h.Told.IsZero() {
				h.Told = now
			}
			return true
		}); err != nil {
			slog.Warn("save delayed handover", "id", item.ID, "error", err)
		} else if changed {
			s.changed()
		}
	}
}

func (s *Server) expireHandover(item handover.Handover, now time.Time) error {
	why := subject(item) + " を受け付けてから24時間たったため、続きを始めませんでした。"
	if err := s.recordHandoverIssue(item, "expired", why); err != nil {
		return err
	}
	_, changed, err := s.Handovers.Update(item.ID, func(h *handover.Handover) bool {
		if !h.Stale(now) {
			return false
		}
		h.State = handover.Skipped
		h.Skipped = "申し送りを受け付けてから24時間以内に、続きを始められませんでした。"
		if h.Told.IsZero() {
			h.Told = now
		}
		return true
	})
	if changed {
		s.changed()
	}
	return err
}

func (s *Server) recordHandoverIssue(item handover.Handover, action, why string) error {
	t, err := s.Store.Get(item.TaskID)
	if err != nil || t.Status.Closed() && action != deliveryFailed {
		if errors.Is(err, task.ErrNotFound) {
			return nil
		}
		return err
	}
	// The history is written before the delivery state. If the server stops
	// between the two writes, reuse the existing entry when retrying.
	events, err := task.ReadEvents(filepath.Join(s.Store.Root(), t.Dir, s.Store.LogName()))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	for _, event := range events {
		if event.OK && event.Event.Handover == item.ID && event.Event.Action == action {
			return nil
		}
	}
	event := task.Event{Type: task.EventHandover, Wait: item.WaitID, Handover: item.ID, Action: action, Text: why}
	if action != deliveryFailed && item.OwnerAction != "" && item.Told.IsZero() {
		event.Text += "\nお願いすること\n" + item.OwnerAction
		_, _, err := s.Store.ReadyForHandover(item.TaskID, event)
		return err
	}
	return s.Store.Log(item.TaskID, event)
}

// The local queue is an outbox keyed by handover ID. If the server stops
// after queuing and before updating the handover, it finds the same request.
func (s *Server) deliverServerHandover(h handover.Handover) handover.Handover {
	to, err := caller.ParseDestination(h.Next)
	if err != nil || to.Place == "" || to.Place != s.Place || s.Requests == nil {
		return h
	}
	id := "handover-" + h.ID
	run, queued := s.Requests.Get(id)
	if h.Runnable() && !queued {
		t, err := s.Store.Get(h.TaskID)
		if err != nil || t.Status.Closed() || t.Status == task.Doing && h.WaitID != "" {
			return h
		}
		run, _, err = s.Requests.Add(request.Request{ID: id, TaskID: h.TaskID, Kind: request.System, Source: "申し送り", Agent: to.Kind, Side: true, Text: handover.ServerPrompt(h)})
		if err != nil {
			slog.Error("queue server handover", "id", h.ID, "error", err)
			return h
		}
		queued = true
	}
	if !queued {
		return h
	}
	updated, changed, err := s.Handovers.Update(h.ID, func(item *handover.Handover) bool {
		changed := false
		if item.Runnable() {
			item.State, item.Started, item.Runner = handover.Delivered, run.Created, s.Place
			item.Via = to.String() + " の会話へ届けました。"
			changed = true
		}
		if item.Ended.IsZero() && !run.Finished.IsZero() {
			item.Ended = run.Finished
			if run.Status != request.Done {
				item.ExitCode = 1
			}
			changed = true
		}
		return changed
	})
	if err != nil {
		slog.Error("record server handover", "id", h.ID, "error", err)
		return h
	}
	if changed {
		s.changed()
	}
	return updated
}

func (s *Server) handoversOf(id string) []handover.Handover {
	if s.Handovers == nil {
		return nil
	}
	return s.Handovers.List(func(h handover.Handover) bool {
		return h.TaskID == id && h.Resume == nil
	})
}
