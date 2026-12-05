package self

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// An item may end with how often she has seen the same thing: the day she
// first saw it and on how many days, as "（11月20日から、6日）". Words such
// as "for some days" said nothing a reader could check, and grew vaguer each
// time an item was summed up. The rewrite writes the count; the server keeps
// it honest: it never goes down, it grows by one a night at most, and the
// first day stays. The count is not part of the text the lengths and the
// sentences are counted on, like the day at the head of the item.
var tallyMark = regexp.MustCompile(`（(\d{1,2})月(\d{1,2})日から、(\d+)日）$`)

// tally is the count at the end of an item.
type tally struct {
	first time.Time // the day she first saw it
	days  int       // on how many days she has seen it
}

func (t tally) String() string {
	return fmt.Sprintf("（%d月%d日から、%d日）", int(t.first.Month()), t.first.Day(), t.days)
}

// splitTally takes the count off the end of the text of an item. The year
// is the latest that does not put the day after today. ok is false where
// the text has no count.
func splitTally(body string, today time.Time) (text string, t tally, ok bool) {
	m := tallyMark.FindStringSubmatchIndex(body)
	if m == nil {
		return body, tally{}, false
	}
	month, _ := strconv.Atoi(body[m[2]:m[3]])
	day, _ := strconv.Atoi(body[m[4]:m[5]])
	days, _ := strconv.Atoi(body[m[6]:m[7]])
	first := time.Date(today.Year(), time.Month(month), day, 0, 0, 0, 0, today.Location())
	if first.Month() != time.Month(month) || first.Day() != day || days < 1 {
		return body, tally{}, false
	}
	if first.After(today) {
		first = first.AddDate(-1, 0, 0)
	}
	return strings.TrimSpace(body[:m[0]]), tally{first, days}, true
}

// untallied returns the text of an item without its count.
func untallied(body string) string {
	text, _, _ := splitTally(body, time.Now())
	return text
}

// keepTally puts the count of an item on a text made from it, in place of
// any count the model wrote there.
func keepTally(text string, from ...string) string {
	text = untallied(text)
	if t, ok := mergedTally(from); ok {
		return text + t.String()
	}
	return text
}

// withoutTallies returns doc without the counts at the end of its items.
func withoutTallies(doc string) string {
	lines := strings.Split(doc, "\n")
	for i, line := range lines {
		if mark, day, body, ok := splitItem(line); ok {
			if text := untallied(body); text != body {
				if day != "" {
					mark += "[" + day + "] "
				}
				lines[i] = mark + text
			}
		}
	}
	return strings.Join(lines, "\n")
}

// plain returns what the lengths and the sentences are counted on: the
// document without the days at the head of its items and the counts at
// their end.
func plain(doc string) string { return StripDates(withoutTallies(doc)) }

// newTallyDays is how far back a new count may start: the materials of a
// night reach back 72 hours at most.
const newTallyDays = 3

// checkTallies refuses a result whose counts do not follow from the ones
// the rewrite was given: the previous version, and the shared part the other
// profile sent. The other side does not count the shared part, so an item
// there without a count says nothing about whether it may have one:
//
//   - An item whose text is unchanged keeps its count, or has it grown by
//     one; one that had none in the previous version gets none.
//   - Any other count must start on a day a count of the bases starts on,
//     be no lower than the lowest count from that day, and no more than one
//     over the highest from that day on. Items made one keep the earliest
//     first day and the highest count.
//   - A count from a day no base knows is a new one: one day, starting in
//     the last few days.
func checkTallies(next string, today time.Time, previous, peer string) error {
	today = time.Date(today.Year(), today.Month(), today.Day(), 0, 0, 0, 0, today.Location())
	known := map[string]*tally{} // text -> its count, nil for none
	var counts []tally
	for i, base := range []string{previous, peer} {
		for _, line := range strings.Split(base, "\n") {
			_, _, body, ok := splitItem(line)
			if !ok || body == "" {
				continue
			}
			text, t, has := splitTally(body, today)
			if !has {
				if _, seen := known[text]; !seen && i == 0 {
					known[text] = nil
				}
				continue
			}
			known[text] = &t
			counts = append(counts, t)
		}
	}
	var problems []string
	for _, line := range strings.Split(next, "\n") {
		_, _, body, ok := splitItem(line)
		if !ok || body == "" {
			continue
		}
		text, t, has := splitTally(body, today)
		short := clip(text, 30)
		if before, seen := known[text]; seen {
			switch {
			case before == nil && has:
				problems = append(problems, fmt.Sprintf("「%s」には、前の文書で日数がありません。日数のない項目に、日数を付けないでください", short))
			case before != nil && !has:
				problems = append(problems, fmt.Sprintf("「%s」の末尾の%sが消えています", short, before))
			case before != nil && !t.first.Equal(before.first):
				problems = append(problems, fmt.Sprintf("「%s」の最初の日が、%sから変わっています", short, before))
			case before != nil && (t.days < before.days || t.days > before.days+1):
				problems = append(problems, fmt.Sprintf("「%s」の日数が、%sから%d日になっています。日数は減らさず、増やすのは1晩に1日までです", short, before, t.days))
			}
			continue
		}
		if !has {
			continue
		}
		low, high, from := 0, 0, false
		for _, c := range counts {
			if c.first.Equal(t.first) {
				if !from || c.days < low {
					low = c.days
				}
				from = true
			}
			if !c.first.Before(t.first) {
				high = max(high, c.days)
			}
		}
		switch {
		case from && (t.days < low || t.days > high+1):
			problems = append(problems, fmt.Sprintf("「%s」の%sは、前の文書の日数と合いません。日数は減らさず、増やすのは1晩に1日までです。1つにした項目には、いちばん早い最初の日と、いちばん大きい日数を残してください", short, t))
		case !from && (t.days != 1 || t.first.After(today) || t.first.Before(today.AddDate(0, 0, -newTallyDays))):
			problems = append(problems, fmt.Sprintf("「%s」の%sは、前の文書のどの項目の最初の日とも合いません。新しい項目は、今夜の材料で最初に見た日から、1日と書いてください", short, t))
		}
	}
	if len(problems) == 0 {
		return nil
	}
	return fmt.Errorf("項目の末尾の日数が、決まりに合いません。%s", strings.Join(problems, "。")+"。")
}

// mergedTally is the count an item made of several keeps: the earliest first
// day and the highest count among them, so that it says no more than one of
// them said. ok is false when none of them had a count.
func mergedTally(bodies []string) (tally, bool) {
	var out tally
	found := false
	for _, body := range bodies {
		_, t, ok := splitTally(body, time.Now())
		if !ok {
			continue
		}
		if !found || t.first.Before(out.first) {
			out.first = t.first
		}
		out.days, found = max(out.days, t.days), true
	}
	return out, found
}

// carryTallies gives the items of the shared part the other profile sent the
// counts the same items have in core, the shared part here. The other side
// does not count them, and the rewrite and the shortening must see the same
// item with the same count on both sides. An item is the same where its text
// is, or where it shares as many pairs of characters as recount asks of an
// item rewritten between two nights.
func carryTallies(peer, core string) string {
	type counted struct{ text, mark string }
	var known []counted
	for _, line := range strings.Split(core, "\n") {
		if _, _, body, ok := splitItem(line); ok {
			if mark := tallyMark.FindString(body); mark != "" {
				known = append(known, counted{strings.TrimSpace(strings.TrimSuffix(body, mark)), mark})
			}
		}
	}
	if len(known) == 0 {
		return peer
	}
	lines := strings.Split(peer, "\n")
	for i, line := range lines {
		mark, day, body, ok := splitItem(line)
		if !ok || body == "" || tallyMark.MatchString(body) {
			continue
		}
		best, score := "", 0.0
		mine := pairs(body)
		for _, c := range known {
			if c.text == body {
				best, score = c.mark, 1
				break
			}
			if s := overlap(mine, pairs(c.text)); s > score {
				best, score = c.mark, s
			}
		}
		if score < sameItem {
			continue
		}
		if day != "" {
			mark += "[" + day + "] "
		}
		lines[i] = mark + body + best
	}
	return strings.Join(lines, "\n")
}
