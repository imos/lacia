package main

import (
	"context"
	"errors"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/imos/lacia-system/internal/testrecords"

	"github.com/imos/lacia-system/internal/discord"
	"github.com/imos/lacia-system/internal/request"
	"github.com/imos/lacia-system/internal/self"
	"github.com/imos/lacia-system/internal/task"
	"github.com/imos/lacia-system/internal/web"
)

// `lacia peer` and `lacia home`, the earlier name, do the same thing, and
// call the peer profile by the label of the settings.
func TestPeerCommand(t *testing.T) {
	open := func() (*task.Store, *request.Queue) {
		store, err := task.Open(testrecords.Init(t, t.TempDir()))
		if err != nil {
			t.Fatal(err)
		}
		testrecords.CloseLater(t, store)
		queue, err := request.Open(testDir(t, t.TempDir()))
		if err != nil {
			t.Fatal(err)
		}
		return store, queue
	}
	homeStore, homeQueue := open()
	home, err := (&web.Server{Store: homeStore, Requests: homeQueue, Inbox: &web.Inbox{}, Label: "家庭モード", PeerLabel: "仕事モード"}).Handler()
	if err != nil {
		t.Fatal(err)
	}
	homeServer := httptest.NewServer(home)
	defer homeServer.Close()
	workStore, sent := open()
	server := &web.Server{Store: workStore, Peer: &web.Peer{URL: homeServer.URL, Sent: sent}, Label: "仕事モード", PeerLabel: "家庭モード"}
	work, err := server.Handler()
	if err != nil {
		t.Fatal(err)
	}
	workServer := httptest.NewServer(work)
	defer workServer.Close()
	t.Setenv("LACIA_API", workServer.URL)

	if got := peerLabel(); got != "家庭モード" {
		t.Errorf("label of the peer = %q", got)
	}
	const id = "m-from-peer"
	if err := runPeer([]string{"tell", "--id", id, "引き継いだ件は、来週になります。"}); err != nil {
		t.Fatalf("lacia peer tell: %v", err)
	}
	if got, ok := homeQueue.Get("inbox-" + id); !ok || got.From != "仕事モードのレイシア" {
		t.Errorf("lacia peer tell arrived as %+v", got)
	}
	if err := runPeer([]string{"status", id}); err != nil {
		t.Errorf("lacia peer status: %v", err)
	}
	if err := runPeer(nil); err == nil || !strings.HasPrefix(err.Error(), "使い方:\n  lacia peer tell [--task ID]") {
		t.Errorf("usage = %v", err)
	}

	// A server that does not say leaves the general word.
	server.PeerLabel = ""
	if got := peerLabel(); got != self.DefaultPeerLabel {
		t.Errorf("label without settings = %q", got)
	}
}

// --channel and --file reach the chat side's server, which decides whether
// they can be delivered. What the command can tell beforehand, it refuses
// without sending anything.
func TestPeerTellWithAChannelAndAFile(t *testing.T) {
	store, err := task.Open(testrecords.Init(t, t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	testrecords.CloseLater(t, store)
	homeQueue, err := request.Open(testDir(t, t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	inbox := &web.Inbox{Destination: func(_ context.Context, channel string) (string, error) {
		if channel != "300" {
			return "", errors.New("Discordのチャンネル" + channel + "は、設定されたサーバーの中の、投稿できるチャンネルではありません")
		}
		return "#general", nil
	}}
	home, err := (&web.Server{Store: store, Requests: homeQueue, Inbox: inbox, Label: "家庭モード", PeerLabel: "仕事モード"}).Handler()
	if err != nil {
		t.Fatal(err)
	}
	homeServer := httptest.NewServer(home)
	defer homeServer.Close()
	workStore, err := task.Open(testrecords.Init(t, t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	testrecords.CloseLater(t, workStore)
	sent, err := request.Open(testDir(t, t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	work, err := (&web.Server{Store: workStore, Peer: &web.Peer{URL: homeServer.URL, Sent: sent}, Label: "仕事モード", PeerLabel: "家庭モード"}).Handler()
	if err != nil {
		t.Fatal(err)
	}
	workServer := httptest.NewServer(work)
	defer workServer.Close()
	t.Setenv("LACIA_API", workServer.URL)

	dir := t.TempDir()
	pdf, text, big := filepath.Join(dir, "shiori.pdf"), filepath.Join(dir, "memo.pdf"), filepath.Join(dir, "big.pdf")
	os.WriteFile(pdf, []byte("%PDF-1.7\nしおり"), 0o600)
	os.WriteFile(text, []byte("PDFではありません"), 0o600)
	os.WriteFile(big, append([]byte("%PDF-"), make([]byte, discord.MaxAttachmentBytes)...), 0o600)
	os.WriteFile(filepath.Join(dir, "しおり.pdf"), []byte("%PDF-1.7\n"), 0o600)
	// What the OS says of a missing file, which differs between them.
	_, missing := os.Stat(filepath.Join(dir, "missing.pdf"))
	missingFile := errors.Unwrap(missing).Error()
	for reason, args := range map[string][]string{
		"--discordと--channelは、どちらか一方だけ":   {"--discord", "--channel", "300", "お送りください。"},
		"--fileは、--discordか--channelと一緒に": {"--file", pdf, "お送りください。"},
		missingFile:              {"--channel", "300", "--file", filepath.Join(dir, "missing.pdf"), "お送りください。"},
		"8 MiB以下の通常のPDFファイル":     {"--channel", "300", "--file", big, "お送りください。"},
		"通常のPDFファイルです":           {"--channel", "300", "--file", dir, "お送りください。"},
		"PDFとして読めませんでした":         {"--channel", "300", "--file", text, "お送りください。"},
		"ファイル名の先頭は半角英数字、末尾は.pdf": {"--discord", "--file", filepath.Join(dir, "しおり.pdf"), "お送りください。"},
	} {
		if err := runPeer(append([]string{"tell"}, args...)); err == nil || !strings.Contains(err.Error(), reason) {
			t.Errorf("lacia peer tell %v = %v, want %q", args, err, reason)
		}
	}
	if len(sent.Recent(0, "", true)) != 0 {
		t.Errorf("a refused command sent something: %+v", sent.Recent(0, "", true))
	}

	if err := runPeer([]string{"tell", "--id", "m-with-file", "--channel", "300", "--file", pdf, "しおりを、Xさんへお送りください。"}); err != nil {
		t.Fatalf("lacia peer tell --channel --file: %v", err)
	}
	got, _ := homeQueue.Get("inbox-m-with-file")
	kept, _ := os.ReadFile(filepath.Join(store.Root(), "local", "peer", "m-with-file", "shiori.pdf"))
	if got.ReplyTo != "discord:300" || !got.DiscordChosenReply || !strings.Contains(got.Text, "Discordの#general（チャンネルのID 300）") || string(kept) != "%PDF-1.7\nしおり" {
		t.Errorf("arrived as %+v with %q", got, kept)
	}
	// The reason the chat side's server gives is what the command shows.
	err = runPeer([]string{"tell", "--id", "m-elsewhere", "--channel", "999", "お送りください。"})
	if err == nil || !strings.Contains(err.Error(), "家庭モードへ届けられませんでした。Discordのチャンネル999は、設定されたサーバーの中の、投稿できるチャンネルではありません") {
		t.Errorf("refusal shown as %v", err)
	}
}
