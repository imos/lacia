package web

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/imos/lacia-system/internal/testrecords"

	"github.com/imos/lacia-system/internal/daylog"
	"github.com/imos/lacia-system/internal/discord"
	"github.com/imos/lacia-system/internal/request"
	"github.com/imos/lacia-system/internal/task"
)

func TestTalkingToTheHomeMode(t *testing.T) {
	open := func(areas string) *task.Store {
		root := t.TempDir()
		os.MkdirAll(filepath.Join(root, ".lacia"), 0o755)
		os.WriteFile(filepath.Join(root, task.ConfigFile), []byte(`{"areas":[`+areas+`]}`), 0o644)
		store, err := task.Open(testrecords.Init(t, root))
		if err != nil {
			t.Fatal(err)
		}
		testrecords.CloseLater(t, store)
		return store
	}
	queue := func() *request.Queue {
		q, err := request.Open(testDir(t, t.TempDir()))
		if err != nil {
			t.Fatal(err)
		}
		return q
	}
	homeQueue, workQueue, sent := queue(), queue(), queue()
	home, err := (&Server{Store: open(`"family"`), Requests: homeQueue, DoorOnly: true, Inbox: &Inbox{Discord: "discord:1"}, Label: "家庭モード", PeerLabel: "仕事モード", People: "ご家族"}).Handler()
	if err != nil {
		t.Fatal(err)
	}
	homeServer := httptest.NewServer(home)
	workStore := open(`"work","family"`)
	work, err := (&Server{Store: workStore, Requests: workQueue, Site: "https://lacia.example.test", Peer: &Peer{URL: homeServer.URL, Sent: sent}, Label: "仕事モード", PeerLabel: "家庭モード", People: "ご家族"}).Handler()
	if err != nil {
		t.Fatal(err)
	}
	call := func(h http.Handler, method, target, body, remote, host, contentType string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, target, strings.NewReader(body))
		req.RemoteAddr, req.Host = remote, host
		req.Header.Set("Content-Type", contentType)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	const pod, self, form, js = "10.1.2.3:40000", "127.0.0.1:40000", "application/x-www-form-urlencoded", "application/json"

	// From another Pod, the chat side's server opens its door and nothing else.
	for _, target := range []string{"/", "/tasks", "/api/tasks", "/requests"} {
		if rec := call(home, "GET", target, "", pod, "chat.internal", ""); rec.Code != http.StatusForbidden {
			t.Errorf("GET %s on the chat side's server from another Pod = %d", target, rec.Code)
		}
	}
	if rec := call(home, "GET", "/api/tasks", "", self, "127.0.0.1:8081", ""); rec.Code != http.StatusOK {
		t.Errorf("the chat side's server from its own Pod = %d", rec.Code)
	}
	if rec := call(home, "GET", "/api/inbox/m-unknown", "", pod, "chat.internal", ""); rec.Code != http.StatusNotFound {
		t.Errorf("unknown message = %d", rec.Code)
	}

	// What the user types on a page arrives as the user's own words.
	const original = "しおりの集合時刻を、9時に直してください。"
	target, err := workStore.Create(task.NewTask{Area: "work", Title: "しおりの修正"})
	if err != nil {
		t.Fatal(err)
	}
	typed := url.Values{"text": {original}, "discord": {"1"}, "task": {target.ID}}.Encode()
	if rec := call(work, "POST", "/peer/messages", typed, self, "127.0.0.1:8080", form); rec.Code != http.StatusForbidden {
		t.Errorf("speaking as the user from inside the Pod = %d", rec.Code)
	}
	if rec := call(work, "POST", "/peer/messages", typed, pod, "lacia.example.test", form); rec.Code != http.StatusSeeOther || !strings.HasPrefix(rec.Header().Get("Location"), "/tasks/"+target.ID+"?") {
		t.Fatalf("tell from the page = %d %s", rec.Code, rec.Body.String())
	}
	told := sent.Recent(0, "", true)
	if len(told) != 1 || told[0].Status != request.Queued || told[0].Source != "Webから家庭モードへ（返事はDiscordにも）" {
		t.Fatalf("record on the task side = %+v", told)
	}
	got, ok := homeQueue.Get(inboxPrefix + told[0].ID)
	if !ok || got.Kind != request.User || got.From != "" || got.Source != "Web" || got.ReplyTo != "discord:1" ||
		!strings.HasPrefix(got.Text, "オーナーさんがWebで入力した文です。") || !strings.HasSuffix(got.Text, "\n\n"+original) {
		t.Errorf("request on the chat side = %+v", got)
	}
	if len(homeQueue.Recent(0, "", true)) != 1 || len(open(`"family"`).List()) != 0 {
		t.Errorf("the chat side must not get a task")
	}

	// The reply is read from the chat side's server when asked for, and is also
	// pushed back when the chat side finishes.
	homeQueue.Resolve(got.ID, request.Done, "直しました。", "", false)
	if rec := call(work, "GET", "/api/peer/messages/"+told[0].ID, "", self, "127.0.0.1:8080", ""); !strings.Contains(rec.Body.String(), "直しました。") {
		t.Errorf("reply read through = %s", rec.Body.String())
	}

	page := call(work, "GET", "/tasks/"+target.ID, "", pod, "lacia.example.test", "")
	if page.Code != http.StatusOK || !strings.Contains(page.Body.String(), "直しました。") || strings.Contains(page.Body.String(), `href="/peer"`) {
		t.Fatalf("task page = %d %s", page.Code, page.Body.String())
	}

	// The task side's Lacia cannot speak as the user.
	rec := call(work, "POST", "/api/peer/messages", `{"id":"m-fromwork1","kind":"user","text":"引き継いだ件は、来週になります。"}`, self, "127.0.0.1:8080", js)
	if rec.Code != http.StatusOK {
		t.Fatalf("tell from the command = %d %s", rec.Code, rec.Body.String())
	}
	notice, _ := homeQueue.Get(inboxPrefix + "m-fromwork1")
	if notice.From != "仕事モードのレイシア" || notice.ReplyTo != "" || !strings.Contains(notice.Text, "本人の言葉ではありません") {
		t.Errorf("notice on the chat side = %+v", notice)
	}
	// With the labels of the settings, the wording is what it was when the
	// labels were written in the code.
	const marked = "仕事モードのレイシアが書いた伝言です。オーナーさん本人の言葉ではありません。" +
		"あなたの返事は、伝言の記録に保存されます。Discordには投稿されません。\n\n引き継いだ件は、来週になります。"
	if notice.Text != marked || notice.Source != "仕事モード" {
		t.Errorf("message wording changed: %q\n%s", notice.Source, notice.Text)
	}
	if r, _ := sent.Get("m-fromwork1"); r.Source != "仕事モードから家庭モードへ" || r.From != "仕事モードのレイシア" {
		t.Errorf("record of the message = %+v", r)
	}
	if rec := call(work, "GET", "/api/peer", "", self, "127.0.0.1:8080", ""); !strings.Contains(rec.Body.String(), `"peer":"家庭モード"`) || !strings.Contains(rec.Body.String(), `"label":"仕事モード"`) {
		t.Errorf("labels for the command = %s", rec.Body.String())
	}
	workServer := httptest.NewServer(work)
	defer workServer.Close()
	notice, _ = homeQueue.Resolve(notice.ID, request.Done, "承知しました。", "", false)
	ReplyToPeer(context.Background(), nil, workServer.URL, homeQueue, notice)
	if r, _ := sent.Get("m-fromwork1"); r.Status != request.Done || r.Reply != "承知しました。" {
		t.Errorf("pushed reply = %+v", r)
	}

	// Closing a handed-over task is told to the chat side at once.
	if rec := call(work, "POST", "/api/handoffs", `{"id":"h-12345678","title":"宿の支払いを済ませる","from":"Xさん","text":"残金の支払いが要ります。"}`, pod, "tasks.internal", js); rec.Code != http.StatusCreated {
		t.Fatalf("handoff = %d %s", rec.Code, rec.Body.String())
	}
	handed := workQueue.Recent(1, "", false)[0].TaskID
	if rec := call(work, "POST", "/api/tasks/"+handed, `{"status":"done","actor":"Web"}`, self, "127.0.0.1:8080", js); rec.Code != http.StatusOK {
		t.Fatalf("close = %d %s", rec.Code, rec.Body.String())
	}
	closed, ok := homeQueue.Get(inboxPrefix + "st-h-12345678-done")
	if !ok || closed.Kind != request.System || closed.ReplyTo != "discord:1" || !strings.Contains(closed.Text, "宿の支払いを済ませる") || !strings.Contains(closed.Text, "完了") {
		t.Errorf("status notice = %+v %v", closed, ok)
	}

	// With the chat side's server down, the sender is told at once, and the record
	// says that it did not arrive.
	homeServer.Close()
	rec = call(work, "POST", "/api/peer/messages", `{"id":"m-whiledown","text":"届かない伝言です。"}`, self, "127.0.0.1:8080", js)
	if r, _ := sent.Get("m-whiledown"); rec.Code != http.StatusBadGateway || r.Status != request.Failed || !strings.HasPrefix(r.Error, "家庭モードへ届けられませんでした。") {
		t.Errorf("while down: %d %+v", rec.Code, r)
	}
	for path, want := range map[string]int{"/peer": http.StatusNotFound, "/requests": http.StatusMethodNotAllowed, "/requests/old-id": http.StatusNotFound} {
		if got := call(work, "GET", path, "", pod, "lacia.example.test", ""); got.Code != want {
			t.Errorf("GET %s = %d, want %d", path, got.Code, want)
		}
	}
	homePage := call(work, "GET", "/", "", pod, "lacia.example.test", "").Body.String()
	if strings.Contains(homePage, `href="/requests`) || strings.Contains(homePage, `href="/peer"`) {
		t.Error("the home page links to a removed page")
	}
	taskPage := call(work, "GET", "/tasks/"+handed, "", pod, "lacia.example.test", "").Body.String()
	for _, want := range []string{
		"<h2>家庭モードのレイシアへ伝える</h2>", `placeholder="このタスクについて、家庭モードのレイシアへ伝えることを書いてください"`,
		"<button>家庭モードへ伝える</button>", "入力した文は、仕事モードの会話を通さず、そのまま家庭モードのレイシアへ届けます。",
	} {
		if !strings.Contains(taskPage, want) {
			t.Errorf("the task page lacks %q", want)
		}
	}
	if log := string(mustRead(t, filepath.Join(workStore.Root(), mustGet(t, workStore, handed).Dir, task.HistoryFile))); !strings.Contains(log, "家庭モードへ、「完了」になったことを知らせました。") {
		t.Errorf("log of the handed-over task:\n%s", log)
	}
}

// Without labels in the settings, the texts use general words and carry
// nobody's names for the profiles.
func TestProfilesWithoutLabels(t *testing.T) {
	s := &Server{}
	if s.label() != "通常モード" || s.peerLabel() != "もう一方のモード" {
		t.Errorf("defaults = %q, %q", s.label(), s.peerLabel())
	}
}

func mustRead(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func mustGet(t *testing.T, store *task.Store, id string) task.Task {
	t.Helper()
	got, err := store.Get(id)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// A message may name a Discord channel and carry a PDF. The chat side's
// server checks both before it makes a request, keeps the file where
// `lacia discord attach` reads, and leaves the posting to the conversation.
func TestInboxTakesAChannelAndAFile(t *testing.T) {
	open := func() *task.Store {
		store, err := task.Open(testrecords.Init(t, t.TempDir()))
		if err != nil {
			t.Fatal(err)
		}
		testrecords.CloseLater(t, store)
		return store
	}
	queue := func() *request.Queue {
		q, err := request.Open(testDir(t, t.TempDir()))
		if err != nil {
			t.Fatal(err)
		}
		return q
	}
	homeStore, homeQueue, sent := open(), queue(), queue()
	var told []string
	inbox := &Inbox{Discord: "discord:1",
		Destination: func(_ context.Context, channel string) (string, error) {
			if channel != "300" {
				return "", errors.New("Discordのチャンネル" + channel + "は、設定されたサーバーの中の、投稿できるチャンネルではありません")
			}
			return "#general", nil
		},
		Told: func(_ context.Context, channel string, e daylog.Entry) {
			files := ""
			for _, f := range e.Files {
				files += " " + f.Name
			}
			told = append(told, channel+" "+e.Key+" "+e.Who+": "+e.Text+files+" "+e.Remark)
		}}
	sender := &attachmentRecorder{}
	homeHandler, err := (&Server{Store: homeStore, Requests: homeQueue, DoorOnly: true, Inbox: inbox, Attachments: sender, Label: "家庭モード", PeerLabel: "仕事モード", People: "ご家族"}).Handler()
	if err != nil {
		t.Fatal(err)
	}
	home := httptest.NewServer(homeHandler)
	defer home.Close()
	work, err := (&Server{Store: open(), Peer: &Peer{URL: home.URL, Sent: sent}, Label: "仕事モード", PeerLabel: "家庭モード"}).Handler()
	if err != nil {
		t.Fatal(err)
	}
	post := func(h http.Handler, target string, m message) *httptest.ResponseRecorder {
		body, _ := json.Marshal(m)
		req := httptest.NewRequest("POST", target, bytes.NewReader(body))
		req.RemoteAddr = "127.0.0.1:40000"
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	// Larger than the limit a message without a file had.
	pdf := append([]byte("%PDF-1.7\n"), bytes.Repeat([]byte("しおり"), 200_000)...)
	kept := func(id, name string) []byte {
		data, _ := os.ReadFile(filepath.Join(homeStore.Root(), "local", "peer", id, name))
		return data
	}

	// What cannot be delivered makes no request and keeps no file, and the
	// sender is told why.
	for reason, m := range map[string]message{
		"投稿できるチャンネルではありません":       {ID: "m-refused1", Kind: FromLacia, Text: "お送りください。", Channel: "999", File: &messageFile{"a.pdf", pdf}},
		"どちらか一方で指定してください":         {ID: "m-refused2", Kind: FromLacia, Text: "お送りください。", Channel: "300", Discord: true},
		"返事をDiscordに投稿できる伝言だけです":  {ID: "m-refused3", Kind: FromLacia, Text: "お送りください。", File: &messageFile{"a.pdf", pdf}},
		"PDFとして読めませんでした":          {ID: "m-refused4", Kind: FromLacia, Text: "お送りください。", Channel: "300", File: &messageFile{"a.pdf", []byte("not a PDF")}},
		"サイズが8 MiB以下かを確かめてください":   {ID: "m-refused5", Kind: FromLacia, Text: "お送りください。", Channel: "300", File: &messageFile{"a.pdf", append([]byte("%PDF-"), make([]byte, discord.MaxAttachmentBytes)...)}},
		"ファイル名の先頭は半角英数字、末尾は.pdfに": {ID: "m-refused6", Kind: FromLacia, Text: "お送りください。", Discord: true, File: &messageFile{"../a.pdf", pdf}},
	} {
		rec := post(homeHandler, "/api/inbox", m)
		if _, queued := homeQueue.Get(inboxPrefix + m.ID); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), reason) || queued {
			t.Errorf("%s: %d %s (queued %v)", reason, rec.Code, rec.Body.String(), queued)
		}
		if _, err := os.Stat(filepath.Join(homeStore.Root(), "local", "peer", m.ID)); err == nil {
			t.Errorf("%s: a file of a refused message was kept", reason)
		}
	}
	if len(told) != 0 {
		t.Errorf("refused messages reached the log: %v", told)
	}

	// Through the task side's server, as `lacia peer tell --channel --file` sends it.
	rec := post(work, "/api/peer/messages", message{ID: "m-shiori01", Kind: FromUser, Text: "しおりのPDFを、Xさんへお送りください。", Channel: "300", File: &messageFile{"shiori.pdf", pdf}})
	if rec.Code != http.StatusOK {
		t.Fatalf("tell with a channel and a file = %d %s", rec.Code, rec.Body.String())
	}
	if r, _ := sent.Get("m-shiori01"); r.Source != "仕事モードから家庭モードへ（Discordのチャンネル300へ投稿するかは、家庭モードのレイシアが決めます）（shiori.pdfを添付）" || strings.Contains(r.Text, "%PDF") {
		t.Errorf("record on the task side = %+v", r)
	}
	got, _ := homeQueue.Get(inboxPrefix + "m-shiori01")
	const note = "仕事モードのレイシアが書いた伝言です。オーナーさん本人の言葉ではありません。" +
		"あなたの返事は、伝言の記録に保存されます。Discordの#general（チャンネルのID 300）へは、あなたが投稿すると決めた文だけが投稿されます。投稿する文は、ご家族が読む文として書いてください。\n" +
		"この伝言には、PDFが添えられています。記録の`local/peer/m-shiori01/shiori.pdf`に置きました。投稿に添えるときは、`lacia discord attach --request inbox-m-shiori01 --file peer/m-shiori01/shiori.pdf`を実行してください。返事と同じチャンネルへ添付されます。" +
		"\n\nしおりのPDFを、Xさんへお送りください。"
	if got.ReplyTo != "discord:300" || !got.DiscordChosenReply || got.From != "仕事モードのレイシア" || got.Text != note {
		t.Errorf("request on the chat side = %+v", got)
	}
	if !bytes.Equal(kept("m-shiori01", "shiori.pdf"), pdf) {
		t.Error("the PDF was not kept under local/peer/")
	}
	if want := "300 peer:m-shiori01 仕事モードのレイシアからの伝言: しおりのPDFを、Xさんへお送りください。 shiori.pdf この場所へ投稿するかどうかは、わたしが決めます。投稿した文は、別の項目に残ります。"; len(told) != 1 || told[0] != want {
		t.Errorf("log of the message = %q", told)
	}
	// The conversation attaches the file with the command it was told.
	attach := httptest.NewRequest("POST", "http://127.0.0.1/api/discord/attachments", strings.NewReader(`{"request_id":"inbox-m-shiori01","path":"peer/m-shiori01/shiori.pdf"}`))
	attach.RemoteAddr = "127.0.0.1:40000"
	attached := httptest.NewRecorder()
	homeHandler.ServeHTTP(attached, attach)
	if attached.Code != http.StatusOK || sender.channel != "300" || sender.name != "shiori.pdf" {
		t.Errorf("attach = %d %s to %q", attached.Code, attached.Body.String(), sender.channel)
	}
	// The task side always gets the whole reply, posted or not.
	workServer := httptest.NewServer(work)
	defer workServer.Close()
	const reply = "Xさんへお送りしました。\n[discord-reply]\nしおりをお送りします。"
	got, _ = homeQueue.Resolve(got.ID, request.Done, reply, "", false)
	ReplyToPeer(context.Background(), nil, workServer.URL, homeQueue, got)
	if r, _ := sent.Get("m-shiori01"); r.Reply != reply || got.Posted() != "しおりをお送りします。" {
		t.Errorf("reply on the task side = %q, posted %q", r.Reply, got.Posted())
	}

	// Sent again under the same ID, nothing is stored twice.
	if rec := post(homeHandler, "/api/inbox", message{ID: "m-shiori01", Kind: FromLacia, Text: "別の文です。", Channel: "300", File: &messageFile{"shiori.pdf", []byte("%PDF-other")}}); rec.Code != http.StatusOK || !bytes.Equal(kept("m-shiori01", "shiori.pdf"), pdf) || len(told) != 1 {
		t.Errorf("sent again = %d %s", rec.Code, rec.Body.String())
	}

	// --discord keeps posting the whole reply to the channel of the settings.
	if rec := post(homeHandler, "/api/inbox", message{ID: "m-always01", Kind: FromLacia, Text: "予定表です。", Discord: true, File: &messageFile{"plan.pdf", pdf}}); rec.Code != http.StatusCreated {
		t.Fatalf("--discord with a file = %d %s", rec.Code, rec.Body.String())
	}
	always, _ := homeQueue.Get(inboxPrefix + "m-always01")
	if always.ReplyTo != "discord:1" || always.DiscordChosenReply || !strings.Contains(always.Text, "Discordにも投稿されます。ご家族が読む文として書いてください。\nこの伝言には、PDFが添えられています。") || !bytes.Equal(kept("m-always01", "plan.pdf"), pdf) {
		t.Errorf("--discord with a file = %+v", always)
	}
	if len(told) != 2 || !strings.HasPrefix(told[1], "1 peer:m-always01 ") || !strings.HasSuffix(told[1], " plan.pdf 返事は、この場所に投稿されます。") {
		t.Errorf("log of the --discord message = %q", told)
	}

	// A refusal on the chat side is what the command shows.
	rec = post(work, "/api/peer/messages", message{ID: "m-elsewhere", Text: "お送りください。", Channel: "999"})
	if r, _ := sent.Get("m-elsewhere"); rec.Code != http.StatusBadGateway || !strings.Contains(rec.Body.String(), "家庭モードへ届けられませんでした。Discordのチャンネル999は") || r.Status != request.Failed {
		t.Errorf("refusal passed back = %d %s %+v", rec.Code, rec.Body.String(), r)
	}

	// Without Discord, a channel cannot be checked, so it is refused.
	inbox.Destination = nil
	if rec := post(homeHandler, "/api/inbox", message{ID: "m-nodiscord", Kind: FromLacia, Text: "お送りください。", Channel: "300"}); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "家庭モードはDiscordを使っていないので") {
		t.Errorf("a channel without Discord = %d %s", rec.Code, rec.Body.String())
	}
}
