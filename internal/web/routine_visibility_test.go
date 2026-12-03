package web

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/imos/lacia-system/internal/request"
	"github.com/imos/lacia-system/internal/routine"
	"github.com/imos/lacia-system/internal/schedule"
	"github.com/imos/lacia-system/internal/task"
)

func TestRoutineRequestsAndHistoryUseFinishedResults(t *testing.T) {
	s, h := setupRoutine(t)
	q, err := request.Open(testDir(t, t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	s.Requests = q
	if _, err := s.Store.WriteDoc("S1001", task.TaskFile, routineTaskBody, "テスト"); err != nil {
		t.Fatal(err)
	}

	at := time.Now().Add(-time.Minute)
	willResolve := task.RoutineAction{Key: "matter:quota", Revision: "1", Text: "現在の上限を変えます。", Owner: true}
	keep := task.RoutineAction{Key: "matter:other", Revision: "1", Text: "別の用件を確かめます。", Owner: true}
	if _, err := s.Store.MergeRoutineActions("S1001", task.RoutineObservation{At: at, Actions: []task.RoutineAction{willResolve, keep}}); err != nil {
		t.Fatal(err)
	}
	var detail task.Detail
	if code, raw, _ := get(t, h, "/api/tasks/S1001?detail=1"); code != http.StatusOK ||
		json.Unmarshal([]byte(raw), &detail) != nil || len(detail.RoutineMatters) != 2 {
		t.Fatalf("current matters: %d %v", code, detail.RoutineMatters)
	}
	var token string
	for _, matter := range detail.RoutineMatters {
		if matter.Key == willResolve.Key {
			token = matter.Token
		}
	}
	if token == "" {
		t.Fatal("the quota matter has no token")
	}

	old := request.Request{ID: "old-routine-request", TaskID: "S1001", Sender: "local-codex", Text: "古い設定の依頼です。"}
	if _, _, err := q.Add(old); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	q.Finished = func(request.Request) { cancel() }
	q.Work(ctx, false, func(context.Context, string) (string, string, error) {
		return "古い依頼を終えました。", "", nil
	}, nil)

	for _, req := range []request.Request{
		{ID: "direct-routine-request", TaskID: "S1001", Text: "新しい設定の依頼です。"},
		{ID: "delegated-routine-request", TaskID: "S1001", Text: "作業を任せる依頼です。"},
		{ID: "child-routine-progress", Kind: request.System, TaskID: "S1001", ParentID: "delegated-routine-request", Source: "Codex", Text: "内部用の途中経過です。"},
		{ID: "child-routine-result", Kind: request.System, TaskID: "S1001", ParentID: "delegated-routine-request", Source: "Codex", Text: "内部用の結果通知です。"},
	} {
		if _, _, err := q.Add(req); err != nil {
			t.Fatal(err)
		}
	}
	answer := map[string]string{
		"direct-routine-request":    "設定を保存しました。控えもあります。",
		"delegated-routine-request": "[lacia-start]\n確認を始めました。",
		"child-routine-progress":    "[lacia-progress]\n設定を調べています。",
		"child-routine-result":      "[lacia-result]\n最終結果を確かめました。",
	}
	seen := 0
	ctx, cancel = context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	q.Finished = func(r request.Request) {
		s.FinishRoutineRequest(r)
		s.FinishRoutineRequest(r)
		seen++
		if seen == len(answer) {
			cancel()
		}
	}
	q.Work(ctx, false, func(ctx context.Context, prompt string) (string, string, error) {
		id := request.Current(ctx).ID
		if id == "direct-routine-request" {
			if !strings.Contains(prompt, "lacia task matters S1001") {
				t.Error("routine request did not ask the worker to record resolutions")
			}
			for i := range 2 {
				req := httptest.NewRequest(http.MethodPost, "/api/tasks/S1001", strings.NewReader(`{"resolve_matters":["`+token+`"]}`))
				rec := httptest.NewRecorder()
				h.ServeHTTP(rec, req)
				want := []string{`"changed":true`, `"changed":false`}[i]
				if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), want) {
					t.Errorf("resolve %d: %d %s", i, rec.Code, rec.Body.String())
				}
			}
		}
		return answer[id], "", nil
	}, nil)
	if _, err := s.Store.MergeRoutineActions("S1001", task.RoutineObservation{At: time.Now().Add(time.Minute), Actions: []task.RoutineAction{willResolve}}); err != nil {
		t.Fatal(err)
	}
	code, body, _ := get(t, h, "/routines/S1001")
	if strings.Contains(body, willResolve.Text) || !strings.Contains(body, keep.Text) {
		t.Fatal("the page does not match the remaining matters")
	}
	if at := sectionOrder(t, body, "用件への対応", "依頼と返事"); !ascending(at) {
		t.Fatalf("section order = %v", at)
	}
	for _, expected := range []string{"依頼と返事", "local-codex", "古い依頼を終えました。", "設定を保存しました。控えもあります。", "最終結果を確かめました。"} {
		if code != http.StatusOK || !strings.Contains(body, expected) {
			t.Errorf("routine page (%d) lacks %q", code, expected)
		}
	}
	for _, unexpected := range []string{"内部用の", `action="/requests"`, "[lacia-"} {
		if strings.Contains(body, unexpected) {
			t.Errorf("routine page shows %q", unexpected)
		}
	}
	lines, err := task.ReadEvents(filepath.Join(s.Store.Root(), "areas/work/routines/S1001", task.HistoryFile))
	if err != nil {
		t.Fatal(err)
	}
	results := map[string][]string{}
	for _, line := range lines {
		if e := line.Event; e.Action == "request-result" {
			results[e.Request] = append(results[e.Request], e.Text)
		}
	}
	for id, want := range map[string]string{
		"direct-routine-request":    "依頼が済みました。設定を保存しました。",
		"delegated-routine-request": "依頼が済みました。最終結果を確かめました。",
	} {
		if texts := results[id]; len(texts) != 1 || texts[0] != want {
			t.Errorf("%s has results %v, want one %q", id, texts, want)
		}
	}
	if len(results) != 2 {
		t.Errorf("unrelated or old results were added: %v", results)
	}
}

func TestRoutineVisibilityUsesIndependentStatesAndPastHandoffs(t *testing.T) {
	s, h := setupRoutine(t)
	s.RoutineActions = true
	now := time.Date(2026, 11, 30, 10, 1, 0, 0, s.Store.Location())
	s.Now = func() time.Time { return now }
	job := schedule.Job{ID: "S1001", Name: "S1001", Area: "work", Title: "GitHubの確認", Enabled: true, Daily: "10:00", Slot: now.Add(-time.Minute)}
	s.Schedules = func() ([]schedule.Job, map[string]string) { return []schedule.Job{job}, nil }
	root := s.Store.Root()
	routinePath := filepath.Join(root, "areas/work/routines/S1001")
	if err := os.WriteFile(filepath.Join(routinePath, task.TaskFile), []byte("---\nid: S1001\nstatus: doing\ncreated: 2026-11-30\n---\n\n用件を調べています。\n"), 0644); err != nil {
		t.Fatal(err)
	}
	open, err := s.Store.Create(task.NewTask{Area: "work", Title: "引き継いだ未完了の用件", Status: task.Doing})
	if err != nil {
		t.Fatal(err)
	}
	closed, err := s.Store.Create(task.NewTask{Area: "work", Title: "完了済みの用件", Status: task.Done})
	if err != nil {
		t.Fatal(err)
	}
	writeRun := func(at time.Time, handoffs ...routine.Handoff) {
		t.Helper()
		dir := filepath.Join(routinePath, "runs", at.Format("2006-01"))
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
		data, err := json.Marshal(schedule.Run{At: at, Outcome: schedule.RunDone, Handoffs: handoffs})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "runs.jsonl"), append(data, '\n'), 0644); err != nil {
			t.Fatal(err)
		}
	}
	writeRun(now.AddDate(0, -5, 0), routine.Handoff{TaskID: open.ID}, routine.Handoff{TaskID: closed.ID})
	writeRun(now.AddDate(0, 0, -1))

	routing, err := schedule.LoadRouting("", root, "work", "codex", "codex")
	if err != nil {
		t.Fatal(err)
	}
	dispatch, err := schedule.OpenDispatch(stateFile(t, filepath.Join(t.TempDir(), "dispatch.json")), routing)
	if err != nil {
		t.Fatal(err)
	}
	s.ScheduleDispatch = dispatch
	if err := dispatch.Enqueue("test-run", job, "", now); err != nil {
		t.Fatal(err)
	}
	code, body, _ := get(t, h, "/routines")
	if code != http.StatusOK || !strings.Contains(body, "順番を待っています") {
		t.Fatalf("routine list has no queued run: %d", code)
	}
	if err := dispatch.SyncLocal("test-run", request.Running, schedule.Result{Started: now}); err != nil {
		t.Fatal(err)
	}
	for url, expected := range map[string][]string{
		"/routines":       {"設定", "レイシアが対応中", "実行中（10:00の回）", "前回は11月29日10:01の回", "次の予定は12月1日10:00"},
		"/routines/S1001": {"引き継いだタスク", open.Title, "用件への対応", "実行中（10:00の回）"},
		"/":               {"S1001から", "実行中（10:00の回）", "用件に対応中"},
		"/tasks":          {"S1001から"},
	} {
		code, body, _ = get(t, h, url)
		for _, want := range expected {
			if code != http.StatusOK || !strings.Contains(body, want) {
				t.Errorf("%s (%d) lacks %q", url, code, want)
			}
		}
		switch url {
		case "/":
			if strings.Count(body, `class="id" href="/routines/S1001"`) != 1 {
				t.Error("home repeats the same routine")
			}
		case "/routines/S1001":
			if strings.Contains(body, closed.Title) {
				t.Error("routine overview includes a closed handoff")
			}
		}
	}
	if err := dispatch.SyncLocal("test-run", request.Done, schedule.Result{Settled: true, Started: now, Finished: now}); err != nil {
		t.Fatal(err)
	}
	_, body, _ = get(t, h, "/")
	if strings.Contains(body, "実行中（10:00の回）") || !strings.Contains(body, "用件に対応中") {
		t.Error("home should only show the ongoing matter after the run finishes")
	}
}

func TestHomeLimitsRunningRoutinesAndIgnoresDeviceRequests(t *testing.T) {
	s, h := setupRoutine(t)
	now := time.Date(2026, 11, 30, 10, 0, 0, 0, s.Store.Location())
	s.Now = func() time.Time { return now }
	s.RoutineActions = true
	root := s.Store.Root()
	state := t.TempDir()
	deviceKey := filepath.Join(state, "device.key")
	if err := os.WriteFile(deviceKey, []byte(strings.Repeat("a", 40)), 0600); err != nil {
		t.Fatal(err)
	}
	keyPath, _ := json.Marshal(deviceKey)
	routing, err := schedule.LoadRouting(`{"local":{"device":"desk","secret_file":`+string(keyPath)+`}}`, root, "work", "codex", "codex")
	if err != nil {
		t.Fatal(err)
	}
	dispatch, err := schedule.OpenDispatch(stateFile(t, filepath.Join(state, "dispatch.json")), routing)
	if err != nil {
		t.Fatal(err)
	}
	s.ScheduleDispatch = dispatch
	var jobs []schedule.Job
	claim := strings.Repeat("c", 32)
	for _, id := range []string{"S1001", "S1002", "S1003", "S1004", "S1005", "S1006"} {
		job := schedule.Job{ID: id, Name: id, Area: "work", Title: "端末で確かめる", Enabled: true, Slot: now, To: "local-codex"}
		jobs = append(jobs, job)
		if err := dispatch.Enqueue("run-"+id, job, "", now); err != nil {
			t.Fatal(err)
		}
		// S1006 only has a queued run.
		if id != "S1006" {
			if err := dispatch.Start("desk", "run-"+id, claim, now); err != nil {
				t.Fatal(err)
			}
		}
	}
	s.Schedules = func() ([]schedule.Job, map[string]string) { return jobs, nil }
	if _, err := dispatch.EnqueueRequest("device-chat-only", "chat-only", "local-codex", "", "", schedule.OwnerInput{}, now); err != nil {
		t.Fatal(err)
	}
	if err := dispatch.Start("desk", "device-chat-only", claim, now); err != nil {
		t.Fatal(err)
	}
	code, body, _ := get(t, h, "/")
	if code != http.StatusOK || strings.Count(body, "実行中（10:00の回）") != 4 ||
		!strings.Contains(body, "ほかに実行中の定期タスクが1件あります") || strings.Contains(body, "S1006") {
		t.Errorf("home did not show four running routines and one remaining, or showed a queued run (%d)", code)
	}
}
