package self

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/imos/lacia-system/internal/builtin"
)

// sameItem is how much of the shorter of two texts its pairs of characters
// must share with the longer for the two to be taken as one item that was
// rewritten between two versions. Items grew by a sentence a night and were
// summed up once: both stay well above it, and different items stay below.
// Short texts share their endings, such as 「です。」, with any other: they
// must share sameItemPairs pairs as well.
const (
	sameItem      = 0.6
	sameItemPairs = 20
)

var recountAnswer = regexp.MustCompile(`<項目 番号="(\d+)" 最初の日="(?:(\d{1,2})月(\d{1,2})日|[^"]*)" 日数="([^"]*)">`)

// step is one text an item had, from the day of the first version that had it.
type step struct {
	day  time.Time
	text string
}

// version is one saved document of a night, as the texts of its items.
type version struct {
	day   time.Time
	texts map[string]bool
	list  []string
}

// versions reads the saved documents of the nights up to today, newest first.
func (k *Keeper) versions(today time.Time) []version {
	paths, _ := filepath.Glob(filepath.Join(k.State.Path(), "versions", "*.md"))
	sort.Sort(sort.Reverse(sort.StringSlice(paths)))
	var out []version
	for _, p := range paths {
		day, err := time.ParseInLocation(time.DateOnly, strings.TrimSuffix(filepath.Base(p), ".md"), k.Zone())
		if err != nil || day.After(today) {
			continue
		}
		data, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		v := version{day: day, texts: map[string]bool{}}
		for _, line := range strings.Split(string(data), "\n") {
			if _, _, body, ok := splitItem(line); ok && body != "" {
				text := untallied(body)
				v.texts[text] = true
				v.list = append(v.list, text)
			}
		}
		out = append(out, v)
	}
	return out
}

// pairs returns the pairs of characters of a text.
func pairs(s string) map[string]bool {
	r := []rune(s)
	out := map[string]bool{}
	for i := 0; i+1 < len(r); i++ {
		out[string(r[i:i+2])] = true
	}
	return out
}

func overlap(a, b map[string]bool) float64 {
	n := 0
	for p := range a {
		if b[p] {
			n++
		}
	}
	if n < sameItemPairs {
		return 0
	}
	return float64(n) / float64(min(len(a), len(b)))
}

// lineage follows an item back through the versions, newest first, and
// returns the texts it had, oldest first, each from the first version that
// had it. It stops where no version before has the text or one like it.
func lineage(text string, versions []version, today time.Time) []step {
	var steps []step
	since := today
	for _, v := range versions {
		if v.texts[text] {
			since = v.day
			continue
		}
		best, score := "", 0.0
		mine := pairs(text)
		for _, other := range v.list {
			if s := overlap(mine, pairs(other)); s > score {
				best, score = other, s
			}
		}
		if score < sameItem {
			break
		}
		steps = append(steps, step{since, text})
		text, since = best, v.day
	}
	steps = append(steps, step{since, text})
	for i, j := 0, len(steps)-1; i < j; i, j = i+1, j-1 {
		steps[i], steps[j] = steps[j], steps[i]
	}
	return steps
}

// recount gives once the items from before the counts the count the saved
// versions show: the model reads how each item changed from night to night
// and tells on which of those nights the same thing was seen again. The
// server takes a count only within what the versions can show, and leaves an
// item it cannot take without one. The document is saved at once, keeping
// the days of the items. A night whose model gives no answer tries again the
// next night. On the side whose shared part the other side merges, only its
// own section is counted: the merged part comes back counted.
func (k *Keeper) recount(ctx context.Context, think Think, now time.Time, doc string) string {
	if k.loadState().Counted {
		return doc
	}
	if doc == "" { // the first document is written with its counts
		k.updateState(func(s *state) { s.Counted = true })
		return doc
	}
	now = now.In(k.Zone())
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, k.Zone())
	lines := strings.Split(doc, "\n")
	from, to, _ := coreSpan(doc)
	versions := k.versions(today)
	type wanted struct {
		line  int
		steps []step
	}
	var items []wanted
	var listing strings.Builder
	at := 0
	for i, line := range lines {
		shared := from <= at && at < to
		at += len(line) + 1
		_, _, body, ok := splitItem(line)
		if !ok || body == "" || shared && k.ChatSide {
			continue
		}
		if _, _, has := splitTally(body, today); has {
			continue
		}
		steps := lineage(body, versions, today)
		items = append(items, wanted{i, steps})
		fmt.Fprintf(&listing, "<項目 番号=\"%d\">\n", len(items))
		for _, s := range steps {
			fmt.Fprintf(&listing, "- %d月%d日：%s\n", int(s.day.Month()), s.day.Day(), s.text)
		}
		listing.WriteString("</項目>\n\n")
	}
	// Without saved versions nothing shows how often anything was seen.
	if len(items) > 0 && len(versions) > 0 {
		out, err := think(ctx, strings.NewReplacer("{{DAYS}}", strconv.Itoa(newTallyDays+1), "{{ITEMS}}", strings.TrimSpace(listing.String())).Replace(builtin.NightRecount))
		if err != nil {
			slog.Warn("self recount", "detail", "項目の日数を数え直す返事を得られなかったので、次の夜にもう1度数えます。", "error", err)
			return doc
		}
		answers := recountAnswer.FindAllStringSubmatch(out, -1)
		if len(answers) == 0 {
			slog.Warn("self recount", "detail", "項目の日数を数え直す返事が決まった形ではなかったので、次の夜にもう1度数えます。")
			return doc
		}
		counted, used := 0, map[int]bool{}
		for _, m := range answers {
			n, _ := strconv.Atoi(m[1])
			days, err := strconv.Atoi(m[4])
			if n < 1 || n > len(items) || used[n] || err != nil || days < 1 || days > len(items[n-1].steps) {
				continue
			}
			used[n] = true
			oldest := items[n-1].steps[0].day
			_, t, ok := splitTally(fmt.Sprintf("（%s月%s日から、%d日）", m[2], m[3], days), oldest)
			if !ok || t.first.Before(oldest.AddDate(0, 0, -newTallyDays)) {
				continue
			}
			mark, day, body, _ := splitItem(lines[items[n-1].line])
			if day != "" {
				mark += "[" + day + "] "
			}
			lines[items[n-1].line] = mark + body + t.String()
			counted++
		}
		next := strings.Join(lines, "\n")
		if err := k.Records.WriteFileNoSync(k.Name, []byte(next+"\n"), 0o644); err != nil {
			slog.Error("self recount", "error", err)
			return doc
		}
		night := Night{At: now, Accepted: true, Summary: fmt.Sprintf("項目の末尾に、同じことを見かけた日数を付けました。%d項目のうち%d項目に付け、夜ごとの文書から確かめられなかった%d項目には付けていません。本文は変えていません。", len(items), counted, len(items)-counted)}
		k.record(night)
		if k.Saved != nil {
			k.Saved(night)
		}
		doc = next
		slog.Info("self recount", "items", len(items), "counted", counted)
	}
	k.updateState(func(s *state) { s.Counted = true })
	return doc
}
