package task

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"time"
)

type RoutineMatter struct {
	Key, Text, Token string
}

type routineResolution struct {
	At       time.Time `json:"at"`
	Revision string    `json:"revision,omitempty"`
	Token    string    `json:"token"`
}

func (r routineResolution) blocks(item RoutineAction, observed time.Time) bool {
	return !observed.After(r.At) || !item.Technical && r.Revision == item.Revision
}

func (item RoutineAction) resolutionToken() string {
	hash := sha256.Sum256(fmt.Appendf(nil, "%q\n%q\n%s\n%s", item.Key, item.Revision,
		item.First.UTC().Format(time.RFC3339Nano), item.Last.UTC().Format(time.RFC3339Nano)))
	return fmt.Sprintf("%x", hash[:16])
}

// RoutineReviewVersion covers the body and items the owner saw, even if a
// run finished between reading the task and reading its history.
func RoutineReviewVersion(t Task, lines []Line) string {
	return routineReviewVersion(t.Body, t.routineActions, lines)
}

func routineReviewVersion(body string, state routineActionState, lines []Line) string {
	hash := sha256.New()
	for _, item := range actionList(state) {
		if item.Owner {
			hash.Write([]byte(item.resolutionToken()))
		}
	}
	hash.Write([]byte(body))
	return StatusVersion(lines) + "-" + hex.EncodeToString(hash.Sum(nil))
}

func (s *Store) CompleteRoutineReview(id, version, actor string) (Task, bool, error) {
	if !s.KeepsTasks() {
		return Task{}, false, ErrNoTasks
	}
	t, err := s.Get(id)
	if err != nil {
		return Task{}, false, err
	}
	if !t.Routine {
		return Task{}, false, ErrNotFound
	}
	return s.update(id, func(doc *Doc, now time.Time) (Event, error) {
		if doc.Get("status") != string(Review) {
			return Event{}, nil
		}
		lines, err := s.statusHistory(t.Dir)
		if err != nil {
			return Event{}, err
		}
		state, err := readRoutineActions(*doc)
		if err != nil || routineReviewVersion(doc.Body, state, lines) != version {
			return Event{}, err
		}
		var tokens []string
		for _, item := range state.Items {
			if item.Owner {
				tokens = append(tokens, item.resolutionToken())
			}
		}
		count, err := resolveRoutineMatters(&state, tokens, now)
		if err != nil {
			return Event{}, err
		}
		if count > 0 {
			doc.Body = withRoutineActionBlock(doc.Body, state)
		}
		if count > 0 || state.ManagedReview {
			state.ManagedReview = false
			if err := saveRoutineActionState(doc, state); err != nil {
				return Event{}, err
			}
		}
		return changeStatus(doc, now, Review, Waiting, actor, "確認をお願いしていた用件への対応を完了しました。"), nil
	})
}

// ResolveRoutineMatters checks the versions and writes the resolutions under
// the same lock as run settlement and task edits.
func (s *Store) ResolveRoutineMatters(id string, tokens []string, actor string) (Task, bool, error) {
	if !s.KeepsTasks() {
		return Task{}, false, ErrNoTasks
	}
	t, err := s.Get(id)
	if err != nil {
		return Task{}, false, err
	}
	if !t.Routine {
		return Task{}, false, fmt.Errorf("定期タスクのIDを指定してください")
	}
	return s.update(id, func(doc *Doc, now time.Time) (Event, error) {
		state, err := readRoutineActions(*doc)
		if err != nil {
			return Event{}, err
		}
		if count, err := resolveRoutineMatters(&state, tokens, now); err != nil || count == 0 {
			return Event{}, err
		}
		doc.Body = withRoutineActionBlock(doc.Body, state)
		status := Status(doc.Get("status"))
		wasManaged := state.ManagedReview
		if status == Review && state.ManagedReview {
			state.ManagedReview = false
			for _, item := range state.Items {
				state.ManagedReview = state.ManagedReview || item.Owner
			}
		}
		if err := saveRoutineActionState(doc, state); err != nil {
			return Event{}, err
		}
		const note = "解決を確かめた用件を、対応の一覧から外しました。"
		if status == Review && !state.ManagedReview && wasManaged {
			return changeStatus(doc, now, Review, Waiting, actor, note), nil
		}
		return Event{Type: EventNote, By: actor, Text: note}, nil
	})
}

func resolveRoutineMatters(state *routineActionState, tokens []string, now time.Time) (int, error) {
	current := make(map[string]RoutineAction, len(state.Items))
	for _, item := range state.Items {
		current[item.resolutionToken()] = item
	}
	done := make(map[string]bool, len(state.Resolved))
	for _, resolution := range state.Resolved {
		done[resolution.Token] = true
	}
	if state.Resolved == nil {
		state.Resolved = map[string]routineResolution{}
	}
	count := 0
	for _, token := range tokens {
		if done[token] {
			continue
		}
		item, ok := current[token]
		if !ok {
			return 0, fmt.Errorf("用件の内容が変わりました。現在の用件を読み、解決した項目を確かめ直してください")
		}
		state.Resolved[item.Key] = routineResolution{At: laterObservation(now, item.Last), Revision: item.Revision, Token: token}
		delete(state.Items, item.Key)
		done[token] = true
		count++
	}
	return count, nil
}

func laterObservation(a, b time.Time) time.Time {
	if a.Before(b) {
		return b
	}
	return a
}
