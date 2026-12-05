package self

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestNightTickAddsTextBeforeMaterialsAndStillChecksTheResult(t *testing.T) {
	k := keeper(t)
	k.At = "04:15"
	k.TidyAddition = "整理だけに足します。{{EXCHANGES}}"
	k.RewriteAddition = "書き直しだけに足します。{{PREVIOUS}}"
	k.TidyTell = func(string, string) error { return nil }
	k.Exchanges = func(time.Time) []Exchange { return []Exchange{{At: k.Now(), Text: "試験用の記録です。"}} }
	turn := 0
	k.Think = func(_ context.Context, prompt string) (string, error) {
		turn++
		before, material, ok := strings.Cut(prompt, "## 材料")
		if !ok || !strings.Contains(material, "試験用の記録です") {
			t.Fatalf("missing material for turn %d", turn)
		}
		switch turn {
		case 1:
			if !strings.Contains(before, k.TidyAddition) || strings.Contains(before, k.RewriteAddition) {
				t.Fatalf("wrong additions in tidy turn")
			}
			return "<話題>試験</話題>\n<覚えておく候補>なし</覚えておく候補>", nil
		case 2, 3:
			if !strings.Contains(before, k.RewriteAddition) || strings.Contains(before, k.TidyAddition) {
				t.Fatalf("wrong additions in rewrite turn")
			}
			return "保存できない形式です。", nil
		default:
			return "", fmt.Errorf("unexpected turn %d", turn)
		}
	}
	if _, err := k.AddNote(Note{Text: "試験のための書き留めです。"}); err != nil {
		t.Fatal(err)
	}
	run := 0
	k.Finished = func(at time.Time, n Night, err error) {
		run++
		if at.Format("15:04") != "04:15" || n.Accepted || n.TidyFailed || n.Failure == "" || n.Draft == "" || err != nil {
			t.Errorf("finished: %v %+v %v", at, n, err)
		}
	}
	now := k.Now()
	k.Tick(context.Background(), now)
	k.Tick(context.Background(), now.Add(15*time.Minute))
	k.Tick(context.Background(), now.Add(time.Hour))
	if turn != 3 || run != 1 || k.Document() != "" || len(k.Notes()) != 1 {
		t.Fatalf("turns = %d, runs = %d, document=%q, notes = %v", turn, run, k.Document(), k.Notes())
	}
}

// doc builds a document whose shared part and whose own part hold the given
// numbers of characters apart from the fixed lines.
func doc(core, own int) string {
	return "# わたしのこと\n\n## わたし自身\n\n- " + strings.Repeat("あ", core) + "\n\n## 仕事モードで\n\n- " + strings.Repeat("い", own) + "\n"
}

func TestNightPromptTellsTheSizeAndLeavesTheShorteningAsItIs(t *testing.T) {
	k := keeper(t)
	got := k.prompt(k.now(), first, nil, nil, "", false, "")
	for _, want := range []string{
		"長さの目安は、日付と日数を除いて、全体で8,000字、「わたし自身」の節で4,000字です。全体が10,000字、「わたし自身」の節が5,000字を超えた案は、採用できません。",
		fmt.Sprintf("- いまの「わたしのこと」は、日付と日数を除いて%d字です。目安の8,000字まで、あと%s字です。\n", utf8.RuneCountInString(strings.TrimSpace(first)), grouped(8000-utf8.RuneCountInString(strings.TrimSpace(first)))),
		"- そのうち「わたし自身」の節は、日付と日数を除いて21字です。目安の4,000字まで、あと3,979字です。\n",
		"そこで短くなった項目、1つになった項目、省かれた項目を、元の形に戻しません。字数を減らすために、いまある項目を書き換える必要もありません。新しく気づいたことは、見送らずに書き足します。書き直したあとに目安を超えていても、採用します。",
		// The length an item is asked to stay within is the one over which it is summed up.
		"- 1項目は、250字までを目安にします。すでにある項目に書き足すときは、書き足したあとの本文が250字に収まるようにします。",
		"長さを収めるためにその項目の文を書き換えることは、言い回しだけを直すことには当たりません。",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("the prompt lacks %q", want)
		}
	}
	if strings.Contains(got, "{{") {
		t.Errorf("a mark was left in the prompt:\n%s", got)
	}

	// Over a target, the night is told by how much, and is not asked to take
	// it out: that is done before the rewrite. The days at the head of the
	// items are not counted.
	long := strings.Replace(doc(4871, 2000), "- あ", "- [2026-11-15] あ", 1)
	n := utf8.RuneCountInString(strings.TrimSpace(doc(4871, 2000)))
	got = k.prompt(k.now(), long, nil, nil, "", false, "")
	for _, want := range []string{
		fmt.Sprintf("- いまの「わたしのこと」は、日付と日数を除いて%s字です。目安の8,000字まで、あと%s字です。\n", grouped(n), grouped(8000-n)),
		"- そのうち「わたし自身」の節は、日付と日数を除いて4,873字です。目安の4,000字を873字超えています。\n- 目安を超えている分は、",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("the prompt lacks %q", want)
		}
	}
	whole := doc(100, 9000)
	over := utf8.RuneCountInString(strings.TrimSpace(whole)) - 8000
	want := fmt.Sprintf("目安の8,000字を%s字超えています。\n", grouped(over))
	if got = k.prompt(k.now(), whole, nil, nil, "", false, ""); !strings.Contains(got, want) || strings.Contains(got, "今夜は、いまある項目をまとめて") {
		t.Errorf("the prompt lacks %q, or still asks to take it out", want)
	}
	// The first night has nothing to measure.
	if got = k.prompt(k.now(), "", nil, nil, "", false, ""); strings.Contains(got, "日付と日数を除いて0字") || strings.Contains(got, "{{SIZE}}") {
		t.Error("the first night was told a size")
	}
}

func TestCheckRefusesOnlyWhatIsOverTheLimits(t *testing.T) {
	k := keeper(t)
	fill := func(n int) string { return first + strings.Repeat("あ", n-utf8.RuneCountInString(first)) }
	// Over the target is kept: only the limit refuses.
	for _, n := range []int{8001, 10000} {
		if err := k.check("", fill(n), false); err != nil {
			t.Errorf("%d characters: %v", n, err)
		}
	}
	if err := k.check("", fill(10001), false); err == nil || !strings.Contains(err.Error(), "上限の10,000字を超えています") || !strings.Contains(err.Error(), "あと1字減らしてください") {
		t.Errorf("10,001 characters: %v", err)
	}
	// A document over the limit, as when the limit was lowered, may come
	// back as long as it was, but not longer.
	if err := k.check(fill(12000), fill(11000), false); err != nil {
		t.Errorf("shorter than before, over the limit: %v", err)
	}
	if err := k.check(fill(12000), fill(12001), false); err == nil {
		t.Error("a document over the limit must not grow")
	}
	// The days at the head of the items are not counted.
	dated := strings.Replace(fill(10000), "- 結論", "- [2026-11-15] 結論", 1)
	if err := k.check("", dated, false); err != nil {
		t.Errorf("10,000 characters and a day: %v", err)
	}
	// No limit of lines: many short items are as long as they are.
	if err := k.check("", first+strings.Repeat("- 短い項目です。\n", 300), false); err != nil {
		t.Errorf("300 short items: %v", err)
	}
	// The shared part has its own limit, the one the other side accepts.
	fits := doc(4998, 100)
	if n := utf8.RuneCountInString(StripDates(Core(fits))); n != 5000 {
		t.Fatalf("the shared part has %d characters", n)
	}
	if err := k.check("", fits, false); err != nil {
		t.Errorf("a shared part of 5,000 characters: %v", err)
	}
	if _, err := k.SetCore(Core(fits)); err != nil {
		t.Errorf("SetCore refused what check accepts: %v", err)
	}
	tooLong := doc(4999, 100)
	if err := k.check("", tooLong, false); err == nil || !strings.Contains(err.Error(), "「わたし自身」の節が5,001字あり、上限の5,000字を超えています") {
		t.Errorf("a shared part of 5,001 characters: %v", err)
	}
	if _, err := k.SetCore(Core(tooLong)); err == nil {
		t.Error("SetCore accepted what check refuses")
	}
}

// A result over a limit gets a second try that is told to merge, not to
// leave out what is new.
func TestSleepRetriesWhenTheSharedPartIsTooLong(t *testing.T) {
	k := keeper(t)
	// Within the target, so that no shortening comes before the rewrite.
	if err := k.Records.WriteFileNoSync(k.Name, []byte(doc(3900, 100)), 0o644); err != nil {
		t.Fatal(err)
	}
	var prompts []string
	k.Think = func(_ context.Context, p string) (string, error) {
		prompts = append(prompts, p)
		if len(prompts) == 1 {
			return answer(strings.Replace(doc(3900, 100), "\n\n## 仕事モードで", "\n- "+strings.Repeat("う", 1100)+"\n\n## 仕事モードで", 1), "足しました。"), nil
		}
		return answer(strings.Replace(doc(3900, 100), "\n\n## 仕事モードで", "\n- 新しく気づいたことです。\n\n## 仕事モードで", 1), "まとめてから足しました。"), nil
	}
	k.AddNote(Note{Text: "気づいたことです。"})
	night, err := k.Sleep(context.Background(), false)
	if err != nil || !night.Accepted || len(prompts) != 2 {
		t.Fatalf("night = %+v, %v, prompts = %d", night, err, len(prompts))
	}
	for _, want := range []string{"「わたし自身」の節が", "上限の5,000字を超えています。この節に書き足す前に、この節の項目をまとめて減らしてください", "変えた文の数が上限を超えたときは、入りきらない分を次の夜に回してください。"} {
		if !strings.Contains(prompts[1], want) {
			t.Errorf("the second try lacks %q", want)
		}
	}
	if !strings.Contains(k.Document(), "新しく気づいたことです。") {
		t.Errorf("the document lacks what was new:\n%s", k.Document())
	}
}

// Over the limit, as when the limit was lowered, the night is told the
// length it must stay within, and no longer that it may grow.
func TestNightPromptOverTheLimitTellsTheRealLimit(t *testing.T) {
	k := keeper(t)
	over := doc(100, 10500)
	n, _ := lengths(over)
	got := k.prompt(k.now(), over, nil, nil, "", false, "")
	for _, want := range []string{
		fmt.Sprintf("今夜の案は、日付と日数を除いて全体で%s字までにしてください。", grouped(n)),
		"入りきらない気づきは、今夜は見送って、次の夜に回してください。",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("the prompt lacks %q", want)
		}
	}
	for _, not := range []string{"見送らずに書き足します", "目安を超えていても、採用します"} {
		if strings.Contains(got, not) {
			t.Errorf("the prompt still says %q", not)
		}
	}
	// The refusal names the same limit, and how much to take out.
	err := k.check(over, strings.Replace(over, "- い", "- 新しく気づいたことです。\n- い", 1), false)
	want := fmt.Sprintf("今夜の上限の%s字を超えています。前の文書が上限の10,000字を超えているので、前の文書より長くはできません。あと15字減らしてください。", grouped(n))
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("the refusal = %v", err)
	}
}

// A result with several problems is told all of them at once, with the
// items it could shorten and their lengths.
func TestSleepTellsEveryProblemAtOnce(t *testing.T) {
	k := keeper(t)
	k.updateState(func(s *state) { s.Counted = true })
	base := strings.Replace(doc(3900, 100), "\n\n## 仕事モードで", "\n- 結論を先に聞きたい方です。（11月16日から、1日）\n\n## 仕事モードで", 1)
	if err := k.Records.WriteFileNoSync(k.Name, []byte(base), 0o644); err != nil {
		t.Fatal(err)
	}
	var prompts []string
	k.Think = func(_ context.Context, p string) (string, error) {
		prompts = append(prompts, p)
		if len(prompts) == 1 {
			grown := strings.Replace(base, "1日）", "3日）", 1)
			return answer(strings.Replace(grown, "\n\n## 仕事モードで", "\n- "+strings.Repeat("う", 1100)+"\n\n## 仕事モードで", 1), "足しました。"), nil
		}
		return answer(strings.Replace(base, "1日）", "2日）", 1), "直しました。"), nil
	}
	k.AddNote(Note{Text: "また結論を先に求められました。"})
	night, err := k.Sleep(context.Background(), false)
	if err != nil || !night.Accepted || len(prompts) != 2 {
		t.Fatalf("night = %+v, %v, prompts = %d", night, err, len(prompts))
	}
	for _, want := range []string{
		"増やすのは1晩に1日までです",
		"「わたし自身」の節が5,0",
		"この節では、あと",
		"#### 「わたし自身」の節で減らす候補",
		"今夜足したり変えたりした項目です。\n\n- 1,100字：" + strings.Repeat("う", 40) + "…",
		"ほかの長い項目です。\n\n- 3,900字：",
	} {
		if !strings.Contains(prompts[1], want) {
			t.Errorf("the second try lacks %q", want)
		}
	}
}
