package task

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func roundBody(report string, items ...string) string {
	body := "## ひとことで\n\n回を確かめるタスクです。\n\n## 次にすること\n\n" + OwnerName + "、結果を読みましたら、お知らせください。\n"
	if report != "" {
		body += "\n## 今回したこと\n\n" + report + "\n"
	}
	if len(items) > 0 {
		body += "\n## いまの状況\n\n" + strings.Join(items, "\n") + "\n"
	}
	return body
}

func writeBody(t *testing.T, s *Store, id, body string) {
	t.Helper()
	if _, err := s.WriteDoc(id, TaskFile, body, "local-codex"); err != nil {
		t.Fatal(err)
	}
}

func TestRoundProblems(t *testing.T) {
	old := "2026-12-01にいただいたご依頼を受け、調べました。\n\n- 1つ目です。\n- 2つ目です。\n- 3つ目です。"
	for name, c := range map[string]struct {
		previous, report string
		want             []string
	}{
		"first round":               {"", old, nil},
		"no report":                 {old, "", nil},
		"left alone":                {"日付のない、前の形です。", "日付のない、前の形です。", nil},
		"rewritten":                 {old, "2026-12-02にいただいたご指示を受け、直しました。\n\n- 4つ目です。", nil},
		"two lines kept":            {old, "2026-12-02にいただいたご指示を受け、直しました。\n\n- 1つ目です。\n- 2つ目です。", nil},
		"reworded, not added to":    {old, strings.Replace(old, "3つ目", "三つ目", 1), nil},
		"shortened":                 {old, strings.TrimSuffix(old, "\n- 3つ目です。"), nil},
		"added to":                  {old, old + "\n- 4つ目です。", []string{"4行残っています"}},
		"a new line above the old":  {old, "2026-12-02にいただいたご指示を受け、直しました。\n\n" + old, []string{"4行残っています"}},
		"a new first line, all old": {old, strings.Replace(old, "調べました", "直しました", 1), []string{"3行残っています"}},
		"no date":                   {old, "ご指示を受け、直しました。", []string{"日付で始まっていません"}},
		"no date in a first round":  {"", "ご指示を受け、直しました。", []string{"日付で始まっていません"}},
	} {
		got := RoundProblems(roundBody(c.previous), roundBody(c.report))
		if len(got) != len(c.want) {
			t.Errorf("%s: %q", name, got)
			continue
		}
		for i, want := range c.want {
			if !strings.Contains(got[i], want) {
				t.Errorf("%s: %q lacks %q", name, got[i], want)
			}
		}
	}
}

func TestFinishRoundRefusesTwiceThenLetsThrough(t *testing.T) {
	s := newLayoutStore(t)
	item, _ := s.Create(NewTask{Area: "work", Title: "回を確かめる", Status: Doing})
	first := "2026-11-24にいただいたご依頼を受け、調べました。\n\n- 1つ目です。\n- 2つ目です。\n- 3つ目です。"
	writeBody(t, s, item.ID, roundBody(first))
	if _, changed, err := s.FinishRound(item.ID, Review, "local-codex", ""); err != nil || !changed {
		t.Fatalf("a first round: %v", err)
	}
	s.SetStatus(item.ID, Doing, "local-codex", "")
	writeBody(t, s, item.ID, roundBody(first+"\n- 4つ目です。"))
	for i := 1; i <= MaxRoundRefusals; i++ {
		got, changed, err := s.FinishRound(item.ID, Review, "local-codex", "")
		if !errors.Is(err, ErrRoundUnrevised) || changed || !strings.Contains(err.Error(), "4行残っています") {
			t.Fatalf("refusal %d: %+v %v %v", i, got, changed, err)
		}
		if now, _ := s.Get(item.ID); now.Status != Doing {
			t.Fatalf("refusal %d moved the task to %s", i, now.Status)
		}
	}
	// The owner is told in the end, and the page says what was not put right.
	got, changed, err := s.FinishRound(item.ID, Review, "local-codex", "")
	if err != nil || !changed || got.Status != Review {
		t.Fatalf("the third change: %+v %v", got, err)
	}
	rounds, _ := s.Rounds(got)
	if len(rounds) != 2 || len(Unrevised(got, rounds)) != 1 || len(rounds[0].Unrevised) != 0 {
		t.Fatalf("rounds = %+v", rounds)
	}
	// A round begins with a clean count, and ends the notice once revised.
	s.SetStatus(item.ID, Doing, "local-codex", "")
	writeBody(t, s, item.ID, roundBody("2026-11-25にいただいたご指示を受け、直しました。"))
	got, changed, err = s.FinishRound(item.ID, Closing, "local-codex", "")
	if err != nil || !changed {
		t.Fatalf("a revised round: %v", err)
	}
	if rounds, _ = s.Rounds(got); len(Unrevised(got, rounds)) != 0 {
		t.Errorf("the notice stays: %+v", rounds[2])
	}
}

func TestFinishRoundLeavesOtherChangesAlone(t *testing.T) {
	s := newLayoutStore(t)
	undated := roundBody("日付のない報告です。")
	for _, status := range []Status{Cancelled, Todo} {
		item, _ := s.Create(NewTask{Area: "work", Title: "取りやめる", Status: Doing, Body: undated})
		if _, changed, err := s.FinishRound(item.ID, status, "", ""); err != nil || !changed {
			t.Errorf("%s: %v", status, err)
		}
	}
	item, _ := s.Create(NewTask{Area: "work", Title: "確認待ちから閉じる", Status: Review, Body: undated})
	if _, changed, err := s.FinishRound(item.ID, Done, "", ""); err != nil || !changed {
		t.Errorf("a task that is not being worked on: %v", err)
	}
	item, _ = s.Create(NewTask{Area: "work", Title: "サーバーが変える", Status: Doing, Body: undated})
	if _, changed, err := s.SetStatus(item.ID, Review, "サーバー", ""); err != nil || !changed {
		t.Errorf("the server's own change: %v", err)
	}
}

func TestRoundsTellHowTheTaskCameToBe(t *testing.T) {
	s := newLayoutStore(t)
	item, _ := s.Create(NewTask{Area: "work", Title: "経緯を並べる", Status: Doing})
	note := func(text string) { s.Log(item.ID, Event{Type: EventNote, Text: text}) }
	end := func() { s.SetStatus(item.ID, Review, "", ""); note("回のあいだに書いた記録です。") }
	writeBody(t, s, item.ID, roundBody("2026-11-24にいただいたご依頼を受け、調べました。\n\n- したことです。"))
	end()
	// The report stays as it was: the history speaks for the round.
	s.SetStatus(item.ID, Doing, "", "")
	note("ご質問をいただきました。詳しくは続きます。")
	note("お答えしました。")
	end()
	s.SetStatus(item.ID, Doing, "", "")
	writeBody(t, s, item.ID, roundBody("2026-11-25にいただいたご指示を受け、直しました。"))
	end()
	got, _ := s.Get(item.ID)
	rounds, err := s.Rounds(got)
	if err != nil || len(rounds) != 3 {
		t.Fatalf("%v %+v", err, rounds)
	}
	for i, want := range []string{"2026-11-24にいただいたご依頼を受け、調べました。", "ご質問をいただきました。 → お答えしました。", "2026-11-25にいただいたご指示を受け、直しました。"} {
		if rounds[i].Summary() != want || rounds[i].Number != i+1 {
			t.Errorf("round %d = %q, want %q", rounds[i].Number, rounds[i].Summary(), want)
		}
	}
	if !strings.Contains(rounds[0].Body, "したことです") || strings.Contains(rounds[2].Body, "したことです") {
		t.Error("a round does not keep its own body")
	}
}

func TestDroppedLinesAreKeptAndShownAgain(t *testing.T) {
	s := newLayoutStore(t)
	item, _ := s.Create(NewTask{Area: "work", Title: "消えた行を残す", Status: Doing})
	report := "2026-11-24にいただいたご依頼を受け、調べました。"
	writeBody(t, s, item.ID, roundBody(report, "**残っていること**", "", "- [x] 調べる", "- [ ] 直す", "- [ ] 反映する", "", "**まだ確かめていないこと**", "", "- 本番で動くかは、分かりません。"))
	before, _ := s.Get(item.ID)
	after := roundBody(report, "**残っていること**", "", "- [x] 反映する")
	if got := strings.Join(DroppedAdvice(before.Body, after), "\n"); !strings.Contains(got, "- [ ] 直す") || strings.Contains(got, "調べる") || strings.Contains(got, "反映する") || !strings.Contains(got, "本番で動くか") {
		t.Errorf("advice = %s", got)
	}
	writeBody(t, s, item.ID, after)
	s.SetStatus(item.ID, Review, "", "")
	got, _ := s.Get(item.ID)
	rounds, _ := s.Rounds(got)
	if d := rounds[0].Dropped; len(d) != 2 || d[0].Body != "- [x] 調べる\n- [ ] 直す" || d[0].By != "local-codex" || d[1].Key != uncheckedLabel {
		t.Fatalf("dropped = %+v", d)
	}
	turn := func() RoundTurn {
		before, _ := s.Get(item.ID)
		after, _, err := s.Claim(item.ID, Owner{"local-codex", "k"}, "", "")
		if err != nil {
			t.Fatal(err)
		}
		return s.RoundTurn(before, after)
	}
	if got := turn(); !got.Begins || strings.Join(got.Lost, "|") != "- [ ] 直す|- 本番で動くかは、分かりません。" {
		t.Errorf("the next round is told %+v", got)
	}
	// Put back, an item is not lost any more.
	writeBody(t, s, item.ID, roundBody(report, "**残っていること**", "", "- [ ] 直す"))
	s.SetStatus(item.ID, Review, "", "")
	if got := turn(); strings.Contains(strings.Join(got.Lost, "|"), "直す") {
		t.Errorf("an item in the body is told as lost: %+v", got)
	}
	if lines, _ := s.HistoryLines(got, 0); !strings.Contains(strings.Join(lines, "\n"), "次の2行が消えました。\n- [x] 調べる\n- [ ] 直す") {
		t.Errorf("history = %q", lines)
	}
}

func TestLostLinesOfABodyEditedInPlace(t *testing.T) {
	s := newLayoutStore(t)
	item, _ := s.Create(NewTask{Area: "work", Title: "直接編集する", Status: Doing})
	edit := func(body string) {
		t.Helper()
		now, _ := s.Get(item.ID)
		path := filepath.Join(s.Root(), now.Dir, TaskFile)
		data, _ := os.ReadFile(path)
		doc, _ := ParseDoc(string(data))
		doc.Body = body
		os.WriteFile(path, []byte(doc.String()), 0o644)
		s.Refresh(item.ID)
	}
	edit(roundBody("2026-11-24のことです。", "- [ ] 直す", "- [ ] 調べる"))
	s.SetStatus(item.ID, Review, "", "")
	s.SetStatus(item.ID, Doing, "", "")
	if _, _, err := s.CheckItem(item.ID, "調べる", ""); err != nil {
		t.Fatal(err)
	}
	edit(roundBody("2026-11-25のことです。"))
	s.SetStatus(item.ID, Review, "", "")
	before, _ := s.Get(item.ID)
	after, _, _ := s.SetStatus(item.ID, Doing, "", "")
	if got := s.RoundTurn(before, after); strings.Join(got.Lost, "|") != "- [ ] 直す" {
		t.Errorf("lost = %q", got.Lost)
	}
}

func TestRoundTurnAdvisesOnABodyThatDidNotKeepUp(t *testing.T) {
	s := newLayoutStore(t)
	item, _ := s.Create(NewTask{Area: "work", Title: "本文を忘れる", Status: Doing, Body: roundBody("2026-11-24のことです。")})
	s.SetStatus(item.ID, Review, "", "")
	s.SetStatus(item.ID, Doing, "", "")
	s.Log(item.ID, Event{Type: EventNote, Text: "調べました。"})
	before, _ := s.Get(item.ID)
	after, _, err := s.FinishRound(item.ID, Review, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if got := s.RoundTurn(before, after); got.Begins || len(got.Advice) != 1 || !strings.Contains(got.Advice[0], "本文は前の回のまま") {
		t.Errorf("turn = %+v", got)
	}
}

func TestCheckItem(t *testing.T) {
	s := newLayoutStore(t)
	item, _ := s.Create(NewTask{Area: "work", Title: "印を付ける", Status: Doing})
	body := roundBody("", "- [ ] 調べる", "- [ ] 調べた結果を書く（お返事のあとです）", "- [ ] 直す", "  - [ ] 直したものを見る", "", "```", "- [ ] 例です", "```")
	writeBody(t, s, item.ID, body)
	for _, c := range []struct{ prefix, want string }{{"調べ", "2件"}, {"例", "ありません"}, {"反映", "- 直す"}, {" ", "先頭の文字"}} {
		if _, _, err := s.CheckItem(item.ID, c.prefix, ""); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%q: %v", c.prefix, err)
		}
	}
	for _, c := range []struct{ prefix, want string }{{"調べる", "調べる"}, {"調べた", "調べた結果を書く（お返事のあとです）"}, {"直した", "直したものを見る"}, {"直す", "直す"}} {
		if _, marked, err := s.CheckItem(item.ID, c.prefix, "local-codex"); err != nil || marked != c.want {
			t.Errorf("%q marked %q: %v", c.prefix, marked, err)
		}
	}
	got, _ := s.Get(item.ID)
	want := strings.Replace(strings.ReplaceAll(body, "[ ]", "[x]"), "[x] 例", "[ ] 例", 1)
	if got.Body != want {
		t.Errorf("body =\n%s\nwant\n%s", got.Body, want)
	}
	if _, _, err := s.CheckItem(item.ID, "調べる", ""); err == nil || !strings.Contains(err.Error(), "印の付いていない項目がありません") {
		t.Errorf("an item marked already: %v", err)
	}
}

func TestBodyWarnings(t *testing.T) {
	many := func(n int, format string) string {
		var lines []string
		for i := range n {
			lines = append(lines, fmt.Sprintf(format, i))
		}
		return strings.Join(lines, "\n")
	}
	open := "## いまの状況\n\n**残っていること**\n\n"
	for _, c := range []struct{ body, want string }{
		{"## 今回したこと\n\n" + strings.Repeat("あ", MaxReportRunes), ""},
		{"## 今回したこと\n\n" + strings.Repeat("あ", MaxReportRunes+1), "「今回したこと」が601字"},
		{"## 今回したこと\n\n" + many(MaxReportItems+1, "- %d件目"), "箇条書き6件"},
		{open + many(MaxCheckItems, "- [x] %d件目を直す"), ""},
		{open + many(MaxCheckItems+1, "- [x] %d件目を直す"), "11項目"},
		{open + "- [x] 直しました（12月1日）。", "報告の文"},
		{open + "- [x] 直す（案は決まりました）", ""},
		{"## 次にすること\n\nお願いはありません。\n\n- [ ] 直す", "「直す」が、「いまの状況」の「残っていること」の外"},
		{"## いまの状況\n\n- [ ] 直す", "「残っていること」の外"},
		{"## いまの状況\n\n**済んでいること**\n\n- [x] 直す", "「残っていること」の外"},
		{open + "- [ ] 直す\n\n**まだ確かめていないこと**\n\n- 動き\n\n```\n- [ ] 例\n```", ""},
		{"## 次にすること\n\n1. 進めます。\n2. やめます。\n\n続きです。\n\n1. 調べます。", "番号付きの一覧が2つ"},
		{"## ひとことで\n\nお返事をいただく段階です。", "「ひとことで」に「お返事」"},
		{"## いまの資料\n\n" + many(MaxMaterials+1, "- [資料%d](artifacts/a.md)"), "10個を超えています"},
	} {
		got := fmt.Sprint(bodyWarnings(c.body))
		if c.want == "" && got != "[]" || !strings.Contains(got, c.want) {
			t.Errorf("%.40s: %s, want %q", c.body, got, c.want)
		}
	}
}
