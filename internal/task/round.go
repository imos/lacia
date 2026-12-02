package task

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"
)

// A round is the work between a task's move to doing and its next change of
// status. 「今回したこと」 tells the last round alone; the body of each
// earlier round stays in the history (EventHandover), from which the page
// and `lacia task log --rounds` show how the task came to be.

const (
	reportSection  = "今回したこと"
	openLabel      = "残っていること"
	uncheckedLabel = "まだ確かめていないこと"

	// MaxRoundRefusals is how many times in a round a change of status is
	// refused. The next one goes through, so that the owner is told even
	// when a conversation cannot put the body right.
	MaxRoundRefusals = 2

	// keptLines is how many lines of the last round may stay: a link or a
	// phrase may well come up again.
	keptLines = 3
)

// ErrRoundUnrevised marks a change of status refused because 「今回したこと」
// still holds the round before.
var ErrRoundUnrevised = errors.New("「今回したこと」を直してから、もう1度状態を変えてください")

var datedLine = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}`)

func textLines(text string) []string {
	var out []string
	for _, line := range strings.Split(text, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			out = append(out, line)
		}
	}
	return out
}

func firstLine(text string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(text), "\n")
	return strings.TrimSpace(line)
}

// RoundProblems lists why the body may not end the round yet. It names only
// what can be told for certain and put right by editing. A section the round
// left alone, as when a question was answered, is not looked at.
func RoundProblems(previous, body string) []string {
	before, after := Section(previous, reportSection), Section(body, reportSection)
	if after == "" || after == before {
		return nil
	}
	var out []string
	old := map[string]int{}
	for _, line := range textLines(before) {
		old[line]++
	}
	kept, added := 0, 0
	for _, line := range textLines(after) {
		if old[line] > 0 {
			old[line]--
			kept++
		} else {
			added++
		}
	}
	// Rewording lines of an unchanged report is a correction, not a new round
	// written below the last one.
	grew := len(textLines(after)) > len(textLines(before)) || firstLine(after) != firstLine(before)
	if kept >= keptLines && added > 0 && grew {
		out = append(out, fmt.Sprintf("「今回したこと」に、前の回の内容が%d行残っています。前の回の内容を消して、この回のことだけを書いてください。前の回の本文は、サーバーが履歴に残しています。", kept))
	}
	if !datedLine.MatchString(firstLine(after)) {
		out = append(out, "「今回したこと」の1行目が、日付で始まっていません。「2026-12-01にいただいた、〜のご依頼を受け、〜しました。」のように、日付、きっかけ、結果を書いてください。")
	}
	return out
}

func roundSnapshot(line Line) bool {
	e := line.Event
	return line.OK && e.Type == EventHandover && e.Handover == "" && e.Body != ""
}

// lastRound splits the history at the last snapshot: the body it kept, and
// what was recorded since.
func lastRound(lines []Line) (body string, since []Line) {
	for i := len(lines) - 1; i >= 0; i-- {
		if roundSnapshot(lines[i]) {
			return lines[i].Event.Body, lines[i+1:]
		}
	}
	return "", lines
}

func countRefusals(lines []Line) int {
	n := 0
	for _, line := range lines {
		if line.OK && line.Event.Type == EventRefused {
			n++
		}
	}
	return n
}

// FinishRound changes the status for a conversation. Where that ends a
// round, it first looks at whether the body was revised; see RoundProblems.
func (s *Store) FinishRound(ref string, status Status, actor, note string) (Task, bool, error) {
	current, err := s.Get(ref)
	if err != nil || current.Routine || current.Status != Doing || status == Doing || status == Todo || status == Cancelled || s.noTasks {
		return s.SetStatus(ref, status, actor, note)
	}
	lines, err := s.statusHistory(current.Dir)
	if err != nil {
		return Task{}, false, err
	}
	previous, since := lastRound(lines)
	problems := RoundProblems(previous, current.Body)
	if len(problems) == 0 {
		return s.SetStatus(ref, status, actor, note)
	}
	if n := countRefusals(since); n < MaxRoundRefusals {
		list := "\n- " + strings.Join(problems, "\n- ")
		e := Event{Type: EventRefused, By: actor, To: string(status), Text: fmt.Sprintf("「%s」への変更を受け付けませんでした（この回で%d度目）。%s", status.Label(), n+1, list)}
		if err := s.Log(ref, e); err != nil {
			return Task{}, false, err
		}
		return Task{}, false, fmt.Errorf("%w。%s", ErrRoundUnrevised, list)
	}
	return s.SetStatus(ref, status, actor, note+"「今回したこと」が直っていないまま、受け付けました。")
}

// Round is one round as it ended.
type Round struct {
	Number int
	At     string // when it ended, as recorded
	Body   string // task.md as it stood then
	// Headline is the first line of 「今回したこと」. A round that left the
	// line as it was has Trigger and Result instead: the first and the last
	// thing written to the history in it.
	Headline, Trigger, Result string
	Dropped                   []Event // items and lines that left the body
	// Unrevised is why the change of status was refused, when it went
	// through in the end with nothing changed.
	Unrevised []string
}

// Report is what the round says it did.
func (r Round) Report() string { return Section(r.Body, reportSection) }

// Summary is the round in one line.
func (r Round) Summary() string {
	switch {
	case r.Headline != "":
		return r.Headline
	case r.Trigger == "":
		return "この回の記録は、本文だけです。"
	case r.Result == "" || r.Result == r.Trigger:
		return r.Trigger
	}
	return r.Trigger + " → " + r.Result
}

// Rounds reads the rounds out of a history, oldest first.
func Rounds(lines []Line) []Round {
	var out []Round
	previous := ""
	start := 0
	for i, line := range lines {
		if !roundSnapshot(line) {
			continue
		}
		e := line.Event
		r := Round{Number: len(out) + 1, At: e.At, Body: e.Body}
		events := lines[start:i]
		head := firstLine(r.Report())
		if datedLine.MatchString(head) && head != firstLine(Section(previous, reportSection)) {
			r.Headline = shorten(head)
		} else {
			r.Trigger, r.Result = roundNotes(events)
		}
		for _, past := range events {
			if past.OK && past.Event.Type == EventDropped {
				r.Dropped = append(r.Dropped, past.Event)
			}
		}
		if countRefusals(events) >= MaxRoundRefusals {
			r.Unrevised = RoundProblems(previous, r.Body)
		}
		out = append(out, r)
		previous, start = e.Body, i+1
	}
	return out
}

// roundNotes finds the first and the last thing written to the history since
// the round began.
func roundNotes(events []Line) (first, last string) {
	for _, line := range events {
		e := line.Event
		if !line.OK {
			continue
		}
		if e.To == string(Doing) && e.From != e.To {
			first, last = "", ""
		}
		if e.Type != EventNote {
			continue
		}
		if text := NoteSentence(e.Text); text != "" {
			if first == "" {
				first = text
			}
			last = text
		}
	}
	return first, last
}

// maxNoteSentence is how many characters of one line a page shows.
const maxNoteSentence = 160

// NoteSentence keeps the first line of text up to its first 。.
func NoteSentence(text string) string {
	text = firstLine(text)
	if i := strings.Index(text, "。"); i >= 0 {
		text = text[:i+len("。")]
	}
	return shorten(text)
}

func shorten(text string) string {
	if utf8.RuneCountInString(text) > maxNoteSentence {
		return string([]rune(text)[:maxNoteSentence]) + "…"
	}
	return text
}

// Unrevised tells why the last round was let through with 「今回したこと」
// not put right, as long as the body still shows it.
func Unrevised(t Task, rounds []Round) []string {
	if t.Status == Doing || len(rounds) == 0 {
		return nil
	}
	last := rounds[len(rounds)-1]
	if Section(t.Body, reportSection) != last.Report() {
		return nil
	}
	return last.Unrevised
}

// roundAdvice is what a conversation is told when it ends a round: the round
// as it stands can be read, but the body may not have kept up with it.
func roundAdvice(t Task, lines []Line) []string {
	var out []string
	for _, w := range bodyWarnings(t.Body) {
		out = append(out, w.String())
	}
	previous, since := lastRound(lines)
	worked := false
	for _, line := range since {
		e := line.Event
		worked = worked || line.OK && (e.Type == EventNote || e.Type == EventFile && e.Action == "put")
	}
	if worked && previous == t.Body {
		out = append(out, "この回に、履歴か成果物が増えましたが、本文は前の回のままです。「次にすること」と「今回したこと」を、いまの状況に合わせてください。")
	}
	return out
}

// roundEndAdvice is roundAdvice for a task whose status has just left doing.
func (s *Store) roundEndAdvice(t Task) []string {
	lines, err := s.statusHistory(t.Dir)
	if err != nil || t.Status == Doing || t.Status.Closed() {
		return nil
	}
	for i := len(lines) - 1; i >= 0; i-- {
		if roundSnapshot(lines[i]) {
			return roundAdvice(t, lines[:i])
		}
	}
	return nil
}

// LostLines are the open items, and the lines of what was not yet checked,
// that left the body in the last round or since, and are nowhere in it now.
// Whoever takes the task up sees whether they were settled or forgotten.
func LostLines(lines []Line, body string) []string {
	bodies := []string{}
	from := 0
	for i := len(lines) - 1; i >= 0 && len(bodies) < 2; i-- {
		if roundSnapshot(lines[i]) {
			bodies = append([]string{lines[i].Event.Body}, bodies...)
			from = i
		}
	}
	if len(bodies) < 2 {
		from = 0
	}
	settled := map[string]bool{}
	var lost []string
	for _, line := range lines[from:] {
		if e := line.Event; line.OK && (e.Type == EventDropped || e.Type == EventChecked) {
			for _, text := range textLines(e.Body) {
				if item := parseItem(text); item.ok && item.done {
					settled[item.text] = true
				} else {
					lost = append(lost, text)
				}
			}
		}
	}
	// A body edited in place leaves no record of its saves.
	for i, old := range append(bodies, body)[1:] {
		items, unchecked := droppedLines(bodies[i], old)
		lost = append(append(lost, items...), unchecked...)
	}
	seen := map[string]bool{}
	var out []string
	for _, line := range lost {
		item := parseItem(line)
		text := strings.TrimPrefix(line, "- ")
		if item.ok {
			text = item.text
		}
		if seen[text] || settled[text] || item.done || strings.Contains(body, text) {
			continue
		}
		seen[text] = true
		out = append(out, line)
	}
	return out
}

// RoundTurn is what a conversation is told when it begins or ends a round.
type RoundTurn struct {
	Begins bool     `json:"begins"`
	Lost   []string `json:"lost"`   // with Begins
	Advice []string `json:"advice"` // at the end
}

// RoundTurn tells whether a change of status began or ended a round. A task
// the server had taken up for a request has no owner until the conversation
// claims it: that is where its round begins.
func (s *Store) RoundTurn(before, after Task) RoundTurn {
	switch {
	case after.Routine:
	case after.Status == Doing && (before.Status != Doing || before.OwnerSession == ""):
		lines, _ := s.statusHistory(after.Dir)
		return RoundTurn{Begins: true, Lost: LostLines(lines, after.Body)}
	case before.Status == Doing:
		return RoundTurn{Advice: s.roundEndAdvice(after)}
	}
	return RoundTurn{}
}

// Rounds reads the rounds of a task.
func (s *Store) Rounds(t Task) ([]Round, error) {
	lines, err := s.statusHistory(t.Dir)
	return Rounds(lines), err
}
