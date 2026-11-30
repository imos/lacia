package task

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// ReadyWake describes the conditions just consumed. Version is set only
// when the wake needs a separate review and its baseline could be read.
type ReadyWake struct {
	Text    string
	Version string
	Err     error
}

// The wake event is included in the fingerprint, so even two wakes in the
// same second with the same task body have different versions.
func (s *Store) readyReviewVersion(dir string, doc *Doc) (string, error) {
	h := sha256.New()
	for _, name := range []string{NotesFile, HistoryFile} {
		data, err := os.ReadFile(filepath.Join(s.root, dir, name))
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
		fmt.Fprintf(h, "%d:", len(data))
		h.Write(data)
	}
	h.Write([]byte(doc.String()))
	return hex.EncodeToString(h.Sum(nil)), nil
}

// ReadyReview is the proposed edit from the read-only conversation.
// The existing task and the one next condition are written together.
type ReadyReview struct {
	Body  string `json:"body"`
	Note  string `json:"note"`
	After string `json:"after"`
	Run   string `json:"after_run"`
	On    string `json:"resume_on"`
}

// ReadyReviewVersion returns the version the page is showing. Only an
// outstanding request with this version counts as a pending review.
func (s *Store) ReadyReviewVersion(t Task) string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	data, err := os.ReadFile(filepath.Join(s.root, t.Dir, TaskFile))
	if err != nil {
		return ""
	}
	doc, err := ParseDoc(string(data))
	if err != nil || doc.Get("status") != string(Review) {
		return ""
	}
	version, _ := s.readyReviewVersion(t.Dir, &doc)
	return version
}

const ReadyReviewRecorded = "ready_review_recorded"

// ApplyReadyReview compares the wake's version and saves the result under
// the lock used by other task writers. A stale answer leaves no task write.
func (s *Store) ApplyReadyReview(id, version, requestID string, result ReadyReview) (outcome string, err error) {
	current, err := s.Get(id)
	if err != nil {
		return "", err
	}
	result.Note = strings.TrimSpace(result.Note)
	result.Body = strings.TrimSpace(strings.ReplaceAll(result.Body, "\r\n", "\n"))
	if result.Note == "" || len(result.Note) > 4096 || len(result.Body) >= MaxDocSize || strings.HasPrefix(result.Body, "---\n") {
		return "", errors.New("見直しの結果に、短い記録と必要な本文を添えてください")
	}
	result.After = strings.TrimSpace(result.After)
	result.Run = strings.TrimSpace(result.Run)
	result.On = strings.TrimSpace(result.On)
	_, changed, err := s.update(id, func(doc *Doc, now time.Time) (Event, error) {
		if current.Routine || doc.Get("status") != string(Review) {
			return Event{}, nil
		}
		actual, err := s.readyReviewVersion(current.Dir, doc)
		if err != nil || actual != version {
			return Event{}, err
		}
		waiting, err := s.setReadyReviewWait(doc, now, result)
		if err != nil {
			return Event{}, err
		}
		outcome = "kept"
		if result.Body != "" && result.Body != strings.TrimSpace(doc.Body) {
			doc.Body = result.Body + "\n"
			t, err := parseTask(*doc, false)
			if err != nil {
				return Event{}, err
			}
			if strings.TrimSpace(t.Next()) == "" {
				return Event{}, errors.New("見直しの本文に「次にすること」を書いてください")
			}
			if problems := ShapeProblems(t); len(problems) > 0 {
				return Event{}, shapeError(problems)
			}
			outcome = "updated"
		}
		e := Event{Type: EventNote, By: "レイシア", Action: ReadyReviewRecorded, Request: requestID, Value: ptr(outcome), Text: result.Note}
		if waiting {
			e.Type, e.From, e.To = EventStatus, string(Review), string(Waiting)
			e.Text = statusChangeText(Review, Waiting, result.Note)
		}
		return e, nil
	})
	if err != nil {
		return "", err
	}
	if !changed {
		return "stale", nil
	}
	return outcome, nil
}

func (s *Store) setReadyReviewWait(doc *Doc, now time.Time, result ReadyReview) (bool, error) {
	count := 0
	for _, value := range []string{result.After, result.Run, result.On} {
		if value != "" {
			count++
		}
	}
	if count == 0 {
		return false, nil
	}
	if count > 1 || result.Body == "" || result.Body == strings.TrimSpace(doc.Body) {
		return false, errors.New("待ち直すには、条件を1つと書き直した本文を指定してください")
	}
	if result.After != "" {
		ids := ParseIDs(result.After)
		if len(ids) == 0 {
			return false, errors.New("待つタスクのIDを指定してください")
		}
		for _, id := range ids {
			t := s.tasks[id]
			if t == nil || t.Routine || t.Status.Closed() || s.readyWaitLoops(id, doc.Get("id")) {
				return false, fmt.Errorf("%sは、次に待つタスクに指定できません", id)
			}
		}
		doc.Set("after", strings.Join(ids, ", "))
	}
	if result.Run != "" {
		if !validAfterRun(result.Run) {
			return false, errors.New("待つ定期タスクのIDを確かめてください")
		}
		doc.Set("after_run", result.Run)
		doc.Set("after_run_since", now.UTC().Format(time.RFC3339Nano))
	}
	if result.On != "" {
		on, err := parseWhenIn(result.On, s.Location())
		if err != nil || !on.After(now) {
			return false, errors.New("待ち直す日時には、これから来る日時を指定してください")
		}
		doc.Set("resume_on", formatWhenIn(on, s.Location()))
	}
	doc.Set("status", string(Waiting))
	for _, key := range []string{"ready_since", "ready_run_ref", "stopped_at", "owner", "owner_session"} {
		doc.Set(key, "")
	}
	return true, nil
}

// readyWaitLoops follows the conditions that are still open, as in Wake.
func (s *Store) readyWaitLoops(after, id string) bool {
	seen := map[string]bool{}
	next := []string{after}
	for len(next) > 0 {
		at := next[len(next)-1]
		next = next[:len(next)-1]
		if at == id {
			return true
		}
		if t := s.tasks[at]; !seen[at] && t != nil && !t.Status.Closed() {
			seen[at] = true
			next = append(next, t.After...)
		}
	}
	return false
}
