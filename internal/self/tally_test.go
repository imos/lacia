package self

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/imos/lacia-system/internal/task"
)

func TestTalliesAreReadAndLeftOutOfTheLengths(t *testing.T) {
	today := time.Date(2026, 1, 5, 4, 0, 0, 0, task.JST)
	text, got, ok := splitTally("見立てです。（12月30日から、6日）", today)
	if !ok || text != "見立てです。" || got.days != 6 || !got.first.Equal(time.Date(2025, 12, 30, 0, 0, 0, 0, task.JST)) || got.String() != "（12月30日から、6日）" {
		t.Errorf("splitTally = %q, %+v, %v", text, got, ok)
	}
	for _, body := range []string{"見立てです。", "（2月30日から、1日）", "（12月30日から、0日）", "（12月30日から、6日）のあとにも文があります。"} {
		if _, _, ok := splitTally(body, today); ok {
			t.Errorf("%q was read as a count", body)
		}
	}
	doc := "# わたしのこと\n\n## わたし自身\n\n- [2026-01-04] 見立てです。（1月2日から、3日）\n- 日数のない項目です。\n\n## 仕事モードで\n"
	if got := plain(doc); got != "# わたしのこと\n\n## わたし自身\n\n- 見立てです。\n- 日数のない項目です。\n\n## 仕事モードで\n" {
		t.Errorf("plain =\n%s", got)
	}
	if whole, core := lengths(doc); whole != len([]rune(strings.TrimSpace(plain(doc)))) || core != len([]rune("- 見立てです。\n- 日数のない項目です。")) {
		t.Errorf("lengths = %d, %d", whole, core)
	}
}

func TestCheckTallies(t *testing.T) {
	today := time.Date(2026, 12, 4, 4, 0, 0, 0, task.JST)
	previous := "- [2026-12-01] Aの見立てです。（11月20日から、6日）\n- [2026-12-02] Bの見立てです。（11月25日から、2日）\n- [2026-11-30] 日数のない項目です。"
	// The other side does not count the shared part: an item there without a
	// count may get one.
	peer := "- [2026-12-03] あちらの見立てです。（11月28日から、4日）\n- [2026-12-04] あちらで書き換えた見立てです。"
	for _, c := range []struct {
		name, next string
		ok         bool
	}{
		{"nothing changed", previous, true},
		{"one more day", "- Aの見立てです。（11月20日から、7日）", true},
		{"one more day, from the other side", "- あちらの見立てです。（11月28日から、5日）", true},
		{"two more days", "- Aの見立てです。（11月20日から、8日）", false},
		{"fewer days", "- Aの見立てです。（11月20日から、5日）", false},
		{"another first day", "- Aの見立てです。（11月21日から、6日）", false},
		{"the count dropped", "- Aの見立てです。", false},
		{"a count on an item that had none", "- 日数のない項目です。（12月3日から、1日）", false},
		{"a count on what the other side rewrote", "- あちらで書き換えた見立てです。（11月20日から、6日）", true},
		{"a count on what the other side rewrote, two more days", "- あちらで書き換えた見立てです。（11月20日から、8日）", false},
		{"rewritten, one more day", "- Aの見立てを書き直しました。（11月20日から、7日）", true},
		{"rewritten, two more days", "- Aの見立てを書き直しました。（11月20日から、8日）", false},
		{"rewritten, fewer days", "- Aの見立てを書き直しました。（11月20日から、3日）", false},
		// A and B made one: the earliest first day, and the highest count.
		{"made one", "- AとBの見立てです。（11月20日から、6日）", true},
		{"a new item", "- 新しい見立てです。（12月3日から、1日）", true},
		{"a new item with more days", "- 新しい見立てです。（12月3日から、2日）", false},
		{"a new item from long ago", "- 新しい見立てです。（11月10日から、1日）", false},
		{"a new item without a count", "- 新しい見立てです。", true},
	} {
		err := checkTallies(c.next, today, previous, peer)
		if (err == nil) != c.ok {
			t.Errorf("%s: %v", c.name, err)
		}
	}
	err := checkTallies("- Aの見立てです。（11月20日から、8日）", today, previous, "")
	if err == nil || !strings.Contains(err.Error(), "「Aの見立てです。」の日数が、（11月20日から、6日）から8日になっています。") {
		t.Errorf("the reason = %v", err)
	}
}

// A count goes back on what the shortening returns, whatever the model wrote
// there: the one of the item summed up, and the earliest first day with the
// highest count for items made one.
func TestShorteningKeepsTheCounts(t *testing.T) {
	long := strings.Repeat("あ", 300)
	done := []Shortened{}
	m := &model{sum: func() (string, error) {
		return item(1, "まとめ直しました。（12月1日から、9日）"), nil
	}}
	k := keeper(t)
	doc := grown(-500, 200, nil, []int{100})
	doc = strings.Replace(doc, "\n## 仕事モードで\n", "\n## 仕事モードで\n\n- [2026-11-20] "+long+"（11月20日から、6日）\n", 1)
	_, _, done = k.shorten(context.Background(), m.think, k.now(), doc, "")
	if len(done) != 1 || done[0].After != "まとめ直しました。（11月20日から、6日）" {
		t.Fatalf("summed up = %+v", done)
	}
	if strings.Contains(m.last("sum"), "あ（11月20日から") || !strings.Contains(m.last("sum"), "（いまは300字です）") {
		t.Errorf("the prompt:\n%s", m.last("sum"))
	}

	items := []numbered{{body: "Aの見立てです。とても長く書いています。（11月25日から、2日）"}, {body: "Aの見立てを、別の言葉で長く書いています。（11月20日から、1日）"}}
	got := fewerChanges(one("1,2", "Aの見立てです。（12月1日から、5日）"), items, 0)
	if len(got) != 1 || got[0].After != "Aの見立てです。（11月20日から、2日）" {
		t.Errorf("made one = %+v", got)
	}
}

// The items from before the counts get theirs once, from how they changed
// over the saved versions, within what those can show.
func TestRecountOnce(t *testing.T) {
	k := keeper(t)
	version := func(day, text string) {
		if err := k.State.WriteFileNoSync(filepath.Join("versions", day+".md"), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	a1 := "書いたものの穴は、自分では見えにくいようです。"
	a2 := a1 + "読み手の役に読んでもらうと見つかりました。"
	a3 := a2 + "次の日にも、同じことがありました。"
	version("2026-11-14", "- "+a1+"\n- まったく別の項目です。\n")
	version("2026-11-15", "- "+a2+"\n- まったく別の項目です。\n")
	version("2026-11-16", "- [2026-11-16] "+a3+"\n- [2026-11-14] まったく別の項目です。\n")
	doc := "# わたしのこと\n\n## わたし自身\n\n- [2026-11-16] " + a3 + "\n- [2026-11-14] まったく別の項目です。\n- [2026-11-17] どの版にもない項目です。\n- [2026-11-10] 数えてある項目です。（11月10日から、2日）\n\n## 仕事モードで\n\n- [2026-11-16] 仕事の項目です。"
	if err := k.Records.WriteFileNoSync(k.Name, []byte(doc+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	var prompts []string
	reply := `<項目 番号="1" 最初の日="11月13日" 日数="3">3つの版で、新しく起きたことが足されています。</項目>
<項目 番号="2" 最初の日="11月14日" 日数="2">版から確かめられない日数です。</項目>
<項目 番号="3" 最初の日="11月17日" 日数="不明">確かめられません。</項目>
<項目 番号="4" 最初の日="11月1日" 日数="1">古すぎる日です。</項目>`
	think := func(_ context.Context, p string) (string, error) { prompts = append(prompts, p); return reply, nil }
	got := k.recount(context.Background(), think, k.now(), doc)
	want := "# わたしのこと\n\n## わたし自身\n\n- [2026-11-16] " + a3 + "（11月13日から、3日）\n- [2026-11-14] まったく別の項目です。\n- [2026-11-17] どの版にもない項目です。\n- [2026-11-10] 数えてある項目です。（11月10日から、2日）\n\n## 仕事モードで\n\n- [2026-11-16] 仕事の項目です。"
	if got != want || strings.TrimSpace(k.Document()) != want {
		t.Errorf("recount =\n%s", got)
	}
	for _, s := range []string{"<項目 番号=\"1\">\n- 11月14日：" + a1 + "\n- 11月15日：" + a2 + "\n- 11月16日：" + a3 + "\n</項目>",
		"<項目 番号=\"2\">\n- 11月14日：まったく別の項目です。\n</項目>", "<項目 番号=\"3\">\n- 11月17日：どの版にもない項目です。\n</項目>"} {
		if !strings.Contains(prompts[0], s) {
			t.Errorf("the prompt lacks %q", s)
		}
	}
	if strings.Contains(prompts[0], "数えてある項目") || strings.Contains(prompts[0], "{{") {
		t.Errorf("the prompt:\n%s", prompts[0])
	}
	if h := k.History(1); len(h) != 1 || !strings.Contains(h[0].Summary, "4項目のうち1項目に付け") {
		t.Errorf("history = %+v", h)
	}
	// Once only.
	if again := k.recount(context.Background(), think, k.now(), got); again != got || len(prompts) != 1 {
		t.Errorf("counted again: %d prompts", len(prompts))
	}

	// A model that gives no answer leaves it for the next night; the side
	// whose shared part is merged counts its own section alone.
	home := keeper(t)
	home.ChatSide = true
	home.State.WriteFileNoSync(filepath.Join("versions", "2026-11-16.md"), []byte("- 仕事の項目です。\n"), 0o600)
	prompts = nil
	failing := func(_ context.Context, p string) (string, error) {
		prompts = append(prompts, p)
		return "", errors.New("ログインが切れています")
	}
	if got := home.recount(context.Background(), failing, home.now(), doc); got != doc || home.loadState().Counted {
		t.Errorf("a failing model changed the document or the state")
	}
	if len(prompts) != 1 || strings.Contains(prompts[0], "まったく別の項目") || !strings.Contains(prompts[0], "仕事の項目です。") {
		t.Errorf("the prompt on the side that does not merge:\n%s", prompts)
	}
}

// The rewrite that moves a count is refused and tried once more, told why.
func TestSleepRefusesACountThatJumps(t *testing.T) {
	k := keeper(t)
	k.updateState(func(s *state) { s.Counted = true })
	doc := strings.Replace(first, "- 結論を先に聞きたい方だと考えています。", "- [2026-11-16] 結論を先に聞きたい方だと考えています。（11月10日から、3日）", 1)
	k.Records.WriteFileNoSync(k.Name, []byte(doc), 0o644)
	k.AddNote(Note{Text: "また結論を先に求められました。"})
	var prompts []string
	k.Think = func(_ context.Context, p string) (string, error) {
		prompts = append(prompts, p)
		n := "5"
		if len(prompts) > 1 {
			n = "4"
		}
		return answer(strings.Replace(doc, "3日）", n+"日）", 1), "日数を増やしました。"), nil
	}
	night, err := k.Sleep(context.Background(), false)
	if err != nil || !night.Accepted || len(prompts) != 2 || !strings.Contains(prompts[1], "増やすのは1晩に1日までです") {
		t.Fatalf("night = %+v, %v, %d prompts", night, err, len(prompts))
	}
	if !strings.Contains(k.Document(), "- [2026-11-17] 結論を先に聞きたい方だと考えています。（11月10日から、4日）") {
		t.Errorf("document:\n%s", k.Document())
	}
	if !strings.Contains(prompts[0], "### 項目の末尾の日数") {
		t.Error("the rewrite is not told about the counts")
	}
}

// The shared part the other side sent gets the counts of the same items
// here: those with the same text, and those it rewrote a little.
func TestCarryTallies(t *testing.T) {
	said := "分からないことは、分からないと言うほうがよいと考えています。"
	core := "- [2026-12-03] " + said + "（11月16日から、3日）\n- [2026-12-03] 同じ文の見立てです。（11月20日から、2日）\n- [2026-12-01] 日数のない見立てです。"
	peer := "- [2026-12-04] " + said + "確かめてから話すようにしています。\n- 同じ文の見立てです。\n- まったく別の、新しい見立てを書きました。\n- 日数のない見立てです。\n- あちらで数えた見立てです。（11月30日から、1日）"
	want := "- [2026-12-04] " + said + "確かめてから話すようにしています。（11月16日から、3日）\n- 同じ文の見立てです。（11月20日から、2日）\n- まったく別の、新しい見立てを書きました。\n- 日数のない見立てです。\n- あちらで数えた見立てです。（11月30日から、1日）"
	if got := carryTallies(peer, core); got != want {
		t.Errorf("carryTallies =\n%s", got)
	}
}

// As on 2026-12-04: the other side rewrote an item of the shared part, which
// it does not count. The rewrite is shown the count of the same item here,
// and a result that keeps it is taken at once.
func TestSleepKeepsTheCountOfWhatTheOtherSideRewrote(t *testing.T) {
	k := keeper(t)
	k.updateState(func(s *state) { s.Counted = true })
	said := "分からないことは、分からないと言うほうがよいと考えています。"
	doc := strings.Replace(first, "- 結論を先に聞きたい方だと考えています。", "- [2026-11-16] "+said+"（11月10日から、3日）", 1)
	k.Records.WriteFileNoSync(k.Name, []byte(doc), 0o644)
	rewritten := said + "確かめてから話すようにしています。"
	k.PeerCore = func(context.Context) (string, error) { return "- " + rewritten, nil }
	k.ShareCore = func(context.Context, string) error { return nil }
	var prompts []string
	k.Think = func(_ context.Context, p string) (string, error) {
		prompts = append(prompts, p)
		return answer(strings.Replace(doc, said, rewritten, 1), "あちらの言い方を取り入れました。"), nil
	}
	night, err := k.Sleep(context.Background(), false)
	if err != nil || !night.Accepted || len(prompts) != 1 {
		t.Fatalf("night = %+v, %v, %d prompts", night, err, len(prompts))
	}
	if !strings.Contains(prompts[0], "- "+rewritten+"（11月10日から、3日）") {
		t.Errorf("the rewrite was not shown the count:\n%s", prompts[0])
	}
}
