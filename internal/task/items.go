package task

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
)

var itemPattern = regexp.MustCompile(`^\s*[-*] \[([ xX])\] (.+)$`)

type checkItem struct {
	text     string
	done, ok bool
}

func parseItem(line string) checkItem {
	m := itemPattern.FindStringSubmatch(line)
	if m == nil {
		return checkItem{}
	}
	return checkItem{text: strings.TrimSpace(m[2]), done: m[1] != " ", ok: true}
}

func (i checkItem) String() string {
	if i.done {
		return "- [x] " + i.text
	}
	return "- [ ] " + i.text
}

func checkItems(body string) []checkItem {
	var out []checkItem
	for _, line := range proseLines(body) {
		if item := parseItem(line); item.ok {
			out = append(out, item)
		}
	}
	return out
}

// misplacedItem is the first item outside 「残っていること」 in いまの状況,
// where the rules keep the checklist. A list put under 次にすること reads
// as the request to the owner, and the two drift apart.
func misplacedItem(body string) string {
	section, label := "", ""
	for _, line := range proseLines(body) {
		switch {
		case strings.HasPrefix(line, "## "):
			section, label = strings.TrimSpace(line[3:]), ""
		case strings.HasPrefix(line, "**"):
			label = strings.Trim(line, "*：: ")
		default:
			if item := parseItem(line); item.ok && (section != "いまの状況" || label != openLabel) {
				return item.text
			}
		}
	}
	return ""
}

// uncheckedLines are the lines under 「まだ確かめていないこと」 in いまの状況.
func uncheckedLines(body string) []string {
	var out []string
	in := false
	for _, line := range textLines(strings.Join(proseLines(Section(body, "いまの状況")), "\n")) {
		if strings.HasPrefix(line, "**") {
			in = strings.Trim(line, "*：:") == uncheckedLabel
		} else if in {
			out = append(out, line)
		}
	}
	return out
}

// droppedLines are the items and the unchecked lines of old that are not in
// body any more.
func droppedLines(old, body string) (items, unchecked []string) {
	now := map[string]bool{}
	for _, item := range checkItems(body) {
		now[item.text] = true
	}
	for _, item := range checkItems(old) {
		if !now[item.text] {
			items = append(items, item.String())
		}
	}
	still := uncheckedLines(body)
	for _, line := range uncheckedLines(old) {
		if !slices.Contains(still, line) {
			unchecked = append(unchecked, line)
		}
	}
	return items, unchecked
}

// droppedEvents keep in the history what a save takes out of the body: an
// item added and gathered up within one round is in no snapshot of it.
func droppedEvents(old, body, actor string) []Event {
	items, unchecked := droppedLines(old, body)
	var out []Event
	add := func(key string, lines []string) {
		if len(lines) > 0 {
			out = append(out, Event{Type: EventDropped, By: actor, Key: key, Body: strings.Join(lines, "\n"), Text: fmt.Sprintf("「%s」から、次の%d行が消えました。", key, len(lines))})
		}
	}
	add(openLabel, items)
	add(uncheckedLabel, unchecked)
	return out
}

// DroppedAdvice tells the writer what a save took out of the body without a
// mark: it may be settled, or moved, or forgotten.
func DroppedAdvice(old, body string) []string {
	items, unchecked := droppedLines(old, body)
	items = slices.DeleteFunc(items, func(line string) bool { return parseItem(line).done })
	var out []string
	if len(items) > 0 {
		out = append(out, "印の付かないまま、「残っていること」から消えた項目があります。片づいたのか、ほかの場所へ移したのかを確かめてください。\n"+strings.Join(items, "\n"))
	}
	if len(unchecked) > 0 {
		out = append(out, "「まだ確かめていないこと」から消えた行があります。確かめ終えた行なのかを見直してください。\n"+strings.Join(unchecked, "\n"))
	}
	return out
}

// SaveAdvice is what a writer is told after a save of task.md.
func SaveAdvice(old string, t Task, files []string) []string {
	var out []string
	if !t.Routine {
		out = DroppedAdvice(old, t.Body)
	}
	for _, w := range append(Check(t, files), Lint(t.Body)...) {
		out = append(out, w.String())
	}
	return out
}

// CheckItem marks the one open item that begins with prefix.
func (s *Store) CheckItem(ref, prefix, actor string) (Task, string, error) {
	prefix = strings.TrimSpace(prefix)
	if prefix == "" {
		return Task{}, "", errors.New("項目の先頭の文字を指定してください")
	}
	marked := ""
	t, _, err := s.update(ref, func(doc *Doc, _ time.Time) (Event, error) {
		var open, found []string
		var exact []int
		at := 0
		lines := strings.Split(doc.Body, "\n")
		for i, line := range proseLines(doc.Body) {
			item := parseItem(line)
			if !item.ok || item.done {
				continue
			}
			open = append(open, item.text)
			if item.text == prefix {
				exact = append(exact, i)
			}
			if strings.HasPrefix(item.text, prefix) {
				found = append(found, item.text)
				at = i
			}
		}
		// An item whose text begins another one is named by the whole text.
		if len(exact) == 1 {
			found, at = []string{prefix}, exact[0]
		}
		switch {
		case len(found) == 1:
		case len(found) > 1:
			return Event{}, fmt.Errorf("「%s」で始まる項目が%d件あります。1件に決まるところまで書いてください。\n- %s", prefix, len(found), strings.Join(found, "\n- "))
		case len(open) == 0:
			return Event{}, errors.New("印の付いていない項目がありません")
		default:
			return Event{}, fmt.Errorf("「%s」で始まる、印の付いていない項目がありません。いまある項目は次のとおりです。\n- %s", prefix, strings.Join(open, "\n- "))
		}
		lines[at] = strings.Replace(lines[at], "[ ]", "[x]", 1)
		doc.Body = strings.Join(lines, "\n")
		marked = found[0]
		return Event{Type: EventChecked, By: actor, Body: "- [x] " + marked, Text: fmt.Sprintf("「%s」に印を付けました。", marked)}, nil
	})
	return t, marked, err
}
