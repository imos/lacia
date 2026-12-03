package request

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/imos/lacia-system/internal/task"
)

// Chat is the ReplyTo of the chat on the owner's pages. What is said there is
// not stored anywhere else: the pages show the requests whose replies go
// there, so saving a reply is what delivers it.
const Chat = "chat"

// Scheduled is the Source of a request that starts a task at the time, or
// under the conditions, decided beforehand. The server wrote its words.
const Scheduled = "あらかじめ決めた条件"

// Posts reports whether a reply is posted outside the pages, which takes a
// delivery after it is saved.
func Posts(replyTo string) bool { return replyTo != "" && replyTo != Chat }

// replyMark, alone on a line, opens the part of a reply that is posted, for
// a request whose conversation decides whether to post.
const replyMark = "[discord-reply]"

// Posted is what a finished request says where its reply goes, or "" when it
// stays silent: a notice with nothing to report, or one that failed. A person
// always gets an answer, including when something went wrong.
func (r Request) Posted() string {
	text := strings.TrimSpace(r.Reply)
	if r.DiscordReviewReply || r.DiscordChosenReply {
		if r.Status != Done {
			return ""
		}
		// A review answers with the mark on its first line. A chosen reply
		// may say something to the sender alone before the mark.
		before, reply, ok := strings.Cut("\n"+text, "\n"+replyMark+"\n")
		if !ok || r.DiscordReviewReply && before != "" || strings.HasPrefix(strings.TrimSpace(reply), "[discord-") {
			return ""
		}
		return strings.TrimSpace(reply)
	}
	switch {
	case strings.HasPrefix(text, "[discord-"):
		return ""
	case r.Status != Done && r.Kind == User:
		return "申し訳ありません。処理の途中で問題が起き、どこまで進んだかを確かめられませんでした。続きが必要でしたら、どの依頼か分かるように、もう1度お知らせください。"
	case r.Status != Done, r.Kind == System && strings.HasPrefix(text, "報告はありません"):
		return ""
	}
	return text
}

// OpeningLabel marks what the conversation said first, before its reply.
const OpeningLabel = "取りかかること"

// Utterance is one thing said in a place where replies go.
type Utterance struct {
	RequestID string    `json:"request_id"`
	At        time.Time `json:"at"`
	Lacia     bool      `json:"lacia"`
	Text      string    `json:"text"`
	Stage     string    `json:"stage,omitempty"`   // 着手のお知らせ, ...
	TaskID    string    `json:"task_id,omitempty"` // the task the words are about
	Waiting   string    `json:"waiting,omitempty"` // 順番待ち or 対応中, for words not answered yet
}

// Utterances returns what was said in one place, oldest first. limit keeps
// the newest ones; before, when set, keeps what was said earlier than it.
func (q *Queue) Utterances(replyTo string, before time.Time, limit int) []Utterance {
	q.mu.Lock()
	out := q.utterances(replyTo, func(*Request) bool { return true })
	q.mu.Unlock()
	if !before.IsZero() {
		end := sort.Search(len(out), func(i int) bool { return !out[i].At.Before(before) })
		out = out[:end]
	}
	if limit > 0 && len(out) > limit {
		out = out[len(out)-limit:]
	}
	return out
}

func (q *Queue) utterances(replyTo string, include func(*Request) bool) []Utterance {
	var out []Utterance
	for _, r := range q.items {
		if replyTo == "" || r.ReplyTo != replyTo || !include(r) {
			continue
		}
		if r.Kind == User && r.Source != Scheduled {
			said := Utterance{RequestID: r.ID, At: r.Created, Text: r.Text, TaskID: r.TaskID}
			if r.Status == Queued || r.Status == Running {
				said.Waiting = r.StatusLabel()
			}
			out = append(out, said)
		}
		if r.Opening != "" {
			out = append(out, Utterance{RequestID: r.ID, At: r.OpeningAt, Lacia: true, Text: r.Opening, Stage: OpeningLabel, TaskID: r.TaskID})
		}
		if r.Finished.IsZero() {
			continue
		}
		if text := r.Posted(); text != "" {
			out = append(out, Utterance{RequestID: r.ID, At: r.Finished, Lacia: true, Text: text, Stage: r.ReplyLabel(), TaskID: r.TaskID})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].At.Equal(out[j].At) {
			return out[i].RequestID < out[j].RequestID
		}
		return out[i].At.Before(out[j].At)
	})
	return out
}

// How much of what was said before goes with a request.
const (
	contextUtterances = 10
	contextRunes      = 3000
	contextEachRunes  = 1000
)

// Context is what was said lately where the reply to r goes. The
// conversation may have handled other requests in between, or have been
// compacted. Only the chat uses it for now; Discord reads its channel when
// the conversation asks.
func (q *Queue) Context(r Request) string {
	if r.ReplyTo != Chat {
		return ""
	}
	q.mu.Lock()
	// Words still waiting reach the conversation as requests of their own.
	said := q.utterances(r.ReplyTo, func(old *Request) bool { return old.ID != r.ID && old.Status != Queued })
	q.mu.Unlock()
	loc := q.Location
	if loc == nil {
		loc = task.JST
	}
	var lines []string
	left := contextRunes
	first := len(said)
	for first > 0 && len(lines) < contextUtterances {
		u := said[first-1]
		if u.Stage == OpeningLabel {
			// The reply that follows says it better.
			first--
			continue
		}
		text := u.Text
		if runes := []rune(text); len(runes) > contextEachRunes {
			text = string(runes[:contextEachRunes]) + "…（長いので、ここまでにしました。）"
		}
		who := task.OwnerName
		if u.Lacia {
			who = "レイシア"
		}
		line := "- " + u.At.In(loc).Format("1月2日15:04") + " " + who
		if u.TaskID != "" {
			line += "（" + u.TaskID + "）"
		}
		line += ": " + strings.ReplaceAll(text, "\n", "\n  ") + "\n"
		if left -= len([]rune(line)); left < 0 {
			break
		}
		lines = append(lines, line)
		first--
	}
	if len(lines) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("このチャットの直前のやり取りを、古い順に添えます。話の流れをつかむための資料です。ここにある以前の依頼を、あらためて始めないでください。\n")
	for i := len(lines) - 1; i >= 0; i-- {
		b.WriteString(lines[i])
	}
	if first > 0 {
		fmt.Fprintf(&b, "これより前のやり取りは、`lacia chat --before %s`で読めます。\n", said[first].At.Format(time.RFC3339Nano))
	}
	return b.String()
}
