// Package handover durably delivers messages independently of target watches.
package handover

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/imos/lacia-system/internal/caller"
	"github.com/imos/lacia-system/internal/effect/disk"
)

const (
	KindHandover  = "handover"
	KindNotice    = "notice"
	Queued        = "queued"
	Delivered     = "delivered"
	Acked         = "acked"
	Told          = "told"
	ToldDelivered = "told_delivered"
	Skipped       = "skipped"
	Cancelled     = "cancelled"
	Failed        = "failed"
	Notified      = "notified"
	Grace         = 20 * time.Minute
	StartWithin   = 24 * time.Hour
	// AckWithin is how long a running conversation has to acknowledge a
	// message put into it before it goes to the next one.
	AckWithin = 3 * time.Minute
)

// Try is a conversation a message was taken to and did not reach.
type Try struct {
	Key    string    `json:"key"`
	Label  string    `json:"label"`
	At     time.Time `json:"at"`
	Result string    `json:"result"` // TryTimeout or TryEnded
}

const (
	TryTimeout = "timeout"
	TryEnded   = "ended"
)

func (t Try) Text() string {
	if t.Result == TryEnded {
		return t.Label + "（受け取る前に終わっていました）"
	}
	return t.Label + "（3分以内に受け取りがありませんでした）"
}

// Resumption ties a new delivery to an ended one and to the owner it may replace.
type Resumption struct {
	Previous string `json:"previous"`
	Original string `json:"original"`
	Claim    string `json:"claim"`
	Host     string `json:"host"`
	Profile  string `json:"profile"`
	Home     string `json:"home"`
}

// HomeFingerprint compares settings directories without copying their paths.
func HomeFingerprint(home string) string {
	if home != "" {
		home = filepath.Clean(home)
	}
	sum := sha256.Sum256([]byte(home))
	return hex.EncodeToString(sum[:])
}

type Handover struct {
	Version           int         `json:"schema_version"`
	ID                string      `json:"id"`
	TaskID            string      `json:"task_id"`
	WaitID            string      `json:"wait_id,omitempty"`
	Next              string      `json:"next"`
	Kind              string      `json:"kind,omitempty"`
	Conversation      string      `json:"conversation,omitempty"`
	ConversationLabel string      `json:"conversation_label,omitempty"`
	Then              string      `json:"then"`
	OwnerAction       string      `json:"owner_action,omitempty"`
	From              string      `json:"from"`
	FromKey           string      `json:"from_key,omitempty"`
	OwnerChanges      *int        `json:"owner_changes,omitempty"`
	Via               string      `json:"via,omitempty"`
	State             string      `json:"state"`
	Created           time.Time   `json:"created"`
	Started           time.Time   `json:"started,omitzero"`
	Runner            string      `json:"runner,omitempty"`
	Attempt           string      `json:"attempt,omitempty"`
	Attempts          int         `json:"attempts,omitempty"`
	DeliveredAt       time.Time   `json:"delivered_at,omitzero"`
	Acked             time.Time   `json:"acked,omitzero"`
	AckedBy           string      `json:"acked_by,omitempty"`
	ClaimPending      bool        `json:"claim_pending,omitempty"`
	AckedLabel        string      `json:"acked_label,omitempty"`
	AckedKey          string      `json:"acked_key,omitempty"`
	Resume            *Resumption `json:"resume,omitempty"`
	LaunchProfile     string      `json:"launch_profile,omitempty"`
	AckedLaunch       bool        `json:"acked_launch,omitempty"`
	AckedHome         string      `json:"acked_home,omitempty"`
	LaunchHome        string      `json:"launch_home,omitempty"`
	Ended             time.Time   `json:"ended,omitzero"`
	TargetEnded       time.Time   `json:"target_ended,omitzero"`
	ExitUnobserved    bool        `json:"exit_unobserved,omitempty"`
	ExitCode          int         `json:"exit_code,omitempty"`
	Told              time.Time   `json:"told,omitzero"`
	Skipped           string      `json:"skipped,omitempty"`
	FailureHandled    bool        `json:"failure_handled,omitempty"`
	// FailureFor identifies a notice about an earlier delivery, sent only to its sender.
	FailureFor string `json:"failure_for,omitempty"`
	// Tried lists the conversations the message went to before
	// Conversation. Any of them may still acknowledge it; the first one
	// to do so is the one that acts on it.
	Tried []Try `json:"tried,omitempty"`
}

// TriedBy reports whether the message went to the conversation before.
func (h Handover) TriedBy(key string) bool {
	for _, t := range h.Tried {
		if t.Key == key {
			return true
		}
	}
	return false
}

// Unanswered reports a message put into a running conversation that has not
// acknowledged it in time.
func (h Handover) Unanswered(now time.Time) bool {
	return h.Conversation != "" && (h.State == Delivered || h.State == ToldDelivered) &&
		h.Ended.IsZero() && !h.DeliveredAt.IsZero() && now.Sub(h.DeliveredAt) >= AckWithin
}

func (h Handover) Validate() error {
	if h.TaskID == "" {
		return errors.New("タスクを指定してください")
	}
	if to, err := caller.ParseDestination(h.Next); err != nil || to.Kind == "" {
		return errors.New("届ける先を「場所-種類」、codex、claudeのいずれかで指定してください")
	}
	if strings.TrimSpace(h.Then) == "" {
		return errors.New("申し送りの文章が空です")
	}
	if h.Kind != "" && h.Kind != KindHandover && !h.IsNotice() {
		return errors.New("申し送りの種類は、handoverかnoticeを指定してください")
	}
	if h.IsNotice() && h.OwnerAction != "" {
		return errors.New("連絡には、受け取りが遅れたときに確認待ちに出す操作を指定できません")
	}
	return nil
}
func (h Handover) IsNotice() bool { return h.Kind == KindNotice }

func (h Handover) IsMacCodex() bool { return h.Next == "local-codex" || h.Next == "codex" }

func (h Handover) DestinationLabel() string {
	if h.ConversationLabel != "" {
		return h.ConversationLabel
	}
	return h.Next
}
func (h Handover) Closed() bool {
	return h.State == Acked || h.State == Skipped || h.State == Cancelled || h.State == Failed || h.State == Notified
}
func (h Handover) Runnable() bool { return h.State == Queued || h.State == Told }
func (h Handover) Late(now time.Time) bool {
	return (h.State == Queued || h.State == Delivered) && (!h.Ended.IsZero() || now.Sub(h.Created) >= Grace)
}
func (h Handover) Stale(now time.Time) bool { return h.Runnable() && now.Sub(h.Created) >= StartWithin }
func (h Handover) Target() string {
	if h.FailureFor != "" {
		return "配達失敗のお知らせ"
	}
	if h.IsNotice() {
		return h.From + "からの連絡"
	}
	return h.From + "からの申し送り"
}
func (h Handover) Outcome() string { return h.Then }

// StatusText describes delivery without implying a change to the task.
func (h Handover) StatusText() string {
	if !h.TargetEnded.IsZero() {
		return "指定した会話は、受け取る前に終了しました。"
	}
	if h.IsMacCodex() && !h.Closed() {
		switch {
		case !h.Ended.IsZero() && !h.Runnable():
			return "会話が受け取る前に終了しました。宛先と続け方を確かめてください。"
		case !h.Ended.IsZero():
			return "会話が受け取る前に終了しました。"
		case h.State == ToldDelivered && (!h.DeliveredAt.IsZero() || h.Via != ""):
			return "手元の端末のCodexが受け付けました。会話からの受け取りの知らせが遅れています。"
		case !h.DeliveredAt.IsZero() || h.Via != "":
			return "手元の端末のCodexが受け付けました。会話の受け取りを待っています。"
		case h.State == Told || h.State == ToldDelivered:
			return "手元の端末への到着をまだ確認できていません。受け取りの知らせが遅れています。"
		default:
			return "手元の端末への到着をまだ確認できていません。"
		}
	}
	switch h.State {
	case Delivered:
		return "受け取りの知らせを待っています。"
	case Told:
		return "宛先への配信が遅れています。"
	case ToldDelivered:
		return "受け取りの知らせが遅れています。"
	case Acked:
		return h.AckedBy + " が受け取りました。"
	case Skipped:
		return "続きの開始を見送りました。" + h.Skipped
	case Cancelled:
		return "取り消しました。"
	case Failed:
		return "配達できませんでした。宛先はCodexのサブエージェントです。lacia whoで別の宛先を選んでください。"
	case Notified:
		return "送り手の会話へ配達しました。"
	default:
		return "宛先の会話に届くのを待っています。"
	}
}

func (h Handover) StatusAt() time.Time {
	if h.State == Acked && !h.Acked.IsZero() {
		return h.Acked
	}
	var latest time.Time
	for _, at := range []time.Time{h.Acked, h.TargetEnded, h.Ended, h.DeliveredAt, h.Started, h.Told, h.Created} {
		if at.After(latest) {
			latest = at
		}
	}
	return latest
}

// NeedsReassignment reports a handover that will not be delivered again
// automatically, including an expiry the delivery loop has yet to record.
func (h Handover) NeedsReassignment(now time.Time) bool {
	return h.State == ToldDelivered || h.State == Skipped && !h.Told.IsZero() ||
		h.State == Delivered && h.Late(now) || h.Stale(now)
}

// ConditionText describes the handover as it appears among task conditions.
func (h Handover) ConditionText(now time.Time) string {
	if !h.TargetEnded.IsZero() {
		return "指定した会話が終了しました。新しい宛先を決める必要があります。"
	}
	if h.IsMacCodex() && !h.Closed() && h.Attempt != "" {
		return h.StatusText()
	}
	if h.NeedsReassignment(now) {
		if h.State == Skipped || h.Stale(now) {
			return "期限が過ぎました。再割り当てが必要です。"
		}
		return "受け取りが遅れています。再割り当てが必要です。"
	}
	if h.State == Queued {
		return "宛先の会話に届くのを待っています。"
	}
	return h.StatusText()
}

// RequestedAction becomes visible when the delay or expiry is recorded.
func (h Handover) RequestedAction() string {
	if h.Told.IsZero() || h.State == Acked || h.State == Cancelled {
		return ""
	}
	return h.OwnerAction
}

type Store struct {
	dir *disk.Dir
	Now func() time.Time

	mu    sync.Mutex
	items map[string]*Handover
}

var ErrNotFound = errors.New("その申し送りは見つかりません")

func Open(dir *disk.Dir) (*Store, error) {
	s := &Store{dir: dir, Now: time.Now, items: map[string]*Handover{}}
	paths, err := filepath.Glob(filepath.Join(dir.Path(), "*.json"))
	if err != nil {
		return nil, err
	}
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		var w Handover
		if err := json.Unmarshal(data, &w); err != nil || w.ID == "" {
			slog.Warn("unreadable handover file", "path", path)
			continue
		}
		if w.Version == 1 || w.Version == 2 && w.Resume != nil {
			s.items[w.ID] = &w
		}
	}
	return s, nil
}

func (s *Store) save(w *Handover) error {
	data, err := json.MarshalIndent(w, "", "  ")
	if err != nil {
		return err
	}
	return s.dir.WriteFileNoSync(w.ID+".json", append(data, '\n'), 0o600)
}

// Add creates a message. A wait-derived message has a deterministic ID,
// so a retry after either side of the outbox save returns the same message.
func (s *Store) Add(w Handover) (Handover, bool, error) {
	now := s.Now()
	w.Then = strings.TrimSpace(w.Then)
	if err := w.Validate(); err != nil {
		return Handover{}, false, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if w.WaitID != "" {
		w.ID = "H" + strings.TrimPrefix(w.WaitID, "W")
	}
	if w.ID != "" {
		if old := s.items[w.ID]; old != nil {
			return *old, false, nil
		}
	}
	if w.ID == "" {
		buf := make([]byte, 12)
		if _, err := rand.Read(buf); err != nil {
			return Handover{}, false, err
		}
		w.ID = "H" + hex.EncodeToString(buf)
	}
	w.Version, w.State = 1, Queued
	if w.Resume != nil {
		// A server rolled back to the old protocol must not start this
		// reservation without checking the launch environment.
		w.Version = 2
	}
	if w.Created.IsZero() {
		w.Created = now
	}
	if err := s.save(&w); err != nil {
		return Handover{}, false, err
	}
	s.items[w.ID] = &w
	return w, true, nil
}

func (s *Store) Get(id string) (Handover, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if w := s.items[id]; w != nil {
		return *w, nil
	}
	return Handover{}, ErrNotFound
}

// List returns the handovers that keep, oldest first.
func (s *Store) List(keep func(Handover) bool) []Handover {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []Handover{}
	for _, w := range s.items {
		if keep == nil || keep(*w) {
			out = append(out, *w)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].Created.Equal(out[j].Created) {
			return out[i].Created.Before(out[j].Created)
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// ConditionsByTask groups pending handovers and the latest expired handover
// for each destination and wait. A newer handover supersedes an expiry.
func (s *Store) ConditionsByTask() map[string][]Handover {
	if s == nil {
		return nil
	}
	type destination struct{ task, next, wait, conversation string }
	seen := make(map[destination]bool)
	conditions := make(map[string][]Handover)
	items := s.List(nil)
	for i := len(items) - 1; i >= 0; i-- {
		h := items[i]
		if h.IsNotice() || h.Resume != nil {
			continue
		}
		key := destination{h.TaskID, h.Next, h.WaitID, h.Conversation}
		if !h.Closed() || h.State == Skipped && !h.Told.IsZero() && !seen[key] {
			conditions[h.TaskID] = append(conditions[h.TaskID], h)
		}
		seen[key] = true
	}
	for _, handovers := range conditions {
		slices.Reverse(handovers)
	}
	return conditions
}

// Update changes one handover under the lock. When change returns false,
// nothing is saved. It returns the handover and whether it was changed.
func (s *Store) Update(id string, change func(*Handover) bool) (Handover, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	w := s.items[id]
	if w == nil {
		return Handover{}, false, ErrNotFound
	}
	next := *w
	if !change(&next) {
		return *w, false, nil
	}
	if err := s.save(&next); err != nil {
		return Handover{}, false, err
	}
	s.items[id] = &next
	return next, true, nil
}
