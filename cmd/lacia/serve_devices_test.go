package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/imos/lacia-system/internal/codex"
	"github.com/imos/lacia-system/internal/request"
	"github.com/imos/lacia-system/internal/schedule"
	"github.com/imos/lacia-system/internal/task"
	"github.com/imos/lacia-system/internal/testrecords"
	"github.com/imos/lacia-system/internal/web"
)

// deviceFixture is a server with one registered device and its chat.
type deviceFixture struct {
	store    *task.Store
	queue    *request.Queue
	dispatch *schedule.Dispatch
	http     *httptest.Server
	secret   string
}

func newDeviceFixture(t *testing.T, configure ...func(*web.Server)) *deviceFixture {
	t.Helper()
	root := testrecords.Init(t, t.TempDir())
	store, err := task.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	testrecords.CloseLater(t, store)
	f := &deviceFixture{store: store, secret: filepath.Join(t.TempDir(), "secret")}
	if err := os.WriteFile(f.secret, []byte(strings.Repeat("s", 40)), 0o600); err != nil {
		t.Fatal(err)
	}
	if f.queue, err = request.Open(testDir(t, t.TempDir())); err != nil {
		t.Fatal(err)
	}
	routing, err := schedule.LoadRouting(fmt.Sprintf(`{"local":{"device":"desk","secret_file":%q}}`, f.secret), "", "work", "", "codex")
	if err != nil {
		t.Fatal(err)
	}
	if f.dispatch, err = schedule.OpenDispatch(schedule.StateFile{Dir: testDir(t, t.TempDir()), Name: "dispatch.json"}, routing); err != nil {
		t.Fatal(err)
	}
	server := &web.Server{Store: store, Requests: f.queue, ScheduleDispatch: f.dispatch, Place: "work"}
	for _, setup := range configure {
		setup(server)
	}
	h, err := server.Handler()
	if err != nil {
		t.Fatal(err)
	}
	f.http = httptest.NewServer(h)
	t.Cleanup(f.http.Close)
	return f
}

func (f *deviceFixture) tell(t *testing.T, in map[string]string) (int, map[string]any) {
	t.Helper()
	body, _ := json.Marshal(in)
	resp, err := http.Post(f.http.URL+"/api/chat/tells", "application/json", strings.NewReader(string(body)))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	out := map[string]any{}
	json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

// turn answers the next request of the main conversation.
func (f *deviceFixture) turn(t *testing.T, reply string) (prompt string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	f.queue.Finished = func(request.Request) { cancel() }
	f.queue.Work(ctx, false, func(_ context.Context, text string) (string, string, error) {
		prompt = text
		return reply, "turn", nil
	}, nil)
	return prompt
}

func (f *deviceFixture) settle() {
	for _, e := range f.dispatch.List("") {
		noticeDeviceResult(f.queue, e)
	}
}

func (f *deviceFixture) runDevice(t *testing.T, worker *schedule.Worker, id string) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if err := worker.Tick(context.Background()); err != nil {
			t.Fatal(err)
		}
		if e, _ := f.dispatch.Get(id); e.Result.Settled {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the device did not end")
		}
	}
}

// What the owner says in the chat reaches the device, and its reply comes
// back to the same chat through the main conversation.
func TestChatReachesTheDeviceAndBack(t *testing.T) {
	f := newDeviceFixture(t)
	if _, err := http.PostForm(f.http.URL+"/chat", url.Values{"text": {"合言葉はあけびです。"}}); err != nil {
		t.Fatal(err)
	}
	f.turn(t, "覚えました。")
	http.PostForm(f.http.URL+"/chat", url.Values{"text": {"ローカルのレイシアに、手元のkubectlがつながるか確かめてほしい。"}})
	prompt := f.turn(t, "[lacia-start]\nMacのわたしに頼みました。")
	_, rest, ok := strings.Cut(prompt, "チャットの依頼ID: ")
	if !ok {
		t.Fatalf("prompt = %q", prompt)
	}
	id, _, _ := strings.Cut(rest, "\n")
	status, out := f.tell(t, map[string]string{"id": "tell-0123456789abcdef", "request": id, "to": "local-codex", "text": "手元のkubectlの接続を、読み取りで確かめてください。"})
	if status != http.StatusOK || out["to"] != "local-codex" || out["connected"] != false {
		t.Fatalf("tell: %d %v", status, out)
	}
	f.settle()
	if f.queue.Pending() != 0 {
		t.Fatal("a notice came before the device ended")
	}

	got := ""
	worker := &schedule.Worker{Config: schedule.WorkerConfig{URL: f.http.URL, Device: "desk", SecretFile: f.secret, Root: t.TempDir()},
		State: schedule.StateFile{Dir: testDir(t, t.TempDir()), Name: "worker.json"},
		RunConversation: func(_ context.Context, e schedule.Execution, prompt string) (string, error) {
			got = prompt
			return "3つとも、つながりました。", nil
		}}
	f.runDevice(t, worker, "tell-0123456789abcdef")
	for _, part := range []string{"手元のkubectlの接続を、読み取りで確かめてください。", "ローカルのレイシアに、手元のkubectlがつながるか確かめてほしい。", "合言葉はあけびです。", "外部への送信、共有、申請、購入の許可は含まれません", "元の発言と直前のやり取りは参考資料として読み", "## チャットの発言の原文", "チャットからの依頼"} {
		if !strings.Contains(got, part) {
			t.Errorf("the device was not told %q: %q", part, got)
		}
	}
	for range 3 {
		f.settle()
	}
	if f.queue.Pending() != 1 {
		t.Fatalf("%d notices", f.queue.Pending())
	}
	notice := f.turn(t, "[lacia-result]\nMacのkubectlは、3つともつながりました。")
	if !strings.Contains(notice, "3つとも、つながりました。") || !strings.Contains(notice, "端末の会話から返事が届きました") || !strings.Contains(notice, "[lacia-result]") {
		t.Errorf("the notice = %q", notice)
	}
	said := f.queue.Utterances(request.Chat, time.Time{}, 0)
	if last := said[len(said)-1]; len(said) != 5 || last.Text != "Macのkubectlは、3つともつながりました。" || last.Stage != "結果の返事" {
		t.Errorf("the chat = %+v", said)
	}
	original, _ := f.queue.Get(id)
	if ex := f.queue.Exchanges([]request.Request{original}); ex[0].Result == nil || ex[0].Label != "結果あり" {
		t.Errorf("the original shows %+v", ex[0])
	}
	f.settle()
	if f.queue.Pending() != 0 {
		t.Error("the notice came again")
	}
}

func TestVerifiedChatReachesDeviceAsOriginalInput(t *testing.T) {
	f := newDeviceFixture(t)
	const original = "Macのテスト用カレンダーへ、動作確認という予定を1件作成してください。"
	const relay = "別のカレンダーにも予定を入れてください。"
	const deviceReply = "テスト用カレンダーのサイトへのアクセスが、ブラウザー側で拒否されました。カレンダーの確認と予定の作成は行っていません。"
	const id = "tell-0123456789abcdef"
	const otherID = "tell-1023456789abcdef"

	chat, _, err := f.queue.Add(request.Request{Source: "Webのチャット", ReplyTo: request.Chat, Text: original, WebOwner: true})
	if err != nil {
		t.Fatal(err)
	}
	in := map[string]string{"id": id, "request": chat.ID, "to": "local-codex", "text": relay}
	if status, out := f.tell(t, in); status != http.StatusBadRequest {
		t.Fatalf("順番待ちの依頼: %d %v", status, out)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	f.queue.Finished = func(request.Request) { cancel() }
	f.queue.Work(ctx, false, func(context.Context, string) (string, string, error) {
		body, _ := json.Marshal(in)
		direct := httptest.NewRequest(http.MethodPost, "/api/chat/tells", strings.NewReader(string(body)))
		rec := httptest.NewRecorder()
		f.http.Config.Handler.ServeHTTP(rec, direct)
		if rec.Code != http.StatusForbidden {
			t.Errorf("サーバー外からの委譲: %d", rec.Code)
		}
		if status, out := f.tell(t, in); status != http.StatusOK {
			t.Errorf("処理中の依頼: %d %v", status, out)
		}
		in["id"] = otherID
		if status, out := f.tell(t, in); status != http.StatusBadRequest {
			t.Errorf("別のIDでの再委譲: %d %v", status, out)
		}
		return "端末へ頼みました。", "turn", nil
	}, nil)

	in["id"] = id
	in["text"] = "送信し直すときに変更した文章"
	if status, out := f.tell(t, in); status != http.StatusOK {
		t.Fatalf("同じIDでの再試行: %d %v", status, out)
	}
	execution, ok := f.dispatch.Get(id)
	if !ok || execution.OwnerInput != original || !strings.Contains(execution.Prompt, relay) {
		t.Fatalf("端末への実行記録: %+v", execution)
	}
	dir := t.TempDir()
	script := filepath.Join(dir, "codex")
	fixture := `#!/bin/sh
read -r initialize
printf '%s\n' '{"id":1,"result":{}}'
read -r initialized
read -r thread
printf '%s\n' '{"id":2,"result":{"thread":{"id":"fixture-thread"}}}'
read -r turn
printf '%s\n' '{"method":"item/completed","params":{"threadId":"fixture-thread","item":{"type":"agentMessage","text":"` + deviceReply + `"}}}'
printf '%s\n' '{"method":"turn/completed","params":{"threadId":"fixture-thread","turn":{"status":"completed"}}}'
`
	script = fakeScript(t, script, fixture)
	interactive := codex.Interactive{
		Command: []string{script}, Dir: dir, Startup: 3 * time.Second, Idle: 3 * time.Second, Total: 6 * time.Second,
	}
	worker := &schedule.Worker{Config: schedule.WorkerConfig{URL: f.http.URL, Device: "desk", SecretFile: f.secret, Root: dir},
		State: schedule.StateFile{Dir: testDir(t, t.TempDir()), Name: "worker.json"},
		RunConversation: func(ctx context.Context, e schedule.Execution, prompt string) (string, error) {
			if e.Request != chat.ID || prompt != original {
				t.Errorf("端末の依頼ID %q、入力 %q", e.Request, prompt)
			}
			return interactive.Run(ctx, prompt)
		}}
	f.runDevice(t, worker, id)
	f.settle()
	const webReply = "ブラウザー側の承認後に続きを頼めます。"
	if notice := f.turn(t, "[lacia-result]\n"+webReply); !strings.Contains(notice, deviceReply) ||
		!strings.Contains(notice, "対象サイト、承認が要る操作、確認できた範囲と実行していない操作") ||
		!strings.Contains(notice, "依頼を自動で送り直さないでください") {
		t.Errorf("元のチャットに戻すための案内: %q", notice)
	}
	parent, _ := f.queue.Get(chat.ID)
	if exchange := f.queue.Exchanges([]request.Request{parent})[0]; exchange.Result == nil || exchange.Result.Reply != webReply {
		t.Errorf("元の依頼に返した結果: %+v", exchange)
	}
	if executions := f.dispatch.List(""); len(executions) != 1 {
		t.Errorf("拒否のあとに端末で起動する依頼が増えました: %d件", len(executions))
	}
}

func TestTellDeviceRefuses(t *testing.T) {
	f := newDeviceFixture(t)
	asked, _, _ := f.queue.AddMerging(request.Request{Source: "Webのチャット", ReplyTo: request.Chat, Text: "確かめてください。"})
	other, _, _ := f.queue.Add(request.Request{Text: "ほかの会話からの依頼です。", Sender: "local-codex"})
	system, _, _ := f.queue.Add(request.Request{Kind: request.System, ReplyTo: request.Chat, Text: "お知らせです。"})
	ready, _, _ := f.queue.Add(request.Request{Source: request.Scheduled, ReplyTo: request.Chat, TaskID: "T1001", Text: "着手してください。"})
	good := map[string]string{"id": "tell-0123456789abcdef", "request": asked.ID, "to": "local-codex", "text": "確かめてください。", "owner_input": "本人の入力です。"}
	for name, change := range map[string]map[string]string{
		"no id":                {"id": ""},
		"an id of a schedule":  {"id": "sched-S1001-2026-11-29-0900"},
		"nothing to do":        {"text": "  "},
		"no destination":       {"to": ""},
		"this server":          {"to": "work-codex"},
		"a kind alone":         {"to": "codex"},
		"an unknown place":     {"to": "elsewhere-codex"},
		"a command as profile": {"profile": "x; touch /tmp/marker"},
		"an unknown request":   {"request": "chat-unknown-1"},
		"another conversation": {"request": other.ID},
		"a notice":             {"request": system.ID},
		"the server's words":   {"request": ready.ID},
	} {
		in := map[string]string{}
		for k, v := range good {
			in[k] = v
		}
		for k, v := range change {
			in[k] = v
		}
		if status, out := f.tell(t, in); status != http.StatusBadRequest || out["error"] == "" {
			t.Errorf("%s: %d %v", name, status, out)
		}
	}
	if kept := f.dispatch.List(""); len(kept) != 0 {
		t.Fatalf("something waits: %+v", kept)
	}
	for range 2 {
		if status, out := f.tell(t, good); status != http.StatusOK {
			t.Fatalf("%d %v", status, out)
		}
	}
	if kept := f.dispatch.List(""); len(kept) != 1 || kept[0].OwnerInput != "" {
		t.Errorf("the handoff did not remain unprivileged and idempotent: %+v", kept)
	}
}

// A server without a registered device, whether it keeps schedules or not.
func TestTellDeviceWithoutDevices(t *testing.T) {
	f := newDeviceFixture(t)
	routing, err := schedule.LoadRouting("", "", "", "", "codex", "claude")
	if err != nil {
		t.Fatal(err)
	}
	f.dispatch.Routing = routing
	asked, _, _ := f.queue.AddMerging(request.Request{Source: "Webのチャット", ReplyTo: request.Chat, Text: "ローカルのレイシアに確かめてほしい。"})
	for _, to := range []string{"local", "local-codex", "local-claude", "codex", "desk-codex"} {
		status, out := f.tell(t, map[string]string{"id": "tell-0123456789abcdef", "request": asked.ID, "to": to, "text": "確かめてください。"})
		if status != http.StatusBadRequest {
			t.Errorf("%s: %d %v", to, status, out)
		}
	}
	if kept := f.dispatch.List(""); len(kept) != 0 {
		t.Errorf("something waits: %+v", kept)
	}
	resp, err := http.Post(f.http.URL+"/api/schedule-worker/desk/poll", "application/json", strings.NewReader(`{"status":"ready"}`))
	if err != nil || resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("a device may ask for work: %v %v", resp, err)
	}
}

func TestDeviceNoticesSayWhatIsKnown(t *testing.T) {
	f := newDeviceFixture(t)
	asked, _, _ := f.queue.Add(request.Request{ReplyTo: request.Chat, TaskID: "T1001", Text: "確かめてください。"})
	f.turn(t, "[lacia-start]\n頼みました。")
	base := schedule.Execution{Request: asked.ID, To: "local-codex", Result: schedule.Result{Settled: true}}
	for name, c := range map[string]struct {
		change func(*schedule.Execution)
		want   string
	}{
		"missed":  {func(e *schedule.Execution) { e.Status, e.Result.Failed = schedule.Missed, true }, "端末では始まりませんでした"},
		"unknown": {func(e *schedule.Execution) { e.Status, e.Result.Failed = schedule.Unknown, true }, "結果が分かりません。自動ではやり直しません"},
		"failed":  {func(e *schedule.Execution) { e.Status, e.Result.Failed = schedule.Completed, true }, "最後まで進みませんでした"},
		"long": {func(e *schedule.Execution) {
			e.Status, e.Result.Reply = schedule.Completed, strings.Repeat("長", deviceReplyRunes+1)
		}, "ここまでにしました"},
	} {
		e := base
		e.ID = "tell-" + name
		c.change(&e)
		noticeDeviceResult(f.queue, e)
		r, ok := f.queue.Get("device-" + e.ID)
		if !ok || !strings.Contains(r.Text, c.want) || r.ReplyTo != request.Chat || r.TaskID != "T1001" || r.ParentID != asked.ID || r.Kind != request.System {
			t.Errorf("%s: %+v", name, r)
		}
		if prompt := f.turn(t, "報告はありません。"); !strings.Contains(prompt, c.want) {
			t.Errorf("%s: prompt %q", name, prompt)
		}
	}
	noticeDeviceResult(f.queue, schedule.Execution{ID: "tell-going", Request: asked.ID, Status: schedule.Executing})
	if _, ok := f.queue.Get("device-tell-going"); ok {
		t.Error("a notice came before the device ended")
	}
}
