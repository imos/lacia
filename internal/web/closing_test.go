package web

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/imos/lacia-system/internal/request"
	"github.com/imos/lacia-system/internal/task"
)

const closingNext = "表示を直して、本番に反映しました。結果のページで見ていただけます。"

// closingSetup adds a task that only waits for its finished work to be
// confirmed (T1003) to the fixture, next to the one in review (T1002).
func closingSetup(t *testing.T) (*task.Store, http.Handler) {
	t.Helper()
	store, h := setup(t)
	finished, err := store.Create(task.NewTask{Area: "work", Title: "終わったタスク", Status: task.Closing})
	if err != nil || finished.ID != "T1003" {
		t.Fatalf("create: %+v, %v", finished, err)
	}
	path := filepath.Join(store.Root(), finished.Dir, "task.md")
	data, _ := os.ReadFile(path)
	body := strings.Replace(string(data), "## 次にすること\n\n"+task.Placeholder, "## 次にすること\n\n"+closingNext+"\n\n直したいところがあれば、依頼に書いてください。", 1)
	if body == string(data) {
		t.Fatalf("the new task has no placeholder to replace:\n%s", data)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := store.Reload(); err != nil {
		t.Fatal(err)
	}
	return store, h
}

func TestHomeListsClosingBelowReviewWithAButtonToClose(t *testing.T) {
	_, h := closingSetup(t)
	code, home, _ := get(t, h, "/")
	if code != 200 {
		t.Fatalf("home: %d", code)
	}
	review := strings.Index(home, `id="home-review"`)
	closing := strings.Index(home, `id="home-closing"`)
	ongoing := strings.Index(home, `id="home-ongoing"`)
	if review < 0 || closing < review || ongoing < closing {
		t.Fatalf("sections out of order (review %d, closing %d, ongoing %d):\n%s", review, closing, ongoing, home)
	}
	section := home[closing:ongoing]
	for _, want := range []string{
		"完了確認待ち <span class=\"count\">1</span>",
		"作業は終わっています。成果を見て、よろしければ完了にしてください。",
		"終わったタスク",
		`<p class="next">` + closingNext + `</p>`,
		`<form method="post" action="/tasks/T1003/status" class="complete"><input type="hidden" name="back" value="home"><input type="hidden" name="status" value="done"><input type="hidden" name="from" value="closing"><input type="hidden" name="version"`,
	} {
		if !strings.Contains(section, want) {
			t.Errorf("the closing section lacks %q:\n%s", want, section)
		}
	}
	title := strings.Index(section, "終わったタスク</a>")
	button := strings.Index(section, `<button class="primary">完了にする</button>`)
	next := strings.Index(section, `<p class="next">`+closingNext+`</p>`)
	if title < 0 || button < title || next < button {
		t.Errorf("the completion button should be between the task title and its next steps:\n%s", section)
	}
	if strings.Contains(section, "T1002") || strings.Contains(section, "直したいところ") {
		t.Errorf("the closing section shows another task or more than the first paragraph:\n%s", section)
	}
	// The task in review looks as before: no button to close it from the row.
	asked := home[review:closing]
	if !strings.Contains(asked, "に結果を読んでいただくか、判断、回答、操作をしていただくのを待っています。") || !strings.Contains(asked, "確認してほしいタスク") || !strings.Contains(asked, "佐藤さんが結果を確認します。") || strings.Contains(asked, "完了にする") || strings.Contains(asked, "T1003") {
		t.Errorf("the review section changed:\n%s", asked)
	}
	if strings.Contains(home, "取り消す") {
		t.Errorf("nothing was closed, yet the page offers to take it back")
	}
}

func TestWebCompletionCanBeTakenBack(t *testing.T) {
	for _, tc := range []struct {
		name, id, back, redirect string
		from                     task.Status
	}{
		{"home", "T1003", "home", "/", task.Closing},
		{"detail for closing", "T1003", "", "/tasks/T1003", task.Closing},
		{"detail for review", "T1002", "", "/tasks/T1002", task.Review},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store, h := closingSetup(t)
			target := "/tasks/" + tc.id + "/status"
			form := url.Values{"status": {"done"}, "back": {tc.back}, "from": {string(tc.from)}, "version": {actionVersion(t, store, tc.id)}}
			location, operation := completeForm(t, h, target, form, tc.redirect)
			if got, _ := store.Get(tc.id); got.Status != task.Done || got.Done == "" {
				t.Fatalf("after closing: %+v", got)
			}
			// A handed-off task can record the completion notification
			// before the browser loads the result.
			if tc.from == task.Review {
				err := store.Log(tc.id, task.Event{Type: task.EventPeer, Operation: operation, Text: "完了を知らせました。"})
				if err != nil {
					t.Fatal(err)
				}
			}
			_, page, _ := get(t, h, location)
			if !strings.Contains(page, tc.id+"を「完了」にしました。") || !strings.Contains(page, tc.id+"を「"+tc.from.Label()+"」へ戻します。") ||
				!strings.Contains(page, `name="operation" value="`+operation+`"`) {
				t.Fatalf("completion does not offer to return to %s", tc.from)
			}
			undo := url.Values{"status": {"undo"}, "operation": {operation}, "back": {tc.back}}
			rec := post(h, target, "http://example.com", undo)
			if rec.Code != http.StatusSeeOther || !strings.HasPrefix(rec.Header().Get("Location"), tc.redirect+"?flash=") {
				t.Fatalf("taking it back: %d %s", rec.Code, rec.Header().Get("Location"))
			}
			if got, _ := store.Get(tc.id); got.Status != tc.from || got.Done != "" {
				t.Fatalf("after taking it back: %+v", got)
			}
			_, page, _ = get(t, h, rec.Header().Get("Location"))
			if !strings.Contains(page, tc.id+"を「"+tc.from.Label()+"」にしました。") || strings.Contains(page, "取り消す") {
				t.Fatalf("wrong result after taking back the completion")
			}
			rec = post(h, target, "http://example.com", undo)
			_, page, _ = get(t, h, rec.Header().Get("Location"))
			if !strings.Contains(page, tc.id+"はいま「"+tc.from.Label()+"」です。") {
				t.Fatalf("repeating the undo did not show the current status")
			}
			rec = post(h, target, "http://example.com", form)
			if got, _ := store.Get(tc.id); rec.Code != http.StatusSeeOther || got.Status != tc.from {
				t.Fatalf("resending the old completion after undo: %d, %s", rec.Code, got.Status)
			}
		})
	}
}

func actionVersion(t *testing.T, store *task.Store, id string) string {
	t.Helper()
	item, err := store.Get(id)
	if err != nil {
		t.Fatal(err)
	}
	return task.StatusVersion(taskEvents(store.Root(), item))
}

func completeForm(t *testing.T, h http.Handler, target string, form url.Values, redirect string) (string, string) {
	t.Helper()
	rec := post(h, target, "http://example.com", form)
	location := rec.Header().Get("Location")
	parsed, err := url.Parse(location)
	if err != nil || rec.Code != http.StatusSeeOther || parsed.Path != redirect || parsed.Query().Get("operation") == "" {
		t.Fatalf("closing: %d %s (%v)", rec.Code, location, err)
	}
	return location, parsed.Query().Get("operation")
}

func TestStaleCompletionUndoDoesNotReopenATask(t *testing.T) {
	store, h := closingSetup(t)
	target := "/tasks/T1003/status"
	form := url.Values{"status": {"done"}, "from": {"closing"}, "back": {"home"}, "version": {actionVersion(t, store, "T1003")}}
	firstView, first := completeForm(t, h, target, form, "/")
	undo := url.Values{"status": {"undo"}, "operation": {first}, "back": {"home"}}
	duplicate := post(h, target, "http://example.com", form)
	if duplicate.Code != http.StatusSeeOther || strings.Contains(duplicate.Header().Get("Location"), "operation=") {
		t.Fatalf("duplicate completion issued another undo: %d %s", duplicate.Code, duplicate.Header().Get("Location"))
	}
	if _, _, err := store.SetStatus("T1003", task.Doing, "テスト", ""); err != nil {
		t.Fatal(err)
	}
	_, stalePage, _ := get(t, h, firstView)
	if !strings.Contains(stalePage, "T1003はいま「進行中」です。") || strings.Contains(stalePage, "取り消す") {
		t.Fatal("the original navigation did not show the current status")
	}
	conflict := post(h, target, "http://example.com", undo)
	_, home, _ := get(t, h, conflict.Header().Get("Location"))
	if conflict.Code != http.StatusSeeOther || !strings.Contains(home, "T1003はいま「進行中」です。") {
		t.Fatalf("the undo did not report the other conversation's change")
	}
	if _, _, err := store.SetStatus("T1003", task.Closing, "テスト", ""); err != nil {
		t.Fatal(err)
	}
	form.Set("version", actionVersion(t, store, "T1003"))
	_, second := completeForm(t, h, target, form, "/")
	if second == first {
		t.Fatal("the two completions have the same operation")
	}
	for _, stale := range []string{firstView, "/?undo=T1003"} {
		if _, home, _ := get(t, h, stale); strings.Contains(home, "取り消す") {
			t.Fatalf("stale page offers to undo: %s", stale)
		}
	}
	for _, operation := range []string{first, second} {
		if operation == second {
			if err := store.Log("T1003", task.Event{Type: task.EventNote, Text: "完了後に履歴を追加しました。"}); err != nil {
				t.Fatal(err)
			}
		}
		undo.Set("operation", operation)
		rec := post(h, target, "http://example.com", undo)
		_, home, _ := get(t, h, rec.Header().Get("Location"))
		if rec.Code != http.StatusSeeOther || !strings.Contains(home, "T1003はいま「完了」です。") {
			t.Fatalf("stale undo did not preserve the current completion")
		}
	}
}

func TestTaskPageOfAClosingTask(t *testing.T) {
	_, h := closingSetup(t)
	code, page, _ := get(t, h, "/tasks/T1003")
	if code != 200 {
		t.Fatalf("task page: %d", code)
	}
	for _, want := range []string{
		`<span class="status closing">完了確認待ち</span>`,
		"完了確認待ちになった日時",
		`<button name="status" value="done" class="primary">完了にする</button>`,
		`<summary>取りやめる</summary>`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the page of a closing task lacks %q", want)
		}
	}
	if strings.Contains(page, "確認する方の名前") || strings.Contains(page, `name="note"`) || strings.Contains(page, "進行中へ戻す") {
		t.Errorf("the closing page shows old controls or asks to name the reviewer")
	}
	// The page of a task in review keeps its wording.
	_, asked, _ := get(t, h, "/tasks/T1002")
	if !strings.Contains(asked, "確認待ちになった日時") || !strings.Contains(asked, `<span class="status review">確認待ち</span>`) || !strings.Contains(asked, "ここで完了にする") || strings.Contains(asked, "完了確認待ち") {
		t.Errorf("the page of a task in review changed")
	}
	for _, tc := range []struct {
		page, title, id, status string
	}{
		{page, "終わったタスク", "T1003", "closing"},
		{asked, "確認してほしいタスク", "T1002", "review"},
	} {
		title := `<h1><span class="id">` + tc.id + `</span> ` + tc.title + `</h1>`
		form := `<form class="actions" method="post" action="/tasks/` + tc.id + `/status">`
		from := `<input type="hidden" name="from" value="` + tc.status + `">`
		if !strings.Contains(tc.page, title+"\n"+form+"\n  "+from) {
			t.Errorf("the completion form for %s should follow the task heading", tc.status)
		}
	}
	// The list of all tasks can be narrowed to the new status.
	_, list, _ := get(t, h, "/tasks?status=closing")
	if !strings.Contains(list, `<option value="closing" selected>完了確認待ち</option>`) || !strings.Contains(list, "終わったタスク") || strings.Contains(list, "確認してほしいタスク") {
		t.Errorf("the list narrowed to closing:\n%s", list)
	}
}

func TestARequestReopensAClosingTask(t *testing.T) {
	store, _ := closingSetup(t)
	queue, err := request.Open(testDir(t, t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	h, err := (&Server{Store: store, Requests: queue}).Handler()
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("POST", "/api/requests", strings.NewReader(`{"id":"closing-fix","task":"T1003","text":"見出しの色を直してください。"}`)))
	if rec.Code != http.StatusCreated {
		t.Fatalf("accept: %d %s", rec.Code, rec.Body.String())
	}
	got, _ := store.Get("T1003")
	if got.Status != task.Doing {
		t.Fatalf("a request about a closing task left it %s", got.Status)
	}
	log, _ := readTestHistory(t, filepath.Join(store.Root(), got.Dir))
	if !strings.Contains(string(log), "状態を「完了確認待ち」から「進行中」に変えました。") {
		t.Errorf("log:\n%s", log)
	}

	// A request that only fixes the record keeps the status.
	store.SetStatus("T1003", task.Closing, "テスト", "")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("POST", "/api/requests", strings.NewReader(`{"id":"closing-keep","task":"T1003","text":"補足を保存してください。","status_policy":"keep"}`)))
	if got, _ := store.Get("T1003"); rec.Code != http.StatusCreated || got.Status != task.Closing {
		t.Errorf("a record-only request: %d, status %s", rec.Code, got.Status)
	}
}
