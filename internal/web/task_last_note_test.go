package web

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/imos/lacia-system/internal/task"
	"github.com/imos/lacia-system/internal/testrecords"
)

func TestTaskPageShowsTheLastNoteUnderTheState(t *testing.T) {
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, ".lacia"), 0755)
	os.WriteFile(filepath.Join(root, task.ConfigFile), []byte(`{"format":2,"areas":["work"]}`), 0644)
	store, err := task.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	testrecords.CloseLater(t, store)
	item, err := store.Create(task.NewTask{Area: "work", Title: "最後の履歴", Status: task.Doing})
	if err != nil {
		t.Fatal(err)
	}
	h, err := (&Server{Store: store}).Handler()
	if err != nil {
		t.Fatal(err)
	}
	if _, page, _ := get(t, h, "/tasks/"+item.ID); strings.Contains(page, "最後の履歴 ") {
		t.Error("a task without notes shows a last note")
	}
	dir := filepath.Join(root, item.Dir)
	events := []task.Event{
		{Type: task.EventNote, By: "local-claude", Text: "前の項目を終えました。"},
		{Type: task.EventNote, By: "local-claude", Text: "検査を入れ終え、設定の表に取りかかります。コミットは abc です。\n- 細かい値"},
		{Type: task.EventNote, Imported: true, Text: "移した古い記録です。（local-codex）"},
		{Type: task.EventFile, Action: "put", Path: "artifacts/a.md", Text: "artifacts/a.md を置きました。"},
	}
	for i, e := range events {
		if err := task.AppendEvent(testDir(t, dir), task.HistoryFile, time.Date(2026, 11, 29, 9, i, 0, 0, task.JST), e); err != nil {
			t.Fatal(err)
		}
	}
	code, page, _ := get(t, h, "/tasks/"+item.ID)
	want := "最後の履歴11月29日09:01　検査を入れ終え、設定の表に取りかかります。</p>"
	if code != 200 || !strings.Contains(page, want) {
		t.Fatalf("the page lacks %q (%d)", want, code)
	}
	at := strings.Index(page, want)
	if at < strings.Index(page, `class="status`) || at > strings.Index(page, `action="/tasks/`+item.ID+`/status"`) {
		t.Error("the last note is not right under the state")
	}
	if long := task.NoteSentence(strings.Repeat("あ", 200)); !strings.HasSuffix(long, "…") || len([]rune(long)) != 161 {
		t.Errorf("a long note is not cut: %q", long)
	}
}
