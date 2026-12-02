package web

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/imos/lacia-system/internal/caller"
	"github.com/imos/lacia-system/internal/task"
)

func postTask(h http.Handler, who caller.Caller, id, body string) (int, string) {
	req := httptest.NewRequest("POST", "/api/tasks/"+id, strings.NewReader(body))
	req.Header.Set(caller.Header, who.Encode())
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec.Code, rec.Body.String()
}

func TestRoundsOverTheAPIAndOnThePage(t *testing.T) {
	store, _ := setup(t)
	h, err := (&Server{Store: store, Version: "test"}).Handler()
	if err != nil {
		t.Fatal(err)
	}
	codex := caller.Caller{Place: "work", Host: "example-pod", Agents: []caller.Agent{{Kind: caller.Codex, PID: 10, Session: "thread-1"}}}
	body := func(report, items string) string {
		return "## ひとことで\n\n経緯を表示するタスクです。\n\n## 次にすること\n\nオーナーさん、結果を読みましたら、お知らせください。\n\n## 今回したこと\n\n" + report + "\n\n## いまの状況\n\n**残っていること**\n\n" + items + "\n"
	}
	step := func(want int, in string, contains ...string) {
		t.Helper()
		code, out := postTask(h, codex, "T1002", in)
		if code != want {
			t.Fatalf("%s: %d %s", in, code, out)
		}
		for _, text := range contains {
			if !strings.Contains(out, text) {
				t.Errorf("%s: %q is not in %s", in, text, out)
			}
		}
	}
	save := func(text string, contains ...string) {
		t.Helper()
		code, out := putDoc(h, codex, "/api/tasks/T1002/doc?name=task.md", text)
		if code != 200 {
			t.Fatalf("%d %v", code, out)
		}
		for _, want := range contains {
			found := false
			for _, line := range out["advice"].([]any) {
				found = found || strings.Contains(line.(string), want)
			}
			if !found {
				t.Errorf("no advice with %q: %v", want, out["advice"])
			}
		}
	}
	first := "2026-11-12にいただいたご依頼を受け、調べました。\n\n- 1つ目です。\n- 2つ目です。\n- 3つ目です。"
	step(200, `{"status":"doing"}`, `"begins":true`)
	save(body(first, "- [ ] 直す\n- [ ] 反映する"))
	step(200, `{"check":"反映"}`, `"marked":"反映する"`)
	step(400, `{"check":"ない項目"}`, "直す")
	save(body(first, "- [x] 反映する"), "- [ ] 直す")
	step(200, `{"status":"review"}`, `"begins":false`)
	step(200, `{"status":"doing"}`, `"begins":true`, `- [ ] 直す`)
	save(body(first+"\n- 4つ目です。", "- [ ] 直す"))
	step(http.StatusConflict, `{"status":"review"}`, "4行残っています")
	step(http.StatusConflict, `{"status":"review"}`, "4行残っています")
	if code, page, _ := get(t, h, "/tasks/T1002"); code != 200 || strings.Contains(page, "直っていないまま") {
		t.Errorf("the notice is shown while the round goes on (%d)", code)
	}
	step(200, `{"status":"review"}`)
	code, page, _ := get(t, h, "/tasks/T1002")
	for _, want := range []string{"これまでの経緯", "2026-11-12にいただいたご依頼を受け、調べました。", "この回に本文から消えた項目", "- [ ] 直す", "このときの本文", "「今回したこと」が直っていないまま、状態を変えました。"} {
		if code != 200 || !strings.Contains(page, want) {
			t.Errorf("the page lacks %q (%d)", want, code)
		}
	}
}

func TestOlderRoundsAreFolded(t *testing.T) {
	rounds := make([]task.Round, shownRounds+2)
	older, recent := roundViews(rounds, "areas/work/tasks/2026-11/T1001", task.JST)
	if len(older) != 2 || len(recent) != shownRounds {
		t.Errorf("%d older, %d shown", len(older), len(recent))
	}
	if older, recent = roundViews(rounds[:1], "", task.JST); len(older) != 0 || len(recent) != 1 {
		t.Errorf("%d older, %d shown", len(older), len(recent))
	}
}
