package self

import (
	"context"
	"fmt"
	"log/slog"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/imos/lacia-system/internal/builtin"
)

// A document over a target is made shorter before the rewrite, in two steps
// that take in nothing new. First the items that grew long are summed up: an
// item over shortenOver characters is asked to come back within shortenTo.
// The gap keeps an item that came back a little over from being picked again
// the next night. Where the document is still over, the model is then asked,
// up to fewerRounds times, to make one item of several that say the same or
// to leave out a view that did not come up again. Items made one must come
// to no more than mergedTenths tenths of what they were together: two that
// are only joined are picked as one long item the next night, and lose more
// than they overlap. One night leaves out no more than maxDropped items, and
// none whose text changed in the last dropAfterDays days: that a thing was
// not seen again says little before then. The rewrite waits as long before
// it gives up a wish.
const (
	shortenOver   = 250
	shortenTo     = 200
	fewerRounds   = 2
	mergedTenths  = 9
	maxDropped    = 5
	dropAfterDays = 21
)

// Shortened is one thing the shortening did: an item summed up, several made
// one, or one left out.
type Shortened struct {
	Before []string `json:"before"`           // the texts taken out
	After  string   `json:"after,omitempty"`  // what stands in their place; empty for an item left out
	Reason string   `json:"reason,omitempty"` // why it was left out, in her words
}

var (
	shortenedItem = regexp.MustCompile(`(?s)<項目 番号="(\d+)">(.*?)</項目>`)
	fewerAnswer   = regexp.MustCompile(`(?s)<(1つにする|省く) 番号="([\d,，、 ]+)">(.*?)</(?:1つにする|省く)>`)
)

// excess tells by how many characters the document and its shared part are
// over their targets. The shared part is left to the side that merges it:
// what the other side shortened there would only be merged back.
func (k *Keeper) excess(doc string) (whole, core int) {
	whole, core = lengths(doc)
	if whole, core = whole-targetChars, core-targetCoreChars; k.ChatSide {
		core = 0
	}
	return whole, core
}

// shorten makes a document that is over a target shorter, and returns it with
// what was done. The core the other profile sent gets the same changes, so
// that the rewrite does not bring back from there what was shortened here.
// Whatever fails, the night goes on with what it has by then.
func (k *Keeper) shorten(ctx context.Context, think Think, now time.Time, doc, peer string) (string, string, []Shortened) {
	var all []Shortened
	apply := func(done []Shortened) {
		doc, peer, all = withShortened(doc, done), withShortened(peer, done), append(all, done...)
	}
	apply(k.sumUp(ctx, think, doc))
	for round, drops := 0, maxDropped; round < fewerRounds; round++ {
		done := k.fewer(ctx, think, now, doc, drops)
		if len(done) == 0 {
			break
		}
		for _, s := range done {
			if s.After == "" {
				drops--
			}
		}
		apply(done)
	}
	return doc, peer, all
}

// longItems picks the texts to sum up: from the longest on, as many as it
// takes to bring the shared part and then the whole document down to their
// targets once each is within shortenTo.
func (k *Keeper) longItems(doc string) []string {
	over, overCore := k.excess(doc)
	type item struct {
		body string
		gain int // 0 once picked
		core bool
	}
	var items []item
	from, to, _ := coreSpan(doc)
	at := 0
	for _, line := range strings.Split(doc, "\n") {
		shared := from <= at && at < to
		at += len(line) + 1
		_, _, body, _ := splitItem(line)
		if n := utf8.RuneCountInString(untallied(body)); n > shortenOver && !(shared && k.ChatSide) {
			items = append(items, item{body, n - shortenTo, shared})
		}
	}
	sort.SliceStable(items, func(i, j int) bool { return items[i].gain > items[j].gain })
	var picked []string
	take := func(need int, coreOnly bool) (gave int) {
		for i := range items {
			if it := &items[i]; gave < need && it.gain > 0 && (it.core || !coreOnly) {
				picked = append(picked, it.body)
				gave, it.gain = gave+it.gain, 0
			}
		}
		return gave
	}
	over -= take(overCore, true)
	take(over, false)
	return picked
}

// sumUp has the model sum up the long items, and keeps each answer that came
// back as one shorter line for an item it was asked about.
func (k *Keeper) sumUp(ctx context.Context, think Think, doc string) []Shortened {
	picked := k.longItems(doc)
	if len(picked) == 0 {
		return nil
	}
	var items strings.Builder
	// The count at the end is the server's: the model sees the text alone,
	// and the count goes back on what it returns.
	for i, body := range picked {
		text := untallied(body)
		fmt.Fprintf(&items, "<項目 番号=\"%d\">（いまは%d字です）\n%s\n</項目>\n\n", i+1, utf8.RuneCountInString(text), text)
	}
	out, err := think(ctx, strings.NewReplacer("{{LENGTH}}", strconv.Itoa(shortenTo), "{{ITEMS}}", strings.TrimSpace(items.String())).Replace(builtin.NightShorten))
	if err != nil {
		slog.Warn("self shorten", "detail", "長い項目をまとめ直す返事を得られなかったので、そのまま先へ進みます。", "error", err)
		return nil
	}
	answers := map[string]string{}
	for _, m := range shortenedItem.FindAllStringSubmatch(out, -1) {
		answers[m[1]] = strings.TrimSpace(m[2])
	}
	var done []Shortened
	for i, before := range picked {
		after := untallied(answers[strconv.Itoa(i+1)])
		if after != "" && !strings.Contains(after, "\n") && utf8.RuneCountInString(after) < utf8.RuneCountInString(untallied(before)) {
			done = append(done, Shortened{Before: []string{before}, After: keepTally(after, before)})
		}
	}
	slog.Info("self shorten", "asked", len(picked), "replaced", len(done))
	return done
}

// numbered is one item the model may touch when it makes the items fewer.
type numbered struct {
	body  string
	under int  // the line of the heading the item stands under
	old   bool // unchanged for long enough to be left out
}

// number writes a number at the head of each item the model may touch. In
// the shared part, those are the items before its second sub-heading: what
// she likes, what stayed with her and what she wishes for stay as they are,
// one by one, and the rewrite has its own measures for them. The
// sub-headings are told apart by their order, which the rewrite prompt
// fixes, not by their names. With coreOnly, only the shared part is over its
// target, and only its items are offered. An item is old enough to be left
// out when its day is no later than before.
func (k *Keeper) number(doc string, coreOnly bool, before string) (string, []numbered) {
	var items []numbered
	lines := strings.Split(doc, "\n")
	from, to, _ := coreSpan(doc)
	at, under, sub := 0, 0, 0
	for i, line := range lines {
		shared := from <= at && at < to
		at += len(line) + 1
		if strings.HasPrefix(line, "## ") {
			under, sub = i, 0
		} else if strings.HasPrefix(line, "### ") {
			under, sub = i, sub+1
		}
		mark, day, body, _ := splitItem(line)
		if body == "" || shared && (k.ChatSide || sub > 1) || !shared && coreOnly {
			continue
		}
		items = append(items, numbered{body, under, day != "" && day <= before})
		lines[i] = mark + "（" + strconv.Itoa(len(items)) + "）" + line[len(mark):]
	}
	return strings.Join(lines, "\n"), items
}

// fewer asks the model once to make the items of a document that is still
// over a target fewer, telling it by how much and about how many items that
// takes, and returns what its answer may do.
func (k *Keeper) fewer(ctx context.Context, think Think, now time.Time, doc string, drops int) []Shortened {
	over, overCore := k.excess(doc)
	need := max(over, overCore)
	if need <= 0 {
		return nil
	}
	before := now.In(k.Zone()).AddDate(0, 0, -dropAfterDays).Format(time.DateOnly)
	listing, items := k.number(doc, overCore >= over, before)
	chars, old := 0, false
	for _, it := range items {
		chars, old = chars+utf8.RuneCountInString(it.body), old || it.old
	}
	if chars == 0 {
		return nil
	}
	// An item left out saves its length, and two made one save about one
	// length between them: an item touched is taken to save half the mean.
	about := min(len(items), max(2, (2*need*len(items)+chars-1)/chars))
	amount := fmt.Sprintf("- 合わせて%s字ほどを減らします。手を付ける項目は、%d項目が目安です。", grouped(need), about)
	if overCore >= over {
		amount = fmt.Sprintf("- 「わたし自身」の節を、%s字ほど減らします。手を付ける項目は、%d項目が目安です。", grouped(need), about)
	} else if overCore > 0 {
		amount += fmt.Sprintf("そのうち%s字ほどは、「わたし自身」の節の項目から減らします。", grouped(overCore))
	}
	if drops > 0 && old {
		amount += fmt.Sprintf("\n- 省くのは、多くても%d項目です。", drops)
	} else {
		amount += "\n- 今回は、項目を省きません。1つにすることだけをします。"
	}
	out, err := think(ctx, strings.NewReplacer("{{AMOUNT}}", amount, "{{DATE}}", now.In(k.Zone()).Format("2006年1月2日"),
		"{{TENTHS}}", strconv.Itoa(mergedTenths), "{{DAYS}}", strconv.Itoa(dropAfterDays), "{{BEFORE}}", before, "{{DOCUMENT}}", listing).Replace(builtin.NightFewer))
	if err != nil {
		slog.Warn("self fewer", "detail", "項目を1つにするか省く返事を得られなかったので、そのまま書き直しへ進みます。", "error", err)
		return nil
	}
	done := fewerChanges(out, items, drops)
	slog.Info("self fewer", "over", need, "about", about, "changes", len(done))
	return done
}

// fewerChanges keeps what an answer may do, in its order. Items are made one
// only under the same heading, and into one line short enough for what they
// were together. An item is left out only when it is old enough, with a reason,
// and no more than drops of them. An item is touched once. Whatever does not
// fit is passed over, and the rest is used.
func fewerChanges(out string, items []numbered, drops int) []Shortened {
	var done []Shortened
	used := map[int]bool{}
	for _, m := range fewerAnswer.FindAllStringSubmatch(out, -1) {
		text := strings.TrimSpace(m[3])
		change, total, ok := Shortened{After: text}, 0, text != ""
		var nums []int
		for _, f := range strings.FieldsFunc(m[2], func(r rune) bool { return r < '0' || r > '9' }) {
			n, _ := strconv.Atoi(f)
			if ok = ok && n >= 1 && n <= len(items) && !used[n] && !slices.Contains(nums, n); !ok {
				break
			}
			nums = append(nums, n)
		}
		slices.Sort(nums) // the order of the document
		for _, n := range nums {
			change.Before = append(change.Before, items[n-1].body)
			total += utf8.RuneCountInString(untallied(items[n-1].body))
			ok = ok && items[n-1].under == items[nums[0]-1].under
		}
		if m[1] == "省く" {
			ok = ok && len(nums) == 1 && items[nums[0]-1].old && drops > 0
			change.After, change.Reason = "", oneLine(text)
		} else {
			text = untallied(text)
			ok = ok && text != "" && len(nums) > 1 && !strings.Contains(text, "\n") && utf8.RuneCountInString(text)*10 <= total*mergedTenths
			change.After = keepTally(text, change.Before...)
		}
		if !ok {
			continue
		}
		if change.After == "" {
			drops--
		}
		for _, n := range nums {
			used[n] = true
		}
		done = append(done, change)
	}
	return done
}

// withShortened returns doc after the changes. A text put in stands where the
// first of the items it is made of stood, under the newest of their days. The
// others of them, and an item left out, lose their lines. No other line
// changes.
func withShortened(doc string, done []Shortened) string {
	lines := strings.Split(doc, "\n")
	for _, s := range done {
		first, newest := -1, ""
		for i := 0; i < len(lines); i++ {
			_, day, body, _ := splitItem(lines[i])
			if !slices.Contains(s.Before, body) {
				continue
			}
			if newest = max(newest, day); first < 0 && s.After != "" {
				first = i
			} else {
				lines = slices.Delete(lines, i, i+1)
				i--
			}
		}
		if first >= 0 {
			mark, _, _, _ := splitItem(lines[first])
			if newest != "" {
				mark += "[" + newest + "] "
			}
			lines[first] = mark + s.After
		}
	}
	return strings.Join(lines, "\n")
}
