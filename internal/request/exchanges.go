package request

import (
	"sort"
	"strings"
	"time"
)

type ReplyStage string

const (
	ReplyStarted   ReplyStage = "started"
	ReplyProgress  ReplyStage = "progress"
	ReplyResult    ReplyStage = "result"
	ReplyImmediate ReplyStage = "immediate"
)

// Device is the Source of a notice that a registered device is done with a
// request from the chat.
const Device = "端末"

// childNotice tells what became of work handed on from an earlier request:
// by a sub-agent of Codex, or by a registered device.
func (r Request) childNotice() bool {
	return r.Kind == System && (r.Source == "Codex" && strings.HasPrefix(r.ID, "child-") ||
		r.Source == Device && strings.HasPrefix(r.ID, "device-"))
}

func (r Request) stagedUserReply() bool {
	return r.Kind == User && !r.DiscordMail && !r.DiscordReviewReply
}

func (r Request) replyStageInstructions() string {
	switch {
	case r.childNotice():
		return "\n元の依頼全体の結果を確かめて返すときは、返事の先頭行に [lacia-result] を書き、その次の行から結果を書いてください。作業の一部を終えただけのときは [lacia-progress] を先頭行に書いてください。結果には、成功のほか、失敗したことや相手に判断してほしいことも書けます。お知らせが要らなければ「報告はありません。」とだけ答えてください。先頭行の印は相手には届きません。\n"
	case r.stagedUserReply():
		return "\n作業を任せ、この返事で着手だけを知らせるときは、返事の先頭行に [lacia-start] を書き、その次の行からお知らせを書いてください。途中のお知らせだけなら [lacia-progress] を使います。その場で結果を返せるときは、任せた作業も含めてこの依頼が終わっていれば [lacia-result] を使い、任せていなければ印を付けずに答えてください。先頭行の印は相手には届きません。\n"
	default:
		return ""
	}
}

func (r Request) classifyReply(reply string) (ReplyStage, string) {
	if !r.childNotice() && !r.stagedUserReply() {
		return "", reply
	}
	line, body, _ := strings.Cut(strings.TrimSpace(reply), "\n")
	var stage ReplyStage
	switch strings.TrimSpace(line) {
	case "[lacia-start]":
		if r.stagedUserReply() {
			stage = ReplyStarted
		}
	case "[lacia-progress]":
		stage = ReplyProgress
	case "[lacia-result]":
		stage = ReplyResult
	}
	if stage != "" {
		body = strings.TrimSpace(body)
		if body == "" || r.childNotice() && strings.HasPrefix(body, "報告はありません") {
			return "", body
		}
		return stage, body
	}
	if r.stagedUserReply() && strings.TrimSpace(reply) != "" {
		return ReplyImmediate, reply
	}
	return "", reply
}

type Exchange struct {
	Request
	Notices  []Request
	Result   *Request
	Progress *Request
	Label    string
}

func (r Request) ReplyLabel() string {
	switch r.ReplyStage {
	case ReplyStarted:
		return "着手のお知らせ"
	case ReplyProgress:
		return "途中のお知らせ"
	case ReplyResult:
		return "結果の返事"
	default:
		return ""
	}
}

// Exchanges projects existing request records. It never infers a final
// result from the body of a notification, including old unmarked replies.
func (q *Queue) Exchanges(requests []Request) []Exchange {
	q.mu.Lock()
	defer q.mu.Unlock()
	notices := make(map[string][]Request)
	for _, r := range q.items {
		if original := q.original(r); original != "" {
			notices[original] = append(notices[original], *r)
		}
	}
	out := make([]Exchange, 0, len(requests))
	for _, r := range requests {
		children := notices[r.ID]
		sort.Slice(children, func(i, j int) bool {
			if children[i].Finished.Equal(children[j].Finished) {
				return children[i].ID < children[j].ID
			}
			return children[i].Finished.After(children[j].Finished)
		})
		ex := Exchange{Request: r, Notices: children}
		if current, ok := q.items[r.ID]; ok {
			ex.Request = *current
		}
		ex.setOutcome(q.opened)
		out = append(out, ex)
	}
	return out
}

// original follows only notices the server made of handed-on work, while keeping
// the original route and task separate from the relationship used for display.
func (q *Queue) original(r *Request) string {
	if !r.childNotice() || r.ParentID == "" {
		return ""
	}
	seen := map[string]bool{}
	for r.childNotice() {
		if seen[r.ID] || r.ParentID == "" {
			return ""
		}
		seen[r.ID] = true
		parent := q.items[r.ParentID]
		if parent == nil || parent.ReplyTo != r.ReplyTo || parent.TaskID != r.TaskID || parent.Side != r.Side || parent.DiscordReviewReply {
			return ""
		}
		r = parent
	}
	if r.ParentID != "" {
		return ""
	}
	return r.ID
}

// OriginalUserRequest looks up the user request a trusted child notice answers.
func (q *Queue) OriginalUserRequest(notice Request) (Request, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if original := q.items[q.original(&notice)]; original != nil && original.Kind == User {
		return *original, true
	}
	return Request{}, false
}

func (ex *Exchange) setOutcome(opened time.Time) {
	for _, child := range ex.Notices {
		if child.Status == Done && child.ReplyStage == ReplyResult && child.Reply != "" {
			ex.Result, ex.Label = &child, "結果あり"
			return
		}
	}
	if ex.Status == Unknown {
		ex.Label = "結果未確認"
		return
	}
	if ex.Status != Done {
		ex.Label = ex.StatusLabel()
		return
	}
	if ex.childNotice() {
		ex.Label = ex.ReplyLabel()
		if ex.Label == "" {
			ex.Label = ex.StatusLabel()
		}
		return
	}
	hasNotices := len(ex.Notices) > 0
	switch {
	case ex.ReplyStage == ReplyResult || ex.ReplyStage == ReplyImmediate && !hasNotices:
		ex.Label = "結果あり"
	case ex.ReplyStage == ReplyStarted || ex.ReplyStage == ReplyProgress || hasNotices:
		ex.Label = ex.outstandingOutcome(opened)
	default:
		ex.Label = ex.StatusLabel()
	}
}

func (ex *Exchange) outstandingOutcome(opened time.Time) string {
	for _, child := range ex.Notices {
		switch {
		case child.Status == Failed || child.Status == Unknown:
			return "結果未確認"
		case child.Status == Done && child.ReplyStage == ReplyProgress && child.Finished.After(opened):
			ex.Progress = &child
			return "途中のお知らせ・作業中"
		}
	}
	if ex.Finished.After(opened) {
		switch ex.ReplyStage {
		case ReplyStarted:
			return "着手のお知らせ・作業中"
		case ReplyProgress:
			return "途中のお知らせ・作業中"
		}
	}
	return "結果未確認"
}
