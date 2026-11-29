package web

import (
	"context"
	"strings"
	"testing"

	"github.com/imos/lacia/internal/request"
)

func TestRequestResultAppearsOnOriginalPage(t *testing.T) {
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
			_, body, _ := get(t, h, "/requests/"+parent.ID)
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

	for url, expected := range map[string][]string{
		"/requests":              {"結果あり", "記録", "これから確かめます。", "作業のお知らせ（1件）"},
		"/requests/" + parent.ID: {"結果の返事", "これから確かめます。", "手順を確かめました。", "href=\"/requests/child-answer\"", "href=\"/tasks/T1002\""},
		"/requests/" + child.ID:  {"href=\"/requests/original-answer\"", "元の依頼と結果"},
		"/tasks/T1002":           {"結果の返事を読む", "href=\"/requests/original-answer\""},
	} {
		status, body, _ := get(t, h, url)
		if status != 200 || strings.Contains(body, "[lacia-") {
			t.Fatalf("%s: %d %s", url, status, body)
		}
		for _, want := range expected {
			if !strings.Contains(body, want) {
				t.Errorf("%s missing %s", url, want)
			}
		}
	}
	_, body, _ := get(t, h, "/requests/other-answer")
	if strings.Contains(body, "手順を確かめました。") {
		t.Error("result shown on another request about the same task")
	}
}
