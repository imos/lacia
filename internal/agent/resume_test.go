package agent

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/imos/lacia-system/internal/agentcli"
	"github.com/imos/lacia-system/internal/fakecmd"
	"github.com/imos/lacia-system/internal/handover"
)

func TestRestartedWatcherUsesTheReservedLaunchProfile(t *testing.T) {
	t.Setenv("CODEX_THREAD_ID", "old-thread")
	t.Setenv("GORACE", "atexit_sleep_ms=0")
	dir := t.TempDir()
	fakecmd.Install(t, dir, "fixture")
	other := agentcli.Login{Profile: "codex-personal", Name: "personal", Home: dir, Command: []string{"fixture", "--personal"}}
	work := agentcli.Login{Profile: "codex-work", Name: "work", Home: dir, Command: []string{"fixture", "--work"}, Unattended: true}
	old := &Watcher{Host: "mac", Dir: dir, LoginRevision: "original", Path: []string{dir}}
	_, profile, home := old.launchProfile(agentcli.Codex, work)
	item := handover.Handover{ID: "Hresume", TaskID: "T1001", Next: "local-codex", State: handover.Queued,
		Resume: &handover.Resumption{Host: "mac", Profile: profile, Home: home}, Then: "履歴と成果物を読んで、残りを進めてください。"}
	reports := make(chan map[string]any, 3)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET /api/waits":
			json.NewEncoder(w).Encode([]any{})
		case "GET /api/handovers":
			json.NewEncoder(w).Encode([]handover.Handover{item})
		case "PATCH /api/handovers/Hresume":
			var fields map[string]any
			json.NewDecoder(r.Body).Decode(&fields)
			reports <- fields
			json.NewEncoder(w).Encode(item)
		default:
			t.Errorf("unexpected call: %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	w := &Watcher{Host: "mac", Dir: dir, Logins: codexLogins(other, work), LoginRevision: "modified",
		Base: func() string { return srv.URL }, Client: srv.Client(), Path: []string{dir}}
	ctx := context.Background()
	w.Tick(ctx)
	if len(reports) != 0 {
		t.Fatal("changed profile fell back to the default login")
	}
	w.LoginRevision, w.Host = "original", "another-mac"
	w.Tick(ctx)
	if len(reports) != 0 {
		t.Fatal("another Mac started the reserved work")
	}
	w.Host = "mac"
	w.Tick(ctx)
	waitForDelivery(t, w, item.ID)
	w.Stop()
	if len(reports) != 3 {
		t.Fatalf("reports = %d, want reservation, delivery, and exit", len(reports))
	}
	start, via, end := <-reports, <-reports, <-reports
	if start["launch_profile"] != profile || start["attempt"] == "" || start["attempt"] != end["attempt"] ||
		end["launch_profile"] != profile || via["via"] == "" || end["end"] != float64(0) {
		t.Fatalf("start=%v, via=%v, end=%v", start, via, end)
	}
	got, err := os.ReadFile(filepath.Join(dir, "actual-args"))
	if err != nil || !strings.Contains(string(got), "--work\x00") || !strings.Contains(string(got), "--dangerously-bypass-approvals-and-sandbox\x00") ||
		strings.Contains(string(got), "--personal") {
		t.Fatalf("resume arguments = %q, %v", got, err)
	}
	got, err = os.ReadFile(filepath.Join(dir, "actual-message"))
	if err != nil || !strings.Contains(string(got), "lacia wait ack Hresume") || !strings.Contains(string(got), item.Then) {
		t.Fatalf("resume prompt = %q, %v", got, err)
	}
}

func TestWorkerRestartReportsExitOnlyAfterTheAcknowledgedProcessDisappears(t *testing.T) {
	dir := t.TempDir()
	var alivePID = 49
	h := handover.Handover{ID: "Hresume", TaskID: "T1001", Next: "local-codex", State: handover.Acked,
		Runner: "mac", Attempt: "reservation", AckedKey: "session", AckedLaunch: true, AckedHome: "home"}
	var reports atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET /api/handovers/Hresume":
			json.NewEncoder(w).Encode(h)
		case "GET /api/sessions":
			json.NewEncoder(w).Encode([]any{map[string]any{"key": "session", "caller": map[string]any{
				"host": "mac", "place": "local", "dir": dir, "agents": []any{
					map[string]any{"kind": "codex", "pid": 49, "session": "thread"},
				},
			}}})
		case "PATCH /api/handovers/Hresume":
			var end struct {
				End            *int
				Attempt        string
				ExitUnobserved bool `json:"exit_unobserved"`
			}
			json.NewDecoder(r.Body).Decode(&end)
			if end.End == nil || *end.End != -1 || end.Attempt != h.Attempt || !end.ExitUnobserved {
				t.Errorf("uncertain exit: %+v", end)
			}
			reports.Add(1)
			json.NewEncoder(w).Encode(h)
		default:
			t.Errorf("unexpected call: %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	w := &Watcher{Host: "mac", Dir: dir, Base: func() string { return srv.URL }, Client: srv.Client(),
		Alive: func(pid int) bool { return pid == alivePID }, Logs: testDir(t, dir)}
	a := deliveryAttempt{Token: h.Attempt, Dispatching: true, LaunchProfile: "profile", LaunchHome: "home", PID: 41}
	if err := w.saveDelivery(h.ID, a); err != nil {
		t.Fatal(err)
	}
	w.retryDeliveryReports(context.Background(), nil)
	if reports.Load() != 0 {
		t.Fatal("reported an exit while the receiving process was alive")
	}
	alivePID = 0
	w.retryDeliveryReports(context.Background(), nil)
	w.retryDeliveryReports(context.Background(), nil)
	if reports.Load() != 1 || w.delivery(h.ID).Token != "" {
		t.Fatalf("reports=%d; journal=%+v", reports.Load(), w.delivery(h.ID))
	}
}

func TestResumeJournalKeepsItsExitWhileTheServerIsRolledBack(t *testing.T) {
	var compatible atomic.Bool
	var reports atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "PATCH" || r.URL.Path != "/api/handovers/Hresume" {
			t.Errorf("unexpected call: %s %s", r.Method, r.URL.Path)
		}
		if !compatible.Load() {
			http.NotFound(w, r)
			return
		}
		reports.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	w := &Watcher{Base: func() string { return srv.URL }, Client: srv.Client(), Logs: testDir(t, t.TempDir())}
	exit := 0
	a := deliveryAttempt{Resume: true, Dispatching: true, Token: "resume-reservation", Via: "started", End: &exit}
	if err := w.saveDelivery("Hresume", a); err != nil {
		t.Fatal(err)
	}
	w.retryDeliveryReports(context.Background(), nil)
	if saved := w.delivery("Hresume"); saved.End == nil || saved.Token != a.Token || saved.Via == "" {
		t.Fatalf("discarded the exit during rollback: %+v", saved)
	}
	restored, ok := w.currentDelivery(handover.Handover{ID: "Hresume", State: handover.Queued, Resume: &handover.Resumption{}})
	if !ok || !restored.Dispatching || restored.Token != a.Token {
		t.Fatalf("an uncertain launch may be repeated: %+v", restored)
	}
	compatible.Store(true)
	w.retryDeliveryReports(context.Background(), nil)
	if saved := w.delivery("Hresume"); saved.Token != "" || reports.Load() != 2 {
		t.Fatalf("failed to report delivery and exit after restore: %+v reports=%d", saved, reports.Load())
	}
}
