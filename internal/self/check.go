package self

import (
	"fmt"
	"sort"
	"strings"
	"unicode/utf8"
)

// refusal is why a result was not used: every problem found, each a
// sentence or more ending in 。, and for the second try only, the items it
// could shorten.
type refusal struct {
	problems []string
	hints    []string
}

func (r *refusal) Error() string { return strings.Join(r.problems, "") }

// wholeLimit is how long a result may be. A document already over the limit,
// as when the limit was lowered, may come back as long as it was, but not
// longer: it is brought down over the nights.
func wholeLimit(previous string) int {
	whole, _ := lengths(previous)
	return max(limitChars, whole)
}

// check refuses a result that has the wrong shape, is too long, or moved too
// far from the previous version in one night. It returns nil or a *refusal.
func (k *Keeper) check(previous, next string, weekly bool) error {
	var r refusal
	limit := wholeLimit(previous)
	// The days at the head of the items are the server's, and the counts at
	// their end are checked apart: neither is counted.
	previous, next = plain(previous), plain(next)
	if !strings.HasPrefix(next, title) {
		r.problems = append(r.problems, fmt.Sprintf("自分についての記録が「%s」で始まっていません。", title))
	}
	if _, _, ok := coreSpan(next); !ok {
		r.problems = append(r.problems, "自分についての記録に「わたし自身」の節がありません。")
	}
	if !strings.Contains(next, "\n## "+k.Label+"で\n") {
		r.problems = append(r.problems, fmt.Sprintf("自分についての記録に「%sで」の節がありません。", k.Label))
	}
	if n := utf8.RuneCountInString(strings.TrimSpace(next)); n > limit {
		text := fmt.Sprintf("自分についての記録が%s字あり、上限の%s字を超えています。", grouped(n), grouped(limit))
		if limit > limitChars {
			text = fmt.Sprintf("自分についての記録が%s字あり、今夜の上限の%s字を超えています。前の文書が上限の%s字を超えているので、前の文書より長くはできません。", grouped(n), grouped(limit), grouped(limitChars))
		}
		r.problems = append(r.problems, text+fmt.Sprintf("あと%s字減らしてください。新しく気づいたことを足す分は、いまある項目をまとめて空けてください。入りきらない気づきは、次の夜に回してください。", grouped(n-limit)))
		r.hints = append(r.hints, shorteningHint("全体", previous, next))
	}
	// Refused here, the night gets its second try. Left to SetCore on the
	// other side, the text would be saved here and never reach there.
	if n := utf8.RuneCountInString(Core(next)); n > limitCoreChars {
		r.problems = append(r.problems, fmt.Sprintf("「わたし自身」の節が%s字あり、上限の%s字を超えています。この節に書き足す前に、この節の項目をまとめて減らしてください。この節では、あと%s字減らしてください。", grouped(n), grouped(limitCoreChars), grouped(n-limitCoreChars)))
		r.hints = append(r.hints, shorteningHint("「わたし自身」の節", Core(previous), Core(next)))
	}
	if before := content(previous); len(before) > 0 {
		r.problems = append(r.problems, changeProblems(before, content(next), weekly)...)
	}
	if len(r.problems) == 0 {
		return nil
	}
	return &r
}

// changeProblems tells whether too many sentences of before went, or too
// many new ones came, in one night.
func changeProblems(before, after []string, weekly bool) []string {
	// Counted, not just marked: short sentences such as 「まだ1度のことです。」
	// appear many times in one document.
	left := map[string]int{}
	for _, s := range after {
		left[s]++
	}
	gone := 0
	for _, s := range before {
		if left[s] > 0 {
			left[s]--
		} else {
			gone++
		}
	}
	added := 0
	for _, n := range left {
		added += n
	}
	var out []string
	maxGone, maxAdded := allowance(len(before), weekly)
	if gone > maxGone {
		out = append(out, fmt.Sprintf("前の「わたしのこと」の%d文のうち、%d文が残っていません。1晩で削れるのは%d文までです。", len(before), gone, maxGone))
	}
	if added > maxAdded {
		out = append(out, fmt.Sprintf("前の「わたしのこと」は%d文です。新しい文が%d文あり、1晩で追加できる%d文を超えています。", len(before), added, maxAdded))
	}
	return out
}

// hintItems is how many items of each kind a hint lists at most.
const hintItems = 12

// shorteningHint lists, for the second try of a result that is too long, the
// items of next it could shorten, with their lengths: first the ones tonight
// added or changed, then the longest of the others. The server counts,
// because a model cannot count characters reliably. Both texts are plain.
func shorteningHint(part, previous, next string) string {
	type item struct {
		text string
		n    int
	}
	was := map[string]bool{}
	for _, line := range strings.Split(previous, "\n") {
		if _, _, body, ok := splitItem(line); ok {
			was[body] = true
		}
	}
	var changed, kept []item
	for _, line := range strings.Split(next, "\n") {
		_, _, body, ok := splitItem(line)
		if !ok || body == "" {
			continue
		}
		it := item{body, utf8.RuneCountInString(body)}
		if was[body] {
			kept = append(kept, it)
		} else {
			changed = append(changed, it)
		}
	}
	list := func(heading string, items []item) string {
		if len(items) == 0 {
			return ""
		}
		sort.SliceStable(items, func(i, j int) bool { return items[i].n > items[j].n })
		var b strings.Builder
		b.WriteString("\n" + heading + "\n\n")
		for _, it := range items[:min(len(items), hintItems)] {
			head := []rune(it.text)
			if len(head) > 40 {
				head = append(head[:40], '…')
			}
			fmt.Fprintf(&b, "- %s字：%s\n", grouped(it.n), string(head))
		}
		return b.String()
	}
	return "#### " + part + "で減らす候補\n\n字数は、日付と日数を除いた本文の数です。今夜足したり変えたりした項目を、まず短くするか、次の夜に回してください。それでも足りないときは、長い項目をまとめてください。\n" +
		list("今夜足したり変えたりした項目です。", changed) + list("ほかの長い項目です。", kept)
}

// allowance returns how many of the n sentences of the previous version may
// go in one night, and how many new ones may come.
func allowance(n int, weekly bool) (gone, added int) {
	maxGone, maxAdded := 0.4, 0.4
	if weekly {
		maxGone, maxAdded = 0.7, 0.6
	}
	// A short document may change by a few sentences whatever the ratio says.
	return max(12, int(maxGone*float64(n))), max(36, int(maxAdded*float64(n)))
}
