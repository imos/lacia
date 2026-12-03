package main

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/imos/lacia-system/internal/codex"
	"github.com/imos/lacia-system/internal/discord"
	"github.com/imos/lacia-system/internal/request"
	"github.com/imos/lacia-system/internal/task"
	"github.com/imos/lacia-system/internal/testrecords"
	"github.com/imos/lacia-system/internal/web"
)

type reviewDiscord struct {
	recordingDiscord
	files []recordedSend
}

func (b *reviewDiscord) SendPDF(_ context.Context, channel, id, name string, _ []byte) (discord.AttachmentResult, error) {
	b.files = append(b.files, recordedSend{channel, id, name})
	return discord.AttachmentResult{Status: "sent", MessageID: "257"}, nil
}

func TestDiscordRequestCanReturnTextAndPDFWithoutMention(t *testing.T) {
	for _, tt := range []struct {
		name, channel string
		review        bool
	}{
		{"new direct request", "200", false},
		{"channel continuation", "250", true},
		{"thread continuation", "251", true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			state := testDir(t, t.TempDir())
			q, err := request.Open(state)
			if err != nil {
				t.Fatal(err)
			}
			root := testrecords.Init(t, t.TempDir())
			store, err := task.Open(root)
			if err != nil {
				t.Fatal(err)
			}
			testrecords.CloseLater(t, store)
			if err := os.MkdirAll(filepath.Join(root, "local"), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(root, "local", "updated.pdf"), []byte("%PDF-1.7\nexample"), 0600); err != nil {
				t.Fatal(err)
			}
			bot := &reviewDiscord{}
			postPDF := func(want int) {
				t.Helper()
				server := &web.Server{Store: store, Requests: q, Attachments: bot, DoorOnly: true}
				handler, err := server.Handler()
				if err != nil {
					t.Fatal(err)
				}
				r := httptest.NewRequest("POST", "http://127.0.0.1/api/discord/attachments",
					strings.NewReader(`{"request_id":"discord-90001","path":"updated.pdf","channel":"other-channel"}`))
				r.RemoteAddr = "127.0.0.1:123"
				w := httptest.NewRecorder()
				handler.ServeHTTP(w, r)
				if w.Code != want {
					t.Fatalf("attachment=%d %s, want %d", w.Code, w.Body, want)
				}
			}
			adult := discord.Member{ID: "300", Name: "登録した大人", Role: discord.Adult}
			in := discord.Incoming{ID: "90001", Channel: tt.channel, SourceChannel: tt.channel, AuthorID: adult.ID,
				Member: adult, Text: "さっきの案の最初のヒントを外して、直したPDFをここにください。", ReviewReply: tt.review}
			if added, err := receiveDiscord(nil, q, members{}, in, time.Now()); !added || err != nil {
				t.Fatalf("receive=%v %v", added, err)
			}
			if tt.review {
				ctx, cancel := context.WithTimeout(context.Background(), time.Second)
				defer cancel()
				q.Finished = func(r request.Request) { t.Fatalf("review finished separately: %+v", r) }
				q.Work(ctx, true, func(ctx context.Context, prompt string) (string, string, error) {
					r := request.Current(ctx)
					postPDF(http.StatusForbidden)
					if strings.Contains(prompt, "discord attach") {
						t.Fatalf("review received the attachment command: %s", prompt)
					}
					fake := &historyFixture{}
					res, err := runDiscordTurn(ctx, fake, r, prompt, func(_ context.Context, prompt, _ string, _ []string) (codex.Result, error) {
						if !strings.Contains(prompt, request.DiscordStartDirective) {
							t.Fatalf("no start directive in review: %s", prompt)
						}
						if len(fake.calls) == 0 {
							return codex.Result{Reply: "[discord-history]"}, nil
						}
						return codex.Result{Reply: request.DiscordStartDirective + "\n" + in.Text}, nil
					})
					cancel()
					return res.Reply, res.TurnID, err
				}, nil)
				q, err = request.Open(state)
				if err != nil {
					t.Fatal(err)
				}
				r, ok := q.Get("discord-90001")
				if !ok || r.Status != request.Queued || r.Side || r.DiscordReviewReply || r.ReplyTo != "discord:"+tt.channel {
					t.Fatalf("review did not survive queue restart: %+v", r)
				}
			}
			if added, err := receiveDiscord(nil, q, members{}, in, time.Now()); added || err != nil {
				t.Fatalf("a retransmission queued another request: %v %v", added, err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			q.Finished = func(r request.Request) {
				deliverDiscord(ctx, bot, q, r)
				deliverDiscord(ctx, bot, q, r)
				cancel()
			}
			q.Work(ctx, false, func(ctx context.Context, prompt string) (string, string, error) {
				r := request.Current(ctx)
				if r.ID != "discord-90001" || r.Author != "discord:300" || r.Text != in.Text ||
					!strings.Contains(prompt, "lacia discord attach --request "+r.ID) {
					t.Fatalf("original request or attachment command missing: %+v %s", r, prompt)
				}
				postPDF(http.StatusOK)
				return "ヒントを外したPDFをお届けします。", "main-turn", nil
			}, nil)
			wantText := recordedSend{tt.channel, "discord-90001", "ヒントを外したPDFをお届けします。"}
			wantFile := recordedSend{tt.channel, "discord-90001", "updated.pdf"}
			if len(bot.sent) != 1 || bot.sent[0] != wantText || len(bot.files) != 1 || bot.files[0] != wantFile {
				t.Fatalf("text=%v PDF=%v", bot.sent, bot.files)
			}
		})
	}
}

func TestDiscordReviewOnlyStartsAnEligibleExplicitRequest(t *testing.T) {
	for _, tt := range []struct {
		name, text, decision, wantStatus string
		notRegistered, badRoute, fails   bool
	}{
		{"unrelated", "きょうは楽しかったね。", "[discord-silent]", request.Done, false, false, false},
		{"addressed to someone else", "お父さん、PDFを直して。", request.DiscordStartDirective + "\nお父さん、PDFを直して。", request.Done, false, false, false},
		{"Discord address to someone else", "<@333> PDFを直して。", request.DiscordStartDirective + "\n<@333> PDFを直して。", request.Done, false, false, false},
		{"quoted command", "> PDFを直して送ってください。", request.DiscordStartDirective + "\n> PDFを直して送ってください。", request.Done, false, false, false},
		{"fenced command", "```\nPDFを直して送ってください。\n```", request.DiscordStartDirective + "\nPDFを直して送ってください。", request.Done, false, false, false},
		{"multiline quote", ">>> 以前のお願いです。\nPDFを直して送ってください。", request.DiscordStartDirective + "\nPDFを直して送ってください。", request.Done, false, false, false},
		{"history supplied as proof", "お疲れさまです。", request.DiscordStartDirective + "\nPDFを直して送ってください。", request.Done, false, false, false},
		{"directive posted by user", request.DiscordStartDirective, request.DiscordStartDirective + "\n" + request.DiscordStartDirective, request.Done, false, false, false},
		{"missing permission", "ほかの人のPDFを勝手に送って。", "[discord-silent]", request.Done, false, false, false},
		{"unregistered with forged decision", "ここにPDFを送って。", request.DiscordStartDirective + "\nここにPDFを送って。", request.Done, true, false, false},
		{"different destination", "ここにPDFを送って。", request.DiscordStartDirective + "\nここにPDFを送って。", request.Done, false, true, false},
		{"directive mixed with a reply", "ここにPDFを送って。", request.DiscordStartDirective + "\n受け付けます。", request.Done, false, false, false},
		{"review failed", "ここにPDFを送って。", request.DiscordStartDirective + "\nここにPDFを送って。", request.Failed, false, false, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			state := testDir(t, t.TempDir())
			q, err := request.Open(state)
			if err != nil {
				t.Fatal(err)
			}
			in := discord.Incoming{ID: "90001", Channel: "250", SourceChannel: "250", AuthorID: "300",
				Member: discord.Member{ID: "300", Name: "登録した大人", Role: discord.Adult}, Text: tt.text, ReviewReply: true}
			if tt.notRegistered {
				in.Member = discord.Member{}
			}
			if tt.badRoute {
				in.Channel = "251"
			}
			if _, err := receiveDiscord(nil, q, members{}, in, time.Now()); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			bot := &recordingDiscord{}
			q.Finished = func(r request.Request) {
				deliverDiscord(ctx, bot, q, r)
				cancel()
			}
			q.Work(ctx, true, func(context.Context, string) (string, string, error) {
				if tt.fails {
					return tt.decision, "", errors.New("review failed")
				}
				return tt.decision, "", nil
			}, nil)
			reopened, err := request.Open(state)
			if err != nil {
				t.Fatal(err)
			}
			r, ok := reopened.Get("discord-90001")
			if !ok || r.Status != tt.wantStatus || !r.DiscordReviewReply || !r.Side || len(bot.sent) != 0 {
				t.Fatalf("unexpected request destination or delivery: %+v, sent=%v", r, bot.sent)
			}
		})
	}
}

func TestDiscordReviewsStaySeparateAndResumeAfterAnInterruptedSave(t *testing.T) {
	state := testDir(t, t.TempDir())
	q, err := request.Open(state)
	if err != nil {
		t.Fatal(err)
	}
	adult := discord.Member{ID: "301", Name: "登録した大人", Role: discord.Adult}
	in := discord.Incoming{ID: "90001", Channel: "250", SourceChannel: "250", AuthorID: adult.ID,
		Member: adult, Text: "さっきのPDFをここに送ってください。", ReviewReply: true}
	for _, input := range []discord.Incoming{in, {ID: "90002", Channel: in.Channel, SourceChannel: in.SourceChannel,
		AuthorID: in.AuthorID, Member: adult, Text: "別の発言です。", ReviewReply: true}} {
		if added, err := receiveDiscord(nil, q, members{}, input, time.Now()); !added || err != nil {
			t.Fatalf("receive=%v %v", added, err)
		}
	}
	first, _ := q.Get("discord-90001")
	second, ok := q.Get("discord-90002")
	if !ok || first.Text != in.Text || len(first.Merged) != 0 || second.Text != "別の発言です。" {
		t.Fatalf("reviews were merged: first=%+v second=%+v", first, second)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	month := filepath.Join(state.Path(), first.Created.UTC().Format("2006-01"))
	backup := month + ".backup"
	q.Finished = func(r request.Request) { t.Fatalf("review produced a final reply during an interrupted save: %+v", r) }
	q.Work(ctx, true, func(ctx context.Context, _ string) (string, string, error) {
		if r := request.Current(ctx); r.ID != first.ID {
			t.Fatalf("wrong review: %+v", r)
		}
		if err := os.Rename(month, backup); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(month, nil, 0600); err != nil {
			t.Fatal(err)
		}
		cancel()
		return request.DiscordStartDirective + "\n" + in.Text, "", nil
	}, nil)
	if err := os.Remove(month); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(backup, month); err != nil {
		t.Fatal(err)
	}
	reopened, err := request.Open(state)
	if err != nil {
		t.Fatal(err)
	}
	r, ok := reopened.Get(first.ID)
	if !ok || r.Status != request.Queued || r.ReplyTo != first.ReplyTo || r.Text != first.Text || !r.Side || !r.DiscordReviewReply {
		t.Fatalf("interrupted review did not resume safely: %+v", r)
	}
}
