package self

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/imos/lacia-system/internal/task"
)

// grown builds a document whose shared part is overCore characters over its
// target and whose whole is over characters over its own. The items have the
// given lengths, each a text of its own; paragraphs, which are never picked,
// make up the rest.
func grown(overCore, over int, core, own []int) string {
	build := func(padCore, pad int) string {
		s := "# わたしのこと\n\n## わたし自身\n\n" + strings.Repeat("ん", padCore) + "\n\n"
		for i, n := range core {
			s += "- [2026-11-0" + fmt.Sprint(i+1) + "] " + strings.Repeat(string('あ'+rune(i)), n) + "\n"
		}
		s += "\n## 仕事モードで\n\n" + strings.Repeat("ン", pad) + "\n\n"
		for i, n := range own {
			s += "- [2026-11-1" + fmt.Sprint(i) + "] " + strings.Repeat(string('ア'+rune(i)), n) + "\n"
		}
		return s
	}
	_, c := lengths(build(1, 0))
	padCore := targetCoreChars + overCore - c + 1
	whole, _ := lengths(build(padCore, 0))
	return build(padCore, targetChars+over-whole)
}

// texts names the picked items by their length.
func texts(picked []string) []int {
	var out []int
	for _, body := range picked {
		out = append(out, utf8.RuneCountInString(body))
	}
	return out
}

// model answers the three kinds of prompts of a night, and keeps them in
// the order they came. A step without an answer answers nothing of use.
type model struct {
	sum     func() (string, error)
	fewer   func(round int) (string, error)
	rewrite func(previous string) string
	kinds   []string
	prompts []string
}

func (m *model) think(_ context.Context, p string) (string, error) {
	m.prompts = append(m.prompts, p)
	switch {
	case strings.Contains(p, "## まとめ直す項目"):
		if m.kinds = append(m.kinds, "sum"); m.sum != nil {
			return m.sum()
		}
	case strings.Contains(p, "## いまの「わたしのこと」"):
		if m.kinds = append(m.kinds, "fewer"); m.fewer != nil {
			return m.fewer(strings.Count(strings.Join(m.kinds, " "), "fewer"))
		}
	default:
		if m.kinds = append(m.kinds, "rewrite"); m.rewrite != nil {
			previous, _ := between(p, "### 前の「わたしのこと」\n", "### これまでの書き留め")
			return answer(m.rewrite(previous)+"\n", "足しました。"), nil
		}
	}
	return "何もできませんでした。", nil
}

// last returns the newest prompt of a kind.
func (m *model) last(kind string) string {
	for i := len(m.kinds) - 1; i >= 0; i-- {
		if m.kinds[i] == kind {
			return m.prompts[i]
		}
	}
	return ""
}

func item(n int, body string) string {
	return fmt.Sprintf("<項目 番号=\"%d\">\n%s\n</項目>\n", n, body)
}

func one(nums, body string) string {
	return "<1つにする 番号=\"" + nums + "\">\n" + body + "\n</1つにする>\n"
}

func drop(nums, reason string) string {
	return "<省く 番号=\"" + nums + "\">\n" + reason + "\n</省く>\n"
}

func TestLongItemsAreChosenUntilTheTargetsAreMet(t *testing.T) {
	k := keeper(t)
	home := keeper(t)
	home.ChatSide = true
	core, own := []int{300, 420, 250}, []int{600, 251, 250, 400, 300}
	for _, c := range []struct {
		name           string
		overCore, over int
		want, wantHome []int
	}{
		{"at the targets", 0, 0, nil, nil},
		// 600 gives up 400, which covers 300.
		{"the whole a little over", -500, 300, []int{600}, []int{600}},
		// The longest first, whichever part they are in, and none of 250 or less.
		{"the whole over", -500, 650, []int{600, 420, 400}, []int{600, 400, 300}},
		{"the whole far over", -500, 5000, []int{600, 420, 400, 300, 300, 251}, []int{600, 400, 300, 251}},
		// Only the shared part is over: its items alone, on the side that merges it.
		{"the shared part over", 100, -500, []int{420}, nil},
		{"the shared part far over", 1000, -500, []int{420, 300}, nil},
		// What the shared part gives up counts for the whole: 220 of 500.
		{"both over", 100, 500, []int{420, 600}, []int{600, 400}},
	} {
		doc := grown(c.overCore, c.over, core, own)
		if whole, shared := lengths(doc); whole != targetChars+c.over || shared != targetCoreChars+c.overCore {
			t.Fatalf("%s: the document has %d and %d characters", c.name, whole, shared)
		}
		if got := texts(k.longItems(doc)); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: picked %v, want %v", c.name, got, c.want)
		}
		if got := texts(home.longItems(doc)); !reflect.DeepEqual(got, c.wantHome) {
			t.Errorf("%s, on the side that does not merge: picked %v, want %v", c.name, got, c.wantHome)
		}
	}
}

func TestSummingUpReplacesOnlyWhatCameBackShorter(t *testing.T) {
	k := keeper(t)
	doc := grown(-500, 5000, []int{100}, []int{600, 400, 300, 280, 260})
	// own returns the text of the i-th item of the own part, as grown writes it.
	own := func(i, n int) string { return strings.Repeat(string('ア'+rune(i)), n) }
	// The other side holds one of the items as well, under a day of its own.
	peer := "- [2026-10-05] " + own(0, 600) + "\n- [2026-10-06] あちらだけの項目です。"
	m := &model{sum: func() (string, error) {
		return "まとめ直しました。\n" +
			item(1, "いちばん長い項目を、短くまとめ直しました。") +
			item(2, "改行のある答えです。\n2行目です。") +
			item(3, own(2, 300)) + // as long as it was
			item(5, "") +
			item(9, "頼まれていない番号です。") +
			"<項目 番号=\"（渡された番号）\">\n（まとめ直した本文）\n</項目>\n", nil
	}}
	got, gotPeer, done := k.shorten(context.Background(), m.think, k.now(), doc, peer)
	want := []Shortened{{Before: []string{own(0, 600)}, After: "いちばん長い項目を、短くまとめ直しました。"}}
	if !reflect.DeepEqual(done, want) {
		t.Fatalf("replaced = %+v", done)
	}
	// The day stays, and no other line changed by a character.
	if wantDoc := strings.Replace(doc, "- [2026-11-10] "+own(0, 600), "- [2026-11-10] いちばん長い項目を、短くまとめ直しました。", 1); got != wantDoc || got == doc {
		t.Errorf("the document:\n%s", got)
	}
	if gotPeer != "- [2026-10-05] いちばん長い項目を、短くまとめ直しました。\n- [2026-10-06] あちらだけの項目です。" {
		t.Errorf("the other side's core:\n%s", gotPeer)
	}
	prompt := m.last("sum")
	for _, want := range []string{
		"- 1項目は、200字までです。\n",
		"確かさを控えめに書いた文は、省かずに残します。",
		"<項目 番号=\"1\">（いまは600字です）\n" + own(0, 600) + "\n</項目>\n\n<項目 番号=\"2\">（いまは400字です）\n",
		"<項目 番号=\"5\">（いまは260字です）\n" + own(4, 260) + "\n</項目>\n",
	} {
		if !strings.Contains(prompt, want) {
			t.Errorf("the prompt lacks %q", want)
		}
	}
	// Only the chosen items are sent, and not their days.
	if strings.Contains(prompt, "{{") || strings.Contains(prompt, strings.Repeat("あ", 100)) || strings.Contains(prompt, "2026-11-10") {
		t.Errorf("the prompt:\n%s", prompt)
	}

	// A failing model and an answer of another shape change nothing.
	for name, sum := range map[string]func() (string, error){
		"a failing model": func() (string, error) { return "", errors.New("ログインが切れています") },
		"another shape":   func() (string, error) { return "短くできませんでした。", nil },
	} {
		if got, gotPeer, done := k.shorten(context.Background(), (&model{sum: sum}).think, k.now(), doc, peer); got != doc || gotPeer != peer || done != nil {
			t.Errorf("%s changed the document: %+v", name, done)
		}
	}
	// Within the targets, the model is not asked.
	m = &model{}
	within := grown(0, 0, []int{300}, []int{600})
	if got, _, done := k.shorten(context.Background(), m.think, k.now(), within, ""); len(m.prompts) != 0 || got != within || done != nil {
		t.Errorf("a document within its targets was shortened: %v, %+v", m.kinds, done)
	}
}

// view returns the text of an item of sectioned.
func view(name string) string {
	return name + "についての見立てです。何度か続いています。"
}

// sectioned builds a document with the sub-headings of a real one. Its
// shared part is overCore characters over its target and its whole is over
// characters over its own. The last item has no day.
func sectioned(overCore, over int) string {
	build := func(padCore, pad int) string {
		s := "# わたしのこと\n\n## わたし自身\n\n" + strings.Repeat("ん", padCore) + "\n\n### ものの見方\n\n- [2026-11-01] " + view("A1") + "\n- [2026-11-05] " + view("A2") +
			"\n\n### 好きなこと、苦手なこと\n\n- [2026-11-02] " + view("B1") + "\n- [2026-11-03] " + view("B2") +
			"\n\n### 心に残っていること\n\n- [2026-11-04] " + view("C1") +
			"\n\n## 仕事モードで\n\n" + strings.Repeat("ン", pad) + "\n\n### 相手について\n\n- [2026-11-06] " + view("D1") + "\n- [2026-11-09] " + view("D2") + "\n- [2026-11-07] " + view("D3") +
			"\n\n### 自分の癖について\n\n- [2026-11-08] " + view("E1")
		for i := 2; i <= 6; i++ {
			s += fmt.Sprintf("\n- [2026-11-1%d] %s", i, view(fmt.Sprint("E", i)))
		}
		return s + "\n- " + view("F1")
	}
	_, c := lengths(build(1, 0))
	padCore := targetCoreChars + overCore - c + 1
	whole, _ := lengths(build(padCore, 1))
	return build(padCore, targetChars+over-whole+1)
}

// december is a keeper on a night when the items of sectioned up to
// November 10 have been unchanged for 21 days.
func december(t *testing.T) *Keeper {
	k := keeper(t)
	k.Now = func() time.Time { return time.Date(2026, 12, 1, 4, 0, 0, 0, task.JST) }
	return k
}

func TestItemsAreNumberedWhereTheyMayBeTouched(t *testing.T) {
	work, home := keeper(t), keeper(t)
	home.ChatSide = true
	doc := sectioned(-500, 300)
	listing, items := work.number(doc, false, "2026-11-08")
	// In the shared part, only the items under its first sub-heading carry a number.
	for _, want := range []string{
		"- （1）[2026-11-01] " + view("A1") + "\n- （2）[2026-11-05] " + view("A2") + "\n",
		"- [2026-11-02] " + view("B1") + "\n- [2026-11-03] " + view("B2") + "\n",
		"- [2026-11-04] " + view("C1") + "\n",
		"- （3）[2026-11-06] " + view("D1") + "\n",
		"- （11）[2026-11-16] " + view("E6") + "\n- （12）" + view("F1"),
	} {
		if !strings.Contains(listing, want) {
			t.Errorf("the numbered document lacks %q", want)
		}
	}
	// Nothing but the numbers is added.
	if len(items) != 12 || regexp.MustCompile(`（\d+）`).ReplaceAllString(listing, "") != doc {
		t.Errorf("%d items:\n%s", len(items), listing)
	}
	// An item is old enough to be left out when its day is no later than
	// the one given, and never without a day: A1, A2, D1, D3 and E1.
	for i, it := range items {
		if want := i <= 2 || i == 4 || i == 5; it.old != want {
			t.Errorf("item %d: old = %v", i+1, it.old)
		}
	}
	// Each sub-heading is a place of its own.
	if items[0].under != items[1].under || items[1].under == items[2].under || items[4].under == items[5].under {
		t.Errorf("the headings of the items: %+v", items)
	}
	// With only the shared part over, only its items are offered.
	if listing, items := work.number(doc, true, ""); len(items) != 2 || !strings.Contains(listing, "- [2026-11-06] "+view("D1")+"\n") {
		t.Errorf("only the shared part: %d items", len(items))
	}
	// The side that does not merge the shared part does not touch it.
	listing, items = home.number(doc, false, "")
	if len(items) != 10 || !strings.Contains(listing, "- [2026-11-01] "+view("A1")+"\n") || !strings.Contains(listing, "- （1）[2026-11-06] "+view("D1")+"\n") {
		t.Errorf("the side that does not merge: %d items", len(items))
	}
}

func TestOnlyAnswersThatFitMakeTheItemsFewer(t *testing.T) {
	k := keeper(t)
	doc := sectioned(-500, 300)
	// 1 and 2 are A1 and A2, 3 to 5 D1 to D3, 6 to 11 E1 to E6, and 12 F1.
	_, items := k.number(doc, false, "2026-11-10")
	out := "次のようにします。\n" +
		one("2,3", "節の違う項目です。") +
		one("3,6", "小見出しの違う項目です。") +
		one("4,5", "改行のある答えです。\n2行目です。") +
		one("4,5", view("D2")+view("D3")) + // as long as the two together
		one("4,5", strings.Repeat("で", 42)) + // more than nine tenths of the 46 characters of the two
		one("5、4", "Dについての見立てです。") +
		one("10", "1つだけの番号です。") +
		drop("4", "もう手を付けた項目です。") +
		drop("3", "1度見えただけで、\nその後は重なりませんでした。") +
		drop("99", "ない番号です。") +
		drop("6", "") +
		drop("7", "中身が変わってから、21日たっていません。") +
		drop("12", "日付のない項目です。") +
		drop("6", "いまは当てはまりません。") +
		drop("1", "3つめなので、使いません。") +
		one("1,2", "Aについての見立てです。") +
		one("8,9", strings.Repeat("え", 41)) + // just within nine tenths
		"<1つにする 番号=\"（1つにする項目の番号）\">\n（1つにした本文）\n</1つにする>\n"
	done := fewerChanges(out, items, 2)
	want := []Shortened{
		{Before: []string{view("D2"), view("D3")}, After: "Dについての見立てです。"},
		{Before: []string{view("D1")}, Reason: "1度見えただけで、 その後は重なりませんでした。"},
		{Before: []string{view("E1")}, Reason: "いまは当てはまりません。"},
		{Before: []string{view("A1"), view("A2")}, After: "Aについての見立てです。"},
		// Making one of two has no condition of days.
		{Before: []string{view("E3"), view("E4")}, After: strings.Repeat("え", 41)},
	}
	if !reflect.DeepEqual(done, want) {
		t.Fatalf("changes:\n%+v", done)
	}
	// The text stands where the first item stood, under the newer day. The
	// other item and the ones left out lose their lines, and nothing else moves.
	wantDoc := doc
	for _, r := range [][2]string{
		{"- [2026-11-01] " + view("A1") + "\n- [2026-11-05] " + view("A2"), "- [2026-11-05] Aについての見立てです。"},
		{"- [2026-11-06] " + view("D1") + "\n- [2026-11-09] " + view("D2") + "\n- [2026-11-07] " + view("D3"), "- [2026-11-09] Dについての見立てです。"},
		{"- [2026-11-08] " + view("E1") + "\n", ""},
		{"- [2026-11-13] " + view("E3") + "\n- [2026-11-14] " + view("E4"), "- [2026-11-14] " + strings.Repeat("え", 41)},
	} {
		wantDoc = strings.Replace(wantDoc, r[0], r[1], 1)
	}
	if got := withShortened(doc, done); got != wantDoc || got == doc {
		t.Errorf("the document:\n%s", got)
	}
	// The other side's core gets the same, as far as it holds the same texts.
	peer := "- [2026-10-01] " + view("A1") + "\n- " + view("A2") + "\n- [2026-10-02] " + view("B1") + "\n- [2026-10-04] " + view("D1")
	if got := withShortened(peer, done); got != "- [2026-10-01] Aについての見立てです。\n- [2026-10-02] "+view("B1") {
		t.Errorf("the other side's core:\n%s", got)
	}
	// Without leave to leave out, nothing is left out.
	if done := fewerChanges(drop("3", "理由です。")+one("1,2", "Aについての見立てです。"), items, 0); len(done) != 1 || done[0].After == "" {
		t.Errorf("no leave to leave out: %+v", done)
	}
}

func TestTheModelIsToldHowMuchAndAboutHowManyItems(t *testing.T) {
	work, home, early := december(t), december(t), keeper(t)
	home.ChatSide = true
	days := "きょうは2026年12月1日です。省けるのは、中身が変わってから21日以上たった項目、つまり日付が2026-11-10か、それより前の項目だけです。"
	// Items of 23 characters each: an item touched is taken to save 11.5.
	for _, c := range []struct {
		name           string
		k              *Keeper
		overCore, over int
		drops          int
		want           []string
	}{
		{"the whole over", work, -500, 100, 5, []string{
			"- 合わせて100字ほどを減らします。手を付ける項目は、9項目が目安です。\n- 省くのは、多くても5項目です。\n\n", days,
			"- 1つにした本文は、もとの項目を合わせた長さの9割以下にします。",
			"- （1）[2026-11-01] " + view("A1"), "- [2026-11-02] " + view("B1"), "- （12）" + view("F1")}},
		{"a little over", work, -500, 1, 5, []string{"- 合わせて1字ほどを減らします。手を付ける項目は、2項目が目安です。\n"}},
		{"far over", work, -500, 1200, 5, []string{"- 合わせて1,200字ほどを減らします。手を付ける項目は、12項目が目安です。\n"}},
		{"only the shared part", work, 50, -500, 5, []string{
			"- 「わたし自身」の節を、50字ほど減らします。手を付ける項目は、2項目が目安です。\n- 省くのは、多くても5項目です。\n\n", "- （2）[2026-11-05] " + view("A2"), "- [2026-11-06] " + view("D1")}},
		{"both", work, 50, 100, 0, []string{
			"- 合わせて100字ほどを減らします。手を付ける項目は、9項目が目安です。そのうち50字ほどは、「わたし自身」の節の項目から減らします。\n- 今回は、項目を省きません。1つにすることだけをします。\n\n"}},
		{"the side that does not merge", home, 50, 100, 5, []string{
			"- 合わせて100字ほどを減らします。手を付ける項目は、9項目が目安です。\n- 省くのは、多くても5項目です。\n\n", "- [2026-11-01] " + view("A1"), "- （1）[2026-11-06] " + view("D1")}},
		// On November 17, no item has been unchanged for 21 days.
		{"no item old enough", early, -500, 100, 5, []string{
			"手を付ける項目は、9項目が目安です。\n- 今回は、項目を省きません。1つにすることだけをします。\n\n", "日付が2026-10-27か、それより前の項目だけです。"}},
	} {
		m := &model{}
		c.k.fewer(context.Background(), m.think, c.k.now(), sectioned(c.overCore, c.over), c.drops)
		prompt := m.last("fewer")
		for _, want := range c.want {
			if !strings.Contains(prompt, want) {
				t.Errorf("%s: the prompt lacks %q", c.name, want)
			}
		}
		if strings.Contains(prompt, "{{") {
			t.Errorf("%s: a mark was left in the prompt", c.name)
		}
	}
	// Within the targets, and where only the shared part of the other side
	// is over, the model is not asked.
	m := &model{}
	if work.fewer(context.Background(), m.think, work.now(), sectioned(0, 0), 5) != nil || home.fewer(context.Background(), m.think, home.now(), sectioned(50, -500), 5) != nil || len(m.prompts) != 0 {
		t.Errorf("asked without need: %v", m.kinds)
	}
}

func TestTheItemsAreMadeFewerTwiceAtMostAndFiveAreLeftOutAtMost(t *testing.T) {
	k := december(t)
	doc := sectioned(-500, 2000)
	m := &model{fewer: func(round int) (string, error) {
		if round == 1 {
			// 3 to 6 are D1, D2, D3 and E1.
			return drop("3", "理由です。") + drop("4", "理由です。") + drop("5", "理由です。") + drop("6", "理由です。"), nil
		}
		// Numbered anew, 1 and 2 are still A1 and A2, and 3 and 4 are E2 and E3.
		return drop("1", "理由です。") + drop("2", "理由です。") + one("3,4", "Eについての見立てです。"), nil
	}}
	got, _, done := k.shorten(context.Background(), m.think, k.now(), doc, "")
	if !reflect.DeepEqual(m.kinds, []string{"fewer", "fewer"}) || len(done) != 6 {
		t.Fatalf("asked %v, %d changes", m.kinds, len(done))
	}
	if !strings.Contains(m.prompts[0], "- 省くのは、多くても5項目です。\n") || !strings.Contains(m.prompts[1], "- 省くのは、多くても1項目です。\n") {
		t.Error("the prompts lack how many may be left out")
	}
	// The second time is told what is left over, in the document as it is by then.
	whole, _ := lengths(withShortened(doc, done[:4]))
	if want := fmt.Sprintf("- 合わせて%s字ほどを減らします。", grouped(whole-targetChars)); !strings.Contains(m.prompts[1], want) || !strings.Contains(m.prompts[1], "- （3）[2026-11-12] "+view("E2")) || strings.Contains(m.prompts[1], view("D1")) {
		t.Errorf("the second prompt lacks %q", want)
	}
	for _, gone := range []string{"D1", "D2", "D3", "E1", "A1", "E2", "E3"} {
		if strings.Contains(got, view(gone)) {
			t.Errorf("%s is still in the document", gone)
		}
	}
	if !strings.Contains(got, view("A2")) || !strings.Contains(got, "- [2026-11-13] Eについての見立てです。") {
		t.Errorf("the document:\n%s", got)
	}

	// Once the document is within its targets, or an answer changed nothing,
	// the model is not asked again.
	m = &model{fewer: func(int) (string, error) { return drop("3", "理由です。"), nil }}
	if _, _, done := k.shorten(context.Background(), m.think, k.now(), sectioned(-500, 10), ""); len(m.kinds) != 1 || len(done) != 1 {
		t.Errorf("within the targets after the first time: asked %v", m.kinds)
	}
	for name, fewer := range map[string]func(int) (string, error){
		"a failing model": func(int) (string, error) { return "", errors.New("ログインが切れています") },
		"another shape":   func(int) (string, error) { return "省けるものはありませんでした。", nil },
	} {
		m = &model{fewer: fewer}
		if got, _, done := k.shorten(context.Background(), m.think, k.now(), doc, ""); len(m.kinds) != 1 || done != nil || got != doc {
			t.Errorf("%s: asked %v, %+v", name, m.kinds, done)
		}
	}
}

// sentences returns n sentences that make up one long item.
func sentences(n int) string {
	var b strings.Builder
	for i := range n {
		fmt.Fprintf(&b, "%d度めにも、同じことに気づきました。", i+1)
	}
	return b.String()
}

func TestSleepShortensBeforeTheRewrite(t *testing.T) {
	long, short := sentences(20), "同じことに、何度も気づきました。何日も続いたので、確かな見立てです。"
	first, second, once := "表より先に、おすすめを求められることが続きました。", "おすすめを先に書くと、返事が早いようです。何度か続いています。", "色の好みを1度うかがいました。まだ1度のことです。"
	both, reason := "おすすめを先に求められることが、何度も続いています。", "1度うかがっただけで、その後は話に出ませんでした。"
	head := "# わたしのこと\n\n## わたし自身\n\n- [2026-11-01] 結論を先に聞きたい方だと考えています。\n\n## 仕事モードで\n\n" + strings.Repeat("ん", targetChars) + "\n\n"
	before := head + "- [2026-11-02] " + long + "\n- [2026-11-03] " + first + "\n- [2026-11-05] " + second + "\n- [2026-10-27] " + once + "\n"
	// The item summed up keeps its day, and the two made one get the newer of theirs.
	after := head + "- [2026-11-02] " + short + "\n- [2026-11-05] " + both
	open := func(m *model) *Keeper {
		k := keeper(t)
		if err := k.Records.WriteFileNoSync(k.Name, []byte(before), 0o644); err != nil {
			t.Fatal(err)
		}
		k.Think = m.think
		if m.rewrite == nil {
			m.rewrite = func(previous string) string { return previous + "\n- 新しく気づいたことです。" }
		}
		k.AddNote(Note{Text: "気づいたことです。"})
		return k
	}
	sum := func() (string, error) { return item(1, short), nil }
	fewer := func(round int) (string, error) {
		if round == 1 {
			return one("3,4", both) + drop("5", reason), nil
		}
		return "これ以上は、ありません。", nil
	}

	m := &model{sum: sum, fewer: fewer}
	k := open(m)
	night, err := k.Sleep(context.Background(), false)
	if err != nil || !night.Accepted || !reflect.DeepEqual(m.kinds, []string{"sum", "fewer", "fewer", "rewrite"}) {
		t.Fatalf("night = %+v, %v, asked %v", night, err, m.kinds)
	}
	if want := after + "\n- [2026-11-17] 新しく気づいたことです。\n"; k.Document() != want {
		t.Errorf("the document:\n%s", k.Document())
	}
	// The night keeps the texts as they were and as they are, where the page reads them.
	want := []Shortened{{Before: []string{long}, After: short}, {Before: []string{first, second}, After: both}, {Before: []string{once}, Reason: reason}}
	if !reflect.DeepEqual(night.Shortened, want) || !reflect.DeepEqual(k.History(1)[0].Shortened, want) {
		t.Errorf("the record of the night = %+v", night.Shortened)
	}
	// The second step is given the document as the first left it.
	if p := m.prompts[1]; !strings.Contains(p, "- （2）[2026-11-02] "+short+"\n- （3）[2026-11-03] "+first) || strings.Contains(p, "1度めにも") {
		t.Error("the second step was not given the summed up item")
	}
	// The rewrite is told the shortened text, its size and its sentences,
	// and is not asked to take anything out.
	whole, _ := lengths(after)
	rewrite := m.last("rewrite")
	for _, want := range []string{
		"### 前の「わたしのこと」\n\n" + after + "\n\n### これまでの書き留め",
		fmt.Sprintf("- いまの「わたしのこと」は、日付と日数を除いて%s字です。目安の%s字を%s字超えています。\n", grouped(whole), grouped(targetChars), grouped(whole-targetChars)),
		"前の「わたしのこと」は5文です。",
		"そこで短くなった項目、1つになった項目、省かれた項目を、元の形に戻しません。",
	} {
		if !strings.Contains(rewrite, want) {
			t.Errorf("the rewrite prompt lacks %q", want)
		}
	}
	// Counted against the text before the shortening, the same result would
	// have lost more sentences than one night allows.
	if err := k.check(before, StripDates(k.Document()), false); err == nil || !strings.Contains(err.Error(), "1晩で削れるのは12文までです") {
		t.Errorf("the shortening would have fit the allowance anyway: %v", err)
	}

	// Neither step failing stops the other or the rewrite.
	failing := func() (string, error) { return "", errors.New("ログインが切れています") }
	m = &model{sum: failing, fewer: fewer}
	k = open(m)
	if night, err := k.Sleep(context.Background(), false); err != nil || !night.Accepted || !reflect.DeepEqual(night.Shortened, want[1:]) {
		t.Fatalf("the first step failing: %+v, %v", night, err)
	}
	if want := head + "- [2026-11-02] " + long + "\n- [2026-11-05] " + both + "\n- [2026-11-17] 新しく気づいたことです。\n"; k.Document() != want {
		t.Errorf("the first step failing: the document:\n%s", k.Document())
	}
	m = &model{sum: sum, fewer: func(int) (string, error) { return failing() }}
	k = open(m)
	if night, err := k.Sleep(context.Background(), false); err != nil || !night.Accepted || len(night.Shortened) != 1 || !reflect.DeepEqual(m.kinds, []string{"sum", "fewer", "rewrite"}) {
		t.Fatalf("the second step failing: %+v, %v, asked %v", night, err, m.kinds)
	}
	m = &model{sum: failing}
	k = open(m)
	if night, err := k.Sleep(context.Background(), false); err != nil || !night.Accepted || night.Shortened != nil || !reflect.DeepEqual(m.kinds, []string{"sum", "fewer", "rewrite"}) {
		t.Fatalf("both steps failing: %+v, %v, asked %v", night, err, m.kinds)
	}
	if want := strings.TrimSpace(before) + "\n- [2026-11-17] 新しく気づいたことです。\n"; k.Document() != want {
		t.Errorf("both steps failing: the document:\n%s", k.Document())
	}

	// A rewrite that is not accepted leaves the document as it was, and the
	// shortening is done again the next night.
	m = &model{sum: sum, fewer: fewer, rewrite: func(string) string { return "# 別の題" }}
	k = open(m)
	night, err = k.Sleep(context.Background(), false)
	if err != nil || night.Accepted || night.Shortened != nil || k.Document() != before {
		t.Fatalf("a refused night = %+v, %v", night, err)
	}
}

func TestShorteningTheSharedPartIsLeftToTheSideThatMerges(t *testing.T) {
	long, short := sentences(20), "同じことに、何度も気づきました。"
	first, second, both := "結論を先に聞きたい方だと考えています。", "結論から話すと、喜ばれるようです。何度か続いています。", "結論を先に聞きたい方のようです。何度か続いています。"
	doc := func(label string) string {
		return "# わたしのこと\n\n## わたし自身\n\n" + strings.Repeat("ん", targetCoreChars) + "\n\n- [2026-11-02] " + long + "\n- [2026-11-04] " + first + "\n- [2026-11-03] " + second +
			"\n\n## " + label + "で\n\n- [2026-11-03] 短い返事が喜ばれるようです。\n"
	}
	open := func(label string, chatSide bool) (*Keeper, *model) {
		k := keeper(t)
		k.Label, k.ChatSide = label, chatSide
		if err := k.Records.WriteFileNoSync(k.Name, []byte(doc(label)), 0o644); err != nil {
			t.Fatal(err)
		}
		m := &model{
			sum:     func() (string, error) { return item(1, short), nil },
			fewer:   func(int) (string, error) { return one("2,3", both), nil },
			rewrite: func(previous string) string { return previous },
		}
		k.Think = m.think
		return k, m
	}

	// The side whose core is merged elsewhere does not touch it.
	home, m := open("家庭モード", true)
	home.AddNote(Note{Text: "気づいたことです。"})
	if night, err := home.Sleep(context.Background(), false); err != nil || !night.Accepted || night.Shortened != nil || !reflect.DeepEqual(m.kinds, []string{"rewrite"}) || home.Document() != doc("家庭モード") {
		t.Fatalf("the side that does not merge: %+v, %v, asked %v", night, err, m.kinds)
	}

	// The side that merges shortens it, and reads the other side's core with
	// the same changes.
	work, m := open("仕事モード", false)
	work.PeerLabel = "家庭モード"
	theirs := Core(home.Document())
	work.PeerCore = func(context.Context) (string, error) { return theirs, nil }
	shared := ""
	work.ShareCore = func(_ context.Context, core string) error { shared = core; return nil }
	// The same core on both sides and nothing new: no night, and no shortening.
	if night, _ := work.Sleep(context.Background(), false); !night.Skipped || len(m.prompts) != 0 {
		t.Fatalf("a night with nothing new: %+v, asked %v", night, m.kinds)
	}
	theirs += "\n- [2026-11-16] ご家族には、理由も添えます。"
	night, err := work.Sleep(context.Background(), false)
	if err != nil || !night.Accepted || len(night.Shortened) != 2 || !reflect.DeepEqual(m.kinds, []string{"sum", "fewer", "fewer", "rewrite"}) {
		t.Fatalf("the side that merges: %+v, %v, asked %v", night, err, m.kinds)
	}
	// Only the shared part is over, so only its items carry a number.
	if p := m.prompts[1]; !strings.Contains(p, "- 「わたし自身」の節を、") || !strings.Contains(p, "- （3）[2026-11-03] "+second+"\n") || !strings.Contains(p, "- [2026-11-03] 短い返事が喜ばれるようです。") {
		t.Errorf("the second step:\n%s", p)
	}
	want := "- [2026-11-02] " + short + "\n- [2026-11-04] " + both
	_, received, _ := strings.Cut(m.last("rewrite"), "### 家庭モードから届いた「わたし自身」")
	if !strings.Contains(received, want+"\n- [2026-11-16] ご家族には、理由も添えます。") || strings.Contains(m.last("rewrite"), long) || strings.Contains(m.last("rewrite"), second) {
		t.Errorf("the core the other side sent:\n%s", received)
	}
	if !strings.HasSuffix(shared, want) {
		t.Errorf("the core given back:\n%s", shared)
	}
}
