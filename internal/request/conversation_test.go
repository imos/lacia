package request

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/imos/lacia-system/internal/agentcli"
)

func chatQueue(t *testing.T) *Queue {
	t.Helper()
	q, err := Open(testDir(t, t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	clock := time.Date(2026, 11, 29, 0, 0, 0, 0, time.UTC)
	q.now = func() time.Time { clock = clock.Add(time.Second); return clock }
	return q
}

// turn answers the next request of the main lane and returns its prompt.
func turn(t *testing.T, q *Queue, reply string, fail error) (prompt string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	q.Finished = func(Request) { cancel() }
	q.Work(ctx, false, func(_ context.Context, text string) (string, string, error) {
		prompt = text
		return reply, "turn", fail
	}, nil)
	return prompt
}

func say(t *testing.T, q *Queue, text string) Request {
	t.Helper()
	r, _, err := q.AddMerging(Request{Source: "Webのチャット", ReplyTo: Chat, Text: text})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// What was asked earlier, the work handed on, and its result are all in the
// same chat, with other talk in between.
func TestChatKeepsTheThread(t *testing.T) {
	q := chatQueue(t)
	asked := say(t, q, "この案内を短く直して。")
	first := turn(t, q, "[lacia-start]\n案内を短く直します。", nil)
	if !strings.Contains(first, "チャットの依頼ID: "+asked.ID) || !strings.Contains(first, "サーバーはタスクを作っていません") || strings.Contains(first, "直前のやり取り") {
		t.Errorf("the first prompt = %q", first)
	}
	say(t, q, "ところで、きょうは寒いね。")
	second := turn(t, q, "寒いですね。", nil)
	for _, part := range []string{"直前のやり取り", "オーナーさん: この案内を短く直して。", "レイシア: 案内を短く直します。"} {
		if !strings.Contains(second, part) {
			t.Errorf("the second prompt lacks %q: %q", part, second)
		}
	}
	if strings.Count(second, "きょうは寒いね。") != 1 || !strings.HasSuffix(second, "\nところで、きょうは寒いね。\n") {
		t.Errorf("the words themselves are repeated or misplaced: %q", second)
	}
	q.Add(Request{ID: "child-answer", Kind: System, Source: "Codex", ParentID: asked.ID, ReplyTo: Chat, Text: "サブエージェントの終了通知です。"})
	if third := turn(t, q, "[lacia-result]\n案内を短くしました。", nil); !strings.Contains(third, "きょうは寒いね。") {
		t.Errorf("the notice does not carry the thread: %q", third)
	}
	var got []string
	for _, u := range q.Utterances(Chat, time.Time{}, 0) {
		got = append(got, u.Text)
	}
	want := "この案内を短く直して。|案内を短く直します。|ところで、きょうは寒いね。|寒いですね。|案内を短くしました。"
	if strings.Join(got, "|") != want {
		t.Errorf("the chat = %q", got)
	}
}

func TestChatMergesBurst(t *testing.T) {
	q := chatQueue(t)
	q.Add(Request{Text: "ほかの会話からの依頼です。", Sender: "local-codex"})
	withTask, _, _ := q.AddMerging(Request{ReplyTo: Chat, TaskID: "T1001", Text: "タスクの話です。"})
	first := say(t, q, "一つめです。")
	second := say(t, q, "二つめです。")
	if second.ID != first.ID || withTask.ID == first.ID || len(second.Merged) != 1 || !strings.Contains(second.Text, "二つめです。") {
		t.Errorf("burst = %+v", second)
	}
	again, created, _ := q.AddMerging(Request{ID: second.Merged[0], ReplyTo: Chat, Text: "二つめです。"})
	if created || again.ID != first.ID || strings.Count(again.Text, "二つめです。") != 1 {
		t.Errorf("a repeated message was taken twice: %+v", again)
	}
	// Talk in the chat does not wait longer than other requests do.
	if prompt := turn(t, q, "はい。", nil); !strings.Contains(prompt, "ほかの会話からの依頼") {
		t.Errorf("the order changed: %q", prompt)
	}
	turn(t, q, "はい。", nil)
	if prompt := turn(t, q, "はい。", nil); !strings.Contains(prompt, "続けて届いた2件") || strings.Contains(prompt, "ほかの会話からの依頼") {
		t.Errorf("the merged prompt = %q", prompt)
	}
}

func TestChatShowsOnlyWhatIsForTheOwner(t *testing.T) {
	q := chatQueue(t)
	q.Add(Request{Text: "ほかの会話からの依頼です。", Sender: "local-codex"})
	turn(t, q, "ほかの会話への返事です。", nil)
	q.Add(Request{Kind: System, ReplyTo: Chat, Source: "予約「朝」", Text: "予定を伝えてください。"})
	turn(t, q, "報告はありません。", nil)
	q.Add(Request{Kind: System, ReplyTo: Chat, Source: "予約「昼」", Text: "予定を伝えてください。"})
	turn(t, q, "", errors.New("失敗しました"))
	if said := q.Utterances(Chat, time.Time{}, 0); len(said) != 0 {
		t.Errorf("the chat = %+v", said)
	}
	q.Add(Request{Kind: System, ReplyTo: Chat, Source: "予約「夕」", Text: "予定を伝えてください。"})
	turn(t, q, "きょうの予定は2件です。", nil)
	say(t, q, "失敗する依頼です。")
	turn(t, q, "", errors.New("失敗しました"))
	said := q.Utterances(Chat, time.Time{}, 0)
	if len(said) != 3 || !said[0].Lacia || said[0].Text != "きょうの予定は2件です。" || !strings.HasPrefix(said[2].Text, "申し訳ありません") {
		t.Errorf("the chat = %+v", said)
	}
}

func TestChatContextIsBounded(t *testing.T) {
	q := chatQueue(t)
	for i := range 8 {
		say(t, q, fmt.Sprintf("発言%d %s", i, strings.Repeat("長", 2000)))
		turn(t, q, fmt.Sprintf("返事%d", i), nil)
	}
	say(t, q, "いまの発言です。")
	prompt := turn(t, q, "はい。", nil)
	context, _, _ := strings.Cut(prompt, "\nいまの発言です。")
	_, context, _ = strings.Cut(context, "このチャットの直前のやり取り")
	if n := len([]rune(context)); n > contextRunes+300 || !strings.Contains(context, "返事7") || strings.Contains(context, "返事0") || !strings.Contains(context, "lacia chat --before ") {
		t.Errorf("context of %d runes: %q", n, context)
	}
	// Nothing of the chat goes with a request from elsewhere.
	q.Add(Request{Text: "コマンドからの依頼です。"})
	if prompt := turn(t, q, "はい。", nil); strings.Contains(prompt, "返事7") {
		t.Errorf("another request carries the chat: %q", prompt)
	}
}

func TestChatNeedsNoDelivery(t *testing.T) {
	q := chatQueue(t)
	r := say(t, q, "話しかけます。")
	turn(t, q, "はい。", nil)
	r, _ = q.Get(r.ID)
	if r.DeliveryLabel() != "" || len(q.Undelivered(time.Time{})) != 0 {
		t.Errorf("the chat waits for a delivery: %q", r.DeliveryLabel())
	}
	calls := 0
	q.Finished = func(Request) { calls++ }
	remote := Request{ID: "sched-remote-1", ReplyTo: Chat, Status: Done, Reply: "終わりました。", Finished: q.now()}
	for range 3 {
		if err := q.RecordExternal(remote); err != nil {
			t.Fatal(err)
		}
	}
	if calls != 1 {
		t.Errorf("Finished was called %d times", calls)
	}
}

func TestChatTaskRequestResumes(t *testing.T) {
	q := chatQueue(t)
	old, _, _ := q.Add(Request{Source: "Web", TaskID: "T1001", ReplyTo: Chat, Text: "続けてください。"})
	turn(t, q, "", ErrUncertain)
	next, created, err := q.Resume(old.ID, "", "Web", "")
	if err != nil || !created || next.ReplyTo != Chat {
		t.Errorf("resume = %+v %v %v", next, created, err)
	}
}

// A request whose conversation decides whether to post reaches the channel
// only below the mark, and reaches it with nothing when the mark is missing.
func TestChosenReplyPostsOnlyBelowTheMark(t *testing.T) {
	for reply, want := range map[string]string{
		"経緯が足りないので、投稿しません。だれに宛てたPDFですか。":            "",
		"[discord-reply]\nしおりをお送りします。":              "しおりをお送りします。",
		"投稿しました。\n[discord-reply]\n\nしおりをお送りします。\n": "しおりをお送りします。",
		"投稿しません。 [discord-reply] は使いませんでした。":        "",
		"[discord-reply]": "",
		"控えです。\n[discord-reply]\n[discord-silent]": "",
		"[discord-reply] しおりです。":                   "",
	} {
		r := Request{Kind: User, Status: Done, ReplyTo: "discord:300", DiscordChosenReply: true, Reply: reply}
		if got := r.Posted(); got != want {
			t.Errorf("Posted(%q) = %q, want %q", reply, got, want)
		}
	}
	failed := Request{Kind: User, Status: Failed, ReplyTo: "discord:300", DiscordChosenReply: true, Reply: "[discord-reply]\n途中です。"}
	if got := failed.Posted(); got != "" {
		t.Errorf("a failed request posted %q where nobody asked", got)
	}
	// A review still answers only with the mark on its first line.
	review := Request{Kind: User, Status: Done, DiscordReviewReply: true, Reply: "考えたこと\n[discord-reply]\nお答えします。"}
	if got := review.Posted(); got != "" {
		t.Errorf("a review posted %q from below its first line", got)
	}
	// The same message without the choice is posted whole, as before.
	plain := Request{Kind: User, Status: Done, ReplyTo: "discord:1", Reply: "控えです。\n[discord-reply]\nしおりです。"}
	if got := plain.Posted(); got != plain.Reply {
		t.Errorf("a reply that is always posted lost a part: %q", got)
	}

	prompt := Prompt(Request{ID: "inbox-m-1", ReplyTo: "discord:300", DiscordChosenReply: true, Text: "伝言です。"})
	for _, want := range []string{"[discord-reply] とだけ書いた行", "この行がなければ、何も投稿されません。", "投稿せずに、足りないことを返事で尋ねてください。", "の指示だと書かれていないときも、投稿せずに尋ねてください。"} {
		if !strings.Contains(prompt, want) {
			t.Errorf("the prompt lacks %q:\n%s", want, prompt)
		}
	}
	if strings.Contains(Prompt(Request{ID: "inbox-m-2", ReplyTo: "discord:1", Text: "伝言です。"}), replyMark) {
		t.Error("a reply that is always posted was told about the mark")
	}
}

// What the conversation says first appears in the chat while the request
// runs, stays after the reply, and is not repeated to the conversation.
func TestChatShowsTheOpeningEarly(t *testing.T) {
	q := chatQueue(t)
	asked := say(t, q, "T0001はどうなっていますか。")
	q.Add(Request{ID: "scheduled-1", Source: Scheduled, ReplyTo: Chat, Text: "決めた時刻になりました。"})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	finished := 0
	q.Finished = func(Request) {
		if finished++; finished == 2 {
			cancel()
		}
	}
	var during []Utterance
	q.Work(ctx, false, func(ctx context.Context, _ string) (string, string, error) {
		tell := agentcli.Interim(ctx)
		tell("T0001の本文を読みます。")
		tell("次に履歴を読みます。")
		if Current(ctx).ID == asked.ID {
			during = q.Utterances(Chat, time.Time{}, 0)
		}
		return "T0001は確認待ちです。", "turn", nil
	}, nil)
	if len(during) != 2 || during[1].Text != "T0001の本文を読みます。" || during[1].Stage != OpeningLabel || !during[1].Lacia {
		t.Fatalf("while running: %+v", during)
	}
	var got []string
	for _, u := range q.Utterances(Chat, time.Time{}, 0) {
		got = append(got, u.Text)
	}
	if want := "T0001はどうなっていますか。|T0001の本文を読みます。|T0001は確認待ちです。|T0001は確認待ちです。"; strings.Join(got, "|") != want {
		t.Errorf("the chat = %q", got)
	}
	if r, _ := q.Get("scheduled-1"); r.Opening != "" {
		t.Errorf("a scheduled request kept %q", r.Opening)
	}
	say(t, q, "ありがとう。")
	if next := turn(t, q, "どういたしまして。", nil); strings.Contains(next, "本文を読みます") || !strings.Contains(next, "T0001は確認待ちです。") {
		t.Errorf("the context = %q", next)
	}
}
