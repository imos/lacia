package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/imos/lacia-system/internal/effect/program"
	"github.com/imos/lacia-system/internal/task"
	"github.com/imos/lacia-system/internal/testrecords"
)

func TestResumeReminderOnlyWhenNotBeingWorkedOn(t *testing.T) {
	for status, want := range map[task.Status]bool{
		task.Todo: true, task.Waiting: true, task.Review: true,
		task.Doing: false, task.Done: false, task.Cancelled: false,
	} {
		line := resumeReminder(task.Task{ID: "T1001", Status: status})
		if (line != "") != want {
			t.Errorf("%s: reminder = %q, want shown = %v", status, line, want)
		}
		if want && !strings.Contains(line, "lacia task set T1001 doing") {
			t.Errorf("%s: reminder does not give the command: %q", status, line)
		}
	}
}

func TestBodyReminderFollowsNotesWhenNotBeingWorkedOn(t *testing.T) {
	t.Setenv("LACIA_API", "")
	t.Setenv("LACIA_TASKS", "")
	root := t.TempDir()
	taskMirrorFixture(t, root, false)
	const reminder = "「次にすること」と「今回したこと」も直してください"
	for _, args := range [][]string{
		{"note", "--root", root, "T1001", "案をお伝えしました。"},
		{"set", "--root", root, "T1001", "doing"},
		{"note", "--root", root, "T1001", "作業を続けています。"},
	} {
		out, _, err := captureMirrorTask(t, args...)
		if want := args[4] == "案をお伝えしました。"; err != nil || strings.Contains(out, reminder) != want {
			t.Errorf("%v = %q, %v, want the reminder = %v", args, out, err, want)
		}
	}
	if line := bodyReminder(task.Task{ID: "S1001", Status: task.Waiting, Routine: true}); line != "" {
		t.Errorf("a routine between runs got %q", line)
	}
}

// A copy that was edited directly looks saved, but the server never sees it.
func TestEditsInAReadOnlyCopyAreReported(t *testing.T) {
	t.Setenv("LACIA_TASKS", "")
	mirror := t.TempDir()
	dir := taskMirrorFixture(t, mirror, false)
	git := func(args ...string) {
		t.Helper()
		if _, err := program.Git().Output(context.Background(), mirror, args...); err != nil {
			t.Fatal(err)
		}
	}
	git("init", "-q")
	git("config", "remote.origin.pushurl", "disabled://lacia-local-readonly")
	git("add", "-A")
	git("-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-qm", "test")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(updateReply{Changed: true, Task: task.Task{ID: "T1001", Status: task.Review, Dir: "areas/work/tasks/2026-11/T1001"}})
	}))
	defer server.Close()
	t.Setenv("LACIA_API", server.URL)
	const warning = "この書き換えはサーバーに届いていません"
	check := func(want ...string) {
		t.Helper()
		lint, _, _ := captureMirrorTask(t, "lint", "--root", mirror, "T1001")
		_, set, err := captureMirrorTask(t, "set", "--root", mirror, "T1001", "review")
		if err != nil {
			t.Fatal(err)
		}
		for _, out := range []string{lint, set} {
			if strings.Contains(out, warning) != (len(want) > 0) {
				t.Errorf("warning in %q, want it for %v", out, want)
			}
			for _, name := range want {
				if !strings.Contains(out, name+"が") && !strings.Contains(out, name+"と") {
					t.Errorf("%q does not name %s", out, name)
				}
			}
		}
	}
	check()
	if err := os.WriteFile(filepath.Join(dir, task.NotesFile), []byte("# T1001の補足\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	check(task.NotesFile)
	data, _ := os.ReadFile(filepath.Join(dir, task.TaskFile))
	if err := os.WriteFile(filepath.Join(dir, task.TaskFile), append(data, "書き足しました。\n"...), 0o600); err != nil {
		t.Fatal(err)
	}
	check(task.TaskFile, task.NotesFile)

	// The same edits are the way to write where the records can be written.
	git("config", "--unset", "remote.origin.pushurl")
	check()
}

func TestTaskWriteSavesLocallyOrThroughTheServer(t *testing.T) {
	t.Setenv("LACIA_API", "")
	t.Setenv("LACIA_TASKS", "")
	writable, mirror := t.TempDir(), t.TempDir()
	writableTask := taskMirrorFixture(t, writable, false)
	mirrorTask := taskMirrorFixture(t, mirror, true)
	t.Chdir(t.TempDir())
	body := "## いまの状況\n\n新しい本文です。\n\n## 次にすること\n\nわたしが続きを書きます。\n"
	file := filepath.Join(t.TempDir(), "body.md")
	if err := os.WriteFile(file, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}

	// Without a server, the command writes the file itself.
	out, _, err := captureMirrorTask(t, "write", "--root", writable, "T1001", "task.md", file)
	if err != nil || !strings.Contains(out, "T1001のtask.mdを保存しました。") || !strings.Contains(out, "lacia task set T1001 doing") {
		t.Fatalf("local write = %q, %v", out, err)
	}
	want := "---\nid: T1001\ntitle: Macの旧版\nstatus: todo\ncreated: 2026-11-18\n---\n\n" + body
	if data, _ := os.ReadFile(filepath.Join(writableTask, "task.md")); string(data) != want {
		t.Fatalf("task.md = %q", data)
	}
	if _, _, err := captureMirrorTask(t, "write", "--root", writable, "T1001", "task.md", filepath.Join(writableTask, "task.md")); err == nil || !strings.Contains(err.Error(), "冒頭の項目") {
		t.Fatalf("front matter was taken: %v", err)
	}

	// On a read-only copy, the text goes to the server and the copy stays.
	var got struct{ path, name, body string }
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		got.path, got.name, got.body = r.Method+" "+r.URL.Path, r.URL.Query().Get("name"), string(data)
		json.NewEncoder(w).Encode(map[string]any{
			"task": task.Task{ID: "T1001", Status: task.Doing}, "warning": "T1001 は、いま work-codex が進めています。",
			"advice": []string{"3行目: 気になる文があります。"},
		})
	}))
	defer server.Close()
	t.Setenv("LACIA_API", server.URL)
	before, _ := os.ReadFile(filepath.Join(mirrorTask, "task.md"))
	out, warning, err := captureMirrorTask(t, "write", "--root", mirror, "T1001", "notes.md", file)
	if err != nil || got.path != "PUT /api/tasks/T1001/doc" || got.name != "notes.md" || got.body != body {
		t.Fatalf("sent = %+v, %v", got, err)
	}
	if !strings.Contains(out, "T1001のnotes.mdを保存しました。") || !strings.Contains(out, "T1001: 3行目: 気になる文があります。") || !strings.Contains(warning, "いま work-codex が進めています") {
		t.Fatalf("out = %q, warning = %q", out, warning)
	}
	after, _ := os.ReadFile(filepath.Join(mirrorTask, "task.md"))
	if _, err := os.Stat(filepath.Join(mirrorTask, "notes.md")); string(after) != string(before) || !os.IsNotExist(err) {
		t.Fatalf("the read-only copy changed: %v", err)
	}
}

func TestTaskFieldAfterRunResolvesLegacyName(t *testing.T) {
	t.Setenv("LACIA_API", "")
	t.Setenv("LACIA_TASKS", "")
	root := t.TempDir()
	taskMirrorFixture(t, root, false)
	t.Chdir(t.TempDir())
	dir := filepath.Join(root, "areas", "work", "routines", "S1001")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	definition := "---\nid: S1001\ntitle: GitHubの確認\ndaily: \"09:00\"\nlegacy_name: github\n---\n\n確認してください。\n"
	if err := os.WriteFile(filepath.Join(dir, "routine.md"), []byte(definition), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := captureMirrorTask(t, "field", "--root", root, "T1001", "after_run", "no-such-job"); err == nil {
		t.Fatal("unknown routine accepted")
	}
	if _, _, err := captureMirrorTask(t, "field", "--root", root, "T1001", "after_run", "github"); err != nil {
		t.Fatal(err)
	}
	store, err := task.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	testrecords.CloseLater(t, store)
	got, err := store.Get("T1001")
	if err != nil || got.AfterRun != "S1001" || got.AfterRunSince == "" {
		t.Fatalf("stored after_run = %q, registration = %q, error = %v", got.AfterRun, got.AfterRunSince, err)
	}
}

func TestRoutineTaskUsesTheTaskCommands(t *testing.T) {
	t.Setenv("LACIA_API", "")
	t.Setenv("LACIA_TASKS", "")
	t.Setenv("LACIA_ACTOR", "local-claude")
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, ".lacia"), 0o755); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(root, ".lacia", "config.json"), []byte(`{"format": 2, "areas": ["work"]}`), 0o644)
	dir := filepath.Join(root, "areas", "work", "routines", "S1011")
	os.MkdirAll(dir, 0o755)
	os.WriteFile(filepath.Join(dir, "routine.md"), []byte("---\nid: S1011\ntitle: クラスタ操作コマンドの認証を確かめる\ndaily: \"09:00\"\n---\n\n## めざすこと\n\n確かめます。\n"), 0o644)
	t.Chdir(t.TempDir())
	body := "## ひとことで\n\nクラスタ操作コマンドの認証を毎朝確かめる定期タスクです。3つのクラスタとも、11月26日から確かめられていません。\n\n## 次にすること\n\nオーナーさんに、cluster-bの認証をやり直していただきます。済んだら、次の実行でわたしが確かめます。\n"
	file := filepath.Join(t.TempDir(), "body.md")
	os.WriteFile(file, []byte(body), 0o600)

	out, _, err := captureMirrorTask(t, "write", "--root", root, "S1011", "task.md", file)
	if err != nil || !strings.Contains(out, "S1011のtask.mdを保存しました。") || strings.Contains(out, "lacia task set S1011 doing") {
		t.Fatalf("write = %q, %v", out, err)
	}
	out, _, err = captureMirrorTask(t, "show", "--root", root, "S1011")
	if err != nil || !strings.Contains(out, "定期タスク「クラスタ操作コマンドの認証を確かめる」の記録です。") || !strings.Contains(out, "status: waiting") {
		t.Fatalf("show = %q, %v", out, err)
	}
	out, _, err = captureMirrorTask(t, "set", "--root", root, "S1011", "review")
	if err != nil || !strings.Contains(out, "S1011を「確認待ち」にしました。") || strings.Contains(out, "closing") {
		t.Fatalf("set review = %q, %v", out, err)
	}
	if _, _, err := captureMirrorTask(t, "set", "--root", root, "S1011", "done"); err == nil || !strings.Contains(err.Error(), "定期タスクのタスクの状態は") {
		t.Fatalf("set done: %v", err)
	}
	out, _, err = captureMirrorTask(t, "lint", "--root", root, "S1011")
	if err != nil || strings.Contains(out, "再開条件") || strings.Contains(out, "置くファイルではありません") {
		t.Fatalf("lint = %q, %v", out, err)
	}
	out, _, err = captureMirrorTask(t, "list", "--root", root)
	if err != nil || strings.Contains(out, "S1011") {
		t.Fatalf("list = %q, %v", out, err)
	}
	out, _, err = captureMirrorTask(t, "log", "--root", root, "S1011")
	if err != nil || !strings.Contains(out, "定期タスクのタスクを作りました。") {
		t.Fatalf("log = %q, %v", out, err)
	}
}
