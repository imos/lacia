package task

import (
	"strings"
	"time"
)

const unfinishedRequestReview = "unfinished_request_review"

// CanReviewUnfinishedRequest reports whether the task has no current owner
// or recorded condition that already tells the server how it will continue.
func (t Task) CanReviewUnfinishedRequest() bool {
	return t.Status == Doing && t.Owner == "" && t.OwnerSession == "" &&
		t.Keeper == "" && t.KeeperSession == "" && !t.HasReadyConditions()
}

// ReviewUnfinishedRequest moves the task to the attention list if the last
// check still applies. Recheck it against task writers while holding the
// store lock, and tie the change to the original request in the history.
func (s *Store) ReviewUnfinishedRequest(id, requestID string) (bool, error) {
	item, err := s.Get(id)
	if err != nil {
		return false, err
	}
	_, changed, err := s.update(id, func(doc *Doc, now time.Time) (Event, error) {
		current, err := parseTask(*doc, item.Routine)
		if err != nil || current.Routine || !current.CanReviewUnfinishedRequest() {
			return Event{}, err
		}
		lines, err := s.statusHistory(item.Dir)
		if err != nil {
			return Event{}, err
		}
		for _, line := range lines {
			if line.OK && line.Event.Action == unfinishedRequestReview && line.Event.Request == requestID {
				return Event{}, nil
			}
		}
		const reason = "依頼への返事のあと、窓口に見直しを頼みましたが、担当や再開の条件がないままタスクが進行中でした。"
		next := OwnerName + "、依頼への返事とタスクの記録を見て、続ける作業があるか確かめてください。"
		doc.Body = unfinishedRequestBody(doc.Body, next)
		event := changeStatus(doc, now, Doing, Review, "依頼後の確認", reason)
		event.Action, event.Request = unfinishedRequestReview, requestID
		return event, nil
	})
	return changed, err
}

// Keep the old next steps under the new first paragraph. The server knows
// why review is needed, but cannot decide which of those steps are still due.
func unfinishedRequestBody(body, next string) string {
	const section = "## 次にすること"
	lines := strings.Split(body, "\n")
	for i, line := range lines {
		switch line {
		case section:
			return strings.Join(lines[:i+1], "\n") + "\n\n" + next + "\n\n" + strings.TrimLeft(strings.Join(lines[i+1:], "\n"), "\n")
		case "## 今回したこと", "## いまの状況", "## いまの資料":
			return strings.TrimRight(strings.Join(lines[:i], "\n"), "\n") + "\n\n" + section + "\n\n" + next + "\n\n" + strings.Join(lines[i:], "\n")
		}
	}
	return strings.TrimRight(body, "\n") + "\n\n" + section + "\n\n" + next + "\n"
}
