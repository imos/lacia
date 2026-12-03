package request

import "strings"

const TaskCloseout = "依頼後のタスクの見直し"

func (r Request) IsTaskCloseout() bool {
	return r.Kind == System && r.Source == TaskCloseout && strings.HasPrefix(r.ID, "closeout-") && r.ParentID != ""
}

// CompletedTaskRequest identifies the ordinary request whose whole result
// just arrived. A start or a progress notice does not end the request.
func (q *Queue) CompletedTaskRequest(result Request) (Request, bool) {
	if result.Status != Done || result.TaskID == "" || result.Side || result.StatusPolicy == KeepStatus {
		return Request{}, false
	}
	if result.Kind == User {
		switch {
		case result.Source == Scheduled:
			return Request{}, false
		case result.ReplyStage == ReplyResult:
			return result, true
		case result.ReplyStage == ReplyImmediate:
			return result, q.Exchanges([]Request{result})[0].Label == "結果あり"
		default:
			return Request{}, false
		}
	}
	if result.ReplyStage == ReplyResult {
		r, ok := q.OriginalUserRequest(result)
		return r, ok && r.Source != Scheduled && r.Status == Done && r.StatusPolicy != KeepStatus
	}
	return Request{}, false
}

// LatestTaskRequest reports whether another ordinary request has superseded
// this one. A record-only request does not take over the task.
func (q *Queue) LatestTaskRequest(original Request) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	for _, r := range q.items {
		if r.TaskID == original.TaskID && r.Kind == User && r.StatusPolicy != KeepStatus &&
			(r.Created.After(original.Created) || r.Created.Equal(original.Created) && r.ID > original.ID) {
			return false
		}
	}
	return true
}

// MarkTaskCloseout keeps a completed check from being applied again after
// a restart. If the task change already happened, the history also identifies it.
func (q *Queue) MarkTaskCloseout(id string) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	r := q.items[id]
	if r == nil || !r.IsTaskCloseout() || r.TaskCloseoutHandled {
		return nil
	}
	next := *r
	next.TaskCloseoutHandled = true
	if err := q.save(&next); err != nil {
		return err
	}
	*r = next
	return nil
}
