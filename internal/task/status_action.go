package task

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"time"
)

type statusForm struct {
	from               Status
	version, operation string
}

// StatusVersion distinguishes successive visits to the same state, even
// when several transitions are recorded in the same second.
func StatusVersion(lines []Line) string {
	if len(lines) == 0 {
		return "0"
	}
	last := sha256.Sum256([]byte(lines[len(lines)-1].Raw))
	return strconv.Itoa(len(lines)) + "-" + hex.EncodeToString(last[:])
}

func (s *Store) statusHistory(dir string) ([]Line, error) {
	lines, err := ReadEvents(filepath.Join(s.root, dir, HistoryFile))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	return lines, err
}

// SetStatusFrom applies a page action only while the status from that page
// still applies.
func (s *Store) SetStatusFrom(ref string, from, to Status, version, actor string) (Task, bool, error) {
	return s.setStatus(ref, to, actor, "", &statusForm{from: from, version: version})
}

var ErrCompletionStatus = errors.New("確認待ちか完了確認待ちのタスクを選んでください")

// Complete records a unique operation so two completions in the same second
// cannot be confused when one of them is undone.
func (s *Store) Complete(ref string, from Status, version, actor string) (Task, string, error) {
	if from != Review && from != Closing {
		return Task{}, "", ErrCompletionStatus
	}
	operation := rand.Text()
	t, changed, err := s.setStatus(ref, Done, actor, "", &statusForm{from: from, version: version, operation: operation})
	if err != nil || !changed {
		return t, "", err
	}
	return t, operation, nil
}

// CompletionOrigin returns the previous status only while this completion
// is still the last operation recorded on the task. Its own notification
// may be written after the status event.
func CompletionOrigin(lines []Line, operation string) Status {
	for i := len(lines) - 1; operation != "" && i >= 0; i-- {
		line := lines[i]
		e := line.Event
		if !line.OK || e.Operation != operation {
			break
		}
		if e.Type == EventPeer {
			continue
		}
		if from := Status(e.From); e.Type == EventStatus && e.To == string(Done) && (from == Review || from == Closing) {
			return from
		}
		break
	}
	return ""
}

func (s *Store) UndoCompletion(ref, operation, actor string) (Task, bool, error) {
	if s.noTasks {
		return Task{}, false, ErrNoTasks
	}
	t, err := s.Get(ref)
	if err != nil {
		return Task{}, false, err
	}
	return s.update(ref, func(doc *Doc, now time.Time) (Event, error) {
		if t.Routine || doc.Get("status") != string(Done) || operation == "" {
			return Event{}, nil
		}
		lines, err := s.statusHistory(t.Dir)
		if err != nil {
			return Event{}, err
		}
		from := CompletionOrigin(lines, operation)
		if from == "" {
			return Event{}, nil
		}
		return changeStatus(doc, now, Done, from, actor, "直前の完了を取り消しました。"), nil
	})
}
