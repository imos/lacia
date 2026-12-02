package web

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/imos/lacia-system/internal/request"
	"github.com/imos/lacia-system/internal/task"
)

func chatServer(t *testing.T) (*task.Store, *request.Queue, http.Handler) {
	t.Helper()
	store, _ := setup(t)
	queue, err := request.Open(testDir(t, t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	h, err := (&Server{Store: store, Requests: queue}).Handler()
	if err != nil {
		t.Fatal(err)
	}
	return store, queue, h
}

// answer runs the main lane until it has answered one request.
func answer(t *testing.T, queue *request.Queue, reply string) (prompt string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	queue.Finished = func(request.Request) { cancel() }
	queue.Work(ctx, false, func(_ context.Context, text string) (string, string, error) {
		prompt = text
		return reply, "turn", nil
	}, nil)
	return prompt
}

func TestChatMakesNoTask(t *testing.T) {
	store, queue, h := chatServer(t)
	before := len(store.List())
	rec := post(h, "/chat", "", url.Values{"text": {"このごろ確認が多いね。"}, "back": {"home"}})
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/" {
		t.Fatalf("say: %d %s", rec.Code, rec.Header().Get("Location"))
	}
	if n := len(store.List()); n != before {
		t.Errorf("talk made a task: %d tasks, had %d", n, before)
	}
	if _, body, _ := get(t, h, "/"); !strings.Contains(body, "このごろ確認が多いね。") || !strings.Contains(body, "順番待ち") || !strings.Contains(body, `data-chat-feed="/chat/feed?limit=4"`) {
		t.Error("the home page does not show the chat")
	}
	answer(t, queue, "確認待ちは3件あります。<script>alert(1)</script>")
	code, body, _ := get(t, h, "/chat")
	if code != http.StatusOK || !strings.Contains(body, "確認待ちは3件あります。") || strings.Contains(body, "<script>alert") || strings.Contains(body, "順番待ち") {
		t.Errorf("the chat page: %d %s", code, body)
	}
}

func TestSendShortcutsAreOnlyOnCurrentComposers(t *testing.T) {
	_, _, h := chatServer(t)
	for _, tc := range []struct {
		path        string
		button      string
		nativeGuard bool
	}{
		{"/", `data-send-shortcut="meta-or-control" aria-keyshortcuts="Meta+Enter Control+Enter">送る`, false},
		{"/chat", `data-send-shortcut="meta-or-control" aria-keyshortcuts="Meta+Enter Control+Enter">送る`, false},
		{"/tasks/T1002", `data-send-shortcut="meta" aria-keyshortcuts="Meta+Enter">依頼する`, true},
		{"/tasks", "", false},
	} {
		t.Run(tc.path, func(t *testing.T) {
			code, body, _ := get(t, h, tc.path)
			if code != http.StatusOK {
				t.Fatalf("GET %s: %d", tc.path, code)
			}
			if tc.button == "" {
				if strings.Contains(body, "data-send-shortcut") {
					t.Error("a shortcut is attached outside the selected composers")
				}
			} else if strings.Count(body, "data-send-shortcut") != 1 || !strings.Contains(body, tc.button) {
				t.Errorf("the only shortcut should be on the button matching %q", tc.button)
			}
			if strings.Contains(body, "data-submit-once") != tc.nativeGuard {
				t.Error("the native submit guard should only be on the task request form")
			}
		})
	}
}

func TestChatSendsOnce(t *testing.T) {
	_, queue, h := chatServer(t)
	form := url.Values{"text": {"同じ文です。"}, "id": {"chat-abcdef0123"}, "async": {"1"}}
	for range 2 {
		if rec := post(h, "/chat", "", form); rec.Code != http.StatusNoContent {
			t.Fatalf("say: %d %s", rec.Code, rec.Body)
		}
	}
	if said := queue.Utterances(request.Chat, time.Time{}, 0); len(said) != 1 || said[0].Text != "同じ文です。" {
		t.Errorf("said = %+v", said)
	}
	for _, bad := range []url.Values{
		{"text": {" "}},
		{"text": {"ほかの種類の依頼のIDです。"}, "id": {"sched-S1001-20261129"}},
		{"text": {"短いIDです。"}, "id": {"chat-a"}},
	} {
		if rec := post(h, "/chat", "", bad); rec.Code != http.StatusBadRequest {
			t.Errorf("%v: %d", bad, rec.Code)
		}
	}
	if rec := post(h, "/chat", "http://elsewhere.example", form); rec.Code != http.StatusForbidden {
		t.Errorf("from another site: %d", rec.Code)
	}
}

func TestChatFeedTellsWhatChanged(t *testing.T) {
	_, queue, h := chatServer(t)
	feed := func(tag string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("GET", ChatFeedPath+"?limit=2", nil)
		req.Header.Set("If-None-Match", tag)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	post(h, "/chat", "", url.Values{"text": {"最初の発言です。"}})
	first := feed("")
	tag := first.Header().Get("ETag")
	if first.Code != http.StatusOK || tag == "" || strings.Contains(first.Body.String(), "<html") {
		t.Fatalf("feed: %d %q", first.Code, tag)
	}
	spokenAt := queue.Utterances(request.Chat, time.Time{}, 0)[0].At
	if !strings.Contains(first.Body.String(), spokenAt.In(task.JST).Format("1月2日15:04:05")+"</time>") || strings.Contains(first.Body.String(), `class="chat-avatar"`) {
		t.Errorf("the owner's entry: %s", first.Body)
	}
	if again := feed(tag); again.Code != http.StatusNotModified || again.Body.Len() != 0 {
		t.Errorf("unchanged feed: %d", again.Code)
	}
	answer(t, queue, "[lacia-start]\n調べてからお返しします。")
	next := feed(tag)
	if next.Code != http.StatusOK || !strings.Contains(next.Body.String(), "調べてからお返しします。") || !strings.Contains(next.Body.String(), "着手のお知らせ") || strings.Contains(next.Body.String(), "lacia-start") {
		t.Errorf("changed feed: %d %s", next.Code, next.Body)
	}
	repliedAt := queue.Utterances(request.Chat, time.Time{}, 0)[1].At
	_, reply, _ := strings.Cut(next.Body.String(), `class="chat-entry lacia"`)
	if strings.Count(next.Body.String(), `class="chat-avatar" src="/static/brand.png"`) != 1 || !strings.Contains(reply, repliedAt.In(task.JST).Format("1月2日15:04:05")+"</time>") {
		t.Errorf("Lacia's entry: %s", next.Body)
	}
	for _, query := range []string{"limit=0", "limit=500", "before=yesterday"} {
		if code, _, _ := get(t, h, ChatFeedPath+"?"+query); code != http.StatusBadRequest {
			t.Errorf("%s: %d", query, code)
		}
	}
}

func TestChatEarlierPages(t *testing.T) {
	_, queue, h := chatServer(t)
	for _, text := range []string{"一番目", "二番目", "三番目"} {
		post(h, "/chat", "", url.Values{"text": {text}})
		answer(t, queue, text+"への返事")
	}
	_, body, _ := get(t, h, "/api/chat?limit=2")
	var last []request.Utterance
	if err := json.Unmarshal([]byte(body), &last); err != nil || len(last) != 2 || last[0].Text != "三番目" || last[1].Text != "三番目への返事" {
		t.Fatalf("the last two = %s %v", body, err)
	}
	_, body, _ = get(t, h, "/api/chat?"+url.Values{"limit": {"2"}, "before": {last[0].At.Format(time.RFC3339Nano)}}.Encode())
	if err := json.Unmarshal([]byte(body), &last); err != nil || len(last) != 2 || last[0].Text != "二番目" {
		t.Errorf("the two before = %s %v", body, err)
	}
	_, page, _ := get(t, h, "/chat?limit=2")
	if !strings.Contains(page, "これより前を読む") || strings.Contains(page, "二番目") {
		t.Error("the chat page does not lead to what was said before")
	}
	_, page, _ = get(t, h, "/chat?"+url.Values{"before": {last[0].At.Format(time.RFC3339Nano)}}.Encode())
	if !strings.Contains(page, "一番目") || strings.Contains(page, "data-chat-feed") || !strings.Contains(page, "いまのチャットに戻る") {
		t.Error("an earlier page follows new replies")
	}
}

func TestChatWithoutRequests(t *testing.T) {
	_, h := setup(t)
	for _, path := range []string{"/chat", ChatFeedPath, "/api/chat"} {
		if code, _, _ := get(t, h, path); code != http.StatusNotFound {
			t.Errorf("%s: %d", path, code)
		}
	}
	if rec := post(h, "/chat", "", url.Values{"text": {"話しかけます。"}}); rec.Code != http.StatusBadRequest {
		t.Errorf("say: %d", rec.Code)
	}
	if _, body, _ := get(t, h, "/"); strings.Contains(body, `href="/chat"`) {
		t.Error("the menu leads to a chat that is not there")
	}
}
