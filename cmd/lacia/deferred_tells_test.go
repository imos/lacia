package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/imos/lacia-system/internal/codex"
	"github.com/imos/lacia-system/internal/request"
	"github.com/imos/lacia-system/internal/schedule"
	"github.com/imos/lacia-system/internal/task"
	"github.com/imos/lacia-system/internal/web"
)

func TestReservedChatReachesTheDeviceAndBack(t *testing.T) {
	const id = "tell-0123456789abcdef"
	child := codex.Child{ThreadID: "expected-worker", OriginTurnID: "turn-a", Kind: "completed"}
	f := newDeviceFixture(t, func(s *web.Server) {
		s.ListenAddr = "127.0.0.1:0"
		s.ChildNotice = func(parent, thread string) (string, bool) {
			return child.NoticeID(), parent == child.RequestID && thread == child.ThreadID
		}
		s.ScheduleDispatch.HandoffTaskOpen = func(id string) bool {
			record, err := s.Store.Get(id)
			return err == nil && !record.Status.Closed()
		}
	})
	record, err := f.store.Create(task.NewTask{Area: "work", Title: "試験用の作業"})
	if err != nil {
		t.Fatal(err)
	}
	original := strings.TrimPrefix(record.ID, "T") + "の試験用ファイルを登録端末で確認してください。"
	const chatID = "chat-abcde0123456"
	resp, err := http.PostForm(f.http.URL+"/chat", url.Values{"text": {original}, "id": {chatID}, "async": {"1"}})
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	chat, ok := f.queue.Get(chatID)
	if resp.StatusCode != http.StatusNoContent || !ok || !chat.WebOwner {
		t.Fatalf("browser request: %d %+v", resp.StatusCode, chat)
	}
	child.RequestID = chat.ID
	t.Setenv("LACIA_API", f.http.URL)
	tell := func(action string, in map[string]string, want int) {
		t.Helper()
		body, _ := json.Marshal(in)
		resp, err := http.Post(f.http.URL+"/api/chat/tells/"+action, "application/json", strings.NewReader(string(body)))
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != want {
			var msg map[string]string
			json.NewDecoder(resp.Body).Decode(&msg)
			t.Errorf("%s: got %d, want %d: %v", action, resp.StatusCode, want, msg)
		}
	}
	answer := func(action func()) {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		f.queue.Finished = func(request.Request) { cancel() }
		f.queue.Work(ctx, false, func(context.Context, string) (string, string, error) {
			action()
			return "手続きを確認しました。", "turn", nil
		}, nil)
	}
	in := map[string]string{"id": id, "request": chat.ID, "task": record.ID, "to": "local-codex", "profile": "work",
		"child": child.ThreadID, "text": "これは窓口が添えた参考資料です。"}
	tell("reserve", in, http.StatusBadRequest)
	answer(func() {
		body, _ := json.Marshal(in)
		direct := httptest.NewRequest(http.MethodPost, "/api/chat/tells/reserve", strings.NewReader(string(body)))
		rec := httptest.NewRecorder()
		f.http.Config.Handler.ServeHTTP(rec, direct)
		if rec.Code != http.StatusForbidden {
			t.Errorf("non-loopback reservation: %d", rec.Code)
		}
		in["child"] = "unrelated-worker"
		tell("reserve", in, http.StatusBadRequest)
		in["child"] = child.ThreadID
		in["task"] = "T9999"
		tell("reserve", in, http.StatusBadRequest)
		in["task"] = record.ID
		if err := runTell([]string{"--request", chat.ID, "--task", record.ID, "--after-child", child.ThreadID,
			"--id", id, "--profile", in["profile"], "--to", in["to"], in["text"]}); err != nil {
			t.Error(err)
		}
		tell("reserve", in, http.StatusOK)
		if status, _ := f.tell(t, map[string]string{"id": "tell-1123456789abcdef", "request": chat.ID, "to": "local-codex", "text": "重ねて頼みます。"}); status != http.StatusBadRequest {
			t.Error("immediate tell bypassed the reservation")
		}
	})
	tell("reserve", in, http.StatusBadRequest)
	if pending, err := f.dispatch.Poll("desk", schedule.DeviceStatus{Status: "ready", At: time.Now(), ExecutionProfiles: true}); err != nil || len(pending) != 0 {
		t.Fatalf("a reserved request reached the device: %v, %v", pending, err)
	}
	unrelated := child
	unrelated.ThreadID = "unrelated-worker"
	enqueueChild(f.queue, unrelated)
	answer(func() { tell("release", map[string]string{"request": unrelated.NoticeID()}, http.StatusBadRequest) })
	failed := child
	failed.ThreadID, failed.Kind = "failed-worker", "interrupted"
	enqueueChild(f.queue, failed)
	answer(func() { tell("release", map[string]string{"request": failed.NoticeID()}, http.StatusBadRequest) })
	enqueueChild(f.queue, child)
	answer(func() {
		if err := runTell([]string{"--run-reserved", "--request", child.NoticeID()}); err != nil {
			t.Error(err)
		}
		tell("release", map[string]string{"request": child.NoticeID(), "to": "other-codex", "text": "別の操作"}, http.StatusOK)
	})
	tell("release", map[string]string{"request": child.NoticeID()}, http.StatusBadRequest)
	worker := &schedule.Worker{Config: schedule.WorkerConfig{URL: f.http.URL, Device: "desk", SecretFile: f.secret, Root: t.TempDir()},
		State: schedule.StateFile{Dir: testDir(t, t.TempDir()), Name: "worker.json"},
		SelectProfile: func(e schedule.Execution) (string, string, error) {
			if e.Job.Profile != "work" {
				t.Errorf("unexpected profile: %s", e.Job.Profile)
			}
			return e.Job.Profile, "fixture", nil
		},
		RunConversation: func(_ context.Context, e schedule.Execution, prompt string) (string, error) {
			if e.Request != chat.ID || prompt != original {
				t.Errorf("unexpected device input: %q %q", e.Request, prompt)
			}
			return "試験用ファイルを確認しました。", nil
		},
	}
	f.runDevice(t, worker, id)
	f.settle()
	f.settle()
	if f.queue.Pending() != 1 {
		t.Fatalf("result notices: %d", f.queue.Pending())
	}
	notice, ok := f.queue.Get("device-" + id)
	if !ok || notice.ParentID != chat.ID || notice.TaskID != chat.TaskID || !strings.Contains(notice.Text, "試験用ファイルを確認しました。") {
		t.Fatalf("result notice: %+v", notice)
	}
	f.turn(t, "[lacia-result]\n試験用ファイルを確認しました。")
	originalRequest, _ := f.queue.Get(chat.ID)
	if exchange := f.queue.Exchanges([]request.Request{originalRequest}); exchange[0].Result == nil {
		t.Fatalf("no result on the original chat: %+v", exchange)
	}
}
