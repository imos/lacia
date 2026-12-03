package web

import (
	"context"
	"strings"
	"testing"

	"github.com/imos/lacia-system/internal/agentcli"
	"github.com/imos/lacia-system/internal/request"
)

func TestRequestResultAppearsOnTaskPage(t *testing.T) {
	store, _ := setup(t)
	q, err := request.Open(testDir(t, t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	h, err := (&Server{Store: store, Requests: q}).Handler()
	if err != nil {
		t.Fatal(err)
	}
	parent, _, _ := q.Add(request.Request{ID: "original-answer", TaskID: "T1002", Text: "ここを確かめてください。", StatusPolicy: request.KeepStatus})
	child, _, _ := q.Add(request.Request{ID: "child-answer", Kind: request.System, Source: "Codex", TaskID: parent.TaskID, ParentID: parent.ID, Text: "終了しました。"})
	q.Add(request.Request{ID: "other-answer", TaskID: parent.TaskID, Text: "別の依頼です。"})
	answer := map[string]string{
		parent.ID:      "[lacia-start]\nこれから確かめます。",
		child.ID:       "[lacia-result]\n手順を確かめました。 [記録](/tasks/T1002)",
		"other-answer": "この場で分かりました。",
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	q.Finished = func(r request.Request) {
		if r.ID == parent.ID {
			_, body, _ := get(t, h, "/tasks/"+parent.TaskID)
			if !strings.Contains(body, "着手のお知らせ・作業中") || strings.Contains(body, "結果あり") {
				t.Errorf("start shown as result: %s", body)
			}
		}
		if r.ID == child.ID {
			cancel()
		}
	}
	q.Work(ctx, false, func(ctx context.Context, _ string) (string, string, error) {
		return answer[request.Current(ctx).ID], "", nil
	}, nil)

	status, body, _ := get(t, h, "/tasks/"+parent.TaskID)
	if status != 200 || strings.Contains(body, "[lacia-") || strings.Contains(body, `href="/requests`) {
		t.Fatalf("task page: %d %s", status, body)
	}
	for _, want := range []string{"結果あり", "これから確かめます。", "結果の返事", "手順を確かめました。", `href="/tasks/T1002"`} {
		if !strings.Contains(body, want) {
			t.Errorf("the task page is missing %q", want)
		}
	}
	_, body, _ = get(t, h, "/api/requests/other-answer")
	if strings.Contains(body, "手順を確かめました。") {
		t.Error("result recorded on another request about the same task")
	}
}

func TestOpeningAppearsOnTaskPageAndChat(t *testing.T) {
	store, _ := setup(t)
	q, err := request.Open(testDir(t, t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	h, err := (&Server{Store: store, Requests: q}).Handler()
	if err != nil {
		t.Fatal(err)
	}
	q.Add(request.Request{ID: "web-opening", Source: "Web", TaskID: "T1002", ReplyTo: request.Chat, Text: "完了にしてください。"})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	q.Finished = func(request.Request) { cancel() }
	q.Work(ctx, false, func(ctx context.Context, _ string) (string, string, error) {
		agentcli.Interim(ctx)("T1002を完了にする作業を任せます。")
		for _, path := range []string{"/tasks/T1002", "/chat/feed"} {
			if _, body, _ := get(t, h, path); !strings.Contains(body, "取りかかること") || !strings.Contains(body, "T1002を完了にする作業を任せます。") {
				t.Errorf("%s lacks the opening while running: %s", path, body)
			}
		}
		return "[lacia-start]\n完了にする作業を進めます。", "", nil
	}, nil)
}
