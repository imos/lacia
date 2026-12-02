package schedule

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/imos/lacia-system/internal/routine"
)

func TestOfflineClusterReportIsAcceptedWithActualTimeOnce(t *testing.T) {
	d, _, _ := setupDispatch(t)
	now := time.Date(2026, 12, 1, 14, 0, 0, 0, clusterCheckLocation)
	at := LocalClusterCheckAt(now)
	job := Job{ID: "S1020", Name: "S1020", LegacyName: "custom-probe", To: "local-codex", Enabled: true, Daily: "09:00", Profile: "cluster-read", CheckResult: true,
		CheckScopes: []string{"cluster:site-a/auth", "cluster:site-b/auth", "cluster:site-c/auth"}, Slot: at}
	id, claim := LocalClusterCheckID(job, at), strings.Repeat("a", 32)
	if id != requestID(job.OccurrenceName(), at.Format(slotLayout)) {
		t.Fatalf("unexpected occurrence ID %s", id)
	}
	if err := d.Enqueue(id, job, "probe", at); err != nil {
		t.Fatal(err)
	}
	if err := d.Start("desk", id, claim, now); err != nil {
		t.Fatal(err)
	}
	actual := at.Add(24 * time.Second)
	report := routine.Result{Version: 1, CheckStatus: "complete", Summary: "3拠点に接続しました。"}
	for _, scope := range job.CheckScopes {
		report.Checks = append(report.Checks, routine.Check{Scope: scope, Status: "verified"})
	}
	finish := FinishRequest{Claim: claim, Result: Result{Settled: true, Started: actual, Finished: actual.Add(time.Minute)}, LocalReport: &report}
	if err := d.FinishWorker("other", id, finish); err == nil {
		t.Fatal("unassigned device's report accepted")
	}
	finish.Result.Started = actual.Add(-24 * time.Hour)
	if err := d.FinishWorker("desk", id, finish); err == nil {
		t.Fatal("report from a different day accepted")
	}
	finish.Result.Started = actual
	for range 2 {
		if err := d.FinishWorker("desk", id, finish); err != nil {
			t.Fatal(err)
		}
	}
	got, _ := d.Get(id)
	if got.Status != Completed || got.Report == nil || got.Report.RunID != id || !got.Result.Started.Equal(actual) || !got.Started.Equal(actual) {
		t.Fatalf("delayed completion: %+v", got)
	}
}

func TestWorkerPreparesBeforeAvailabilityAndReplaysPreparedReport(t *testing.T) {
	d, secret, _ := setupDispatch(t)
	now := time.Now()
	at := LocalClusterCheckAt(now)
	actual := at.Add(time.Minute)
	if now.Before(actual) {
		// Use a fixed completed occurrence even if this runs before 09:01.
		at = at.Add(-24 * time.Hour)
		actual = at.Add(time.Minute)
	}
	scopes := []string{"cluster:site-a/auth", "cluster:site-b/auth", "cluster:site-c/auth"}
	job := Job{ID: "S1020", Name: "S1020", LegacyName: "custom-probe", To: "local-codex", Enabled: true, Daily: "09:00", Profile: "cluster-read", CheckResult: true, CheckScopes: scopes, Slot: at}
	id := LocalClusterCheckID(job, at)
	if err := d.Enqueue(id, job, "probe", at); err != nil {
		t.Fatal(err)
	}
	drop := true
	server := workerServer(t, d, &drop)
	defer server.Close()
	available, prepared := false, false
	config := WorkerConfig{URL: server.URL, Device: "desk", SecretFile: secret, Root: t.TempDir()}
	w := &Worker{
		Config: config, State: stateFile(t, filepath.Join(t.TempDir(), "worker.json")),
		Available:     func() bool { return available },
		SelectProfile: func(Execution) (string, string, error) { return "cluster-read", "", nil },
		PrepareLocal:  func(context.Context) error { prepared = true; return nil },
		LocalResult: func(e Execution) (Result, *routine.Result, error) {
			if !prepared || e.ID != id {
				t.Fatal("returned result for the wrong execution")
			}
			report := &routine.Result{Version: 1, CheckStatus: "complete"}
			for _, scope := range scopes {
				report.Checks = append(report.Checks, routine.Check{Scope: scope, Status: "verified"})
			}
			return Result{Settled: true, Started: actual, Finished: actual}, report, nil
		},
		RunConversation: func(context.Context, Execution, string) (string, error) {
			t.Error("a recorded check must not be repeated in a conversation")
			return "", nil
		},
	}
	ctx := context.Background()
	if err := w.Tick(ctx); err == nil || !prepared {
		t.Fatalf("expected a completed local check and disconnected transport: %v", err)
	}
	available = true
	if err := w.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if err := w.Tick(ctx); err == nil {
		t.Fatal("the response should be lost")
	}
	restarted := &Worker{Config: config, State: w.State, Available: w.Available, SelectProfile: w.SelectProfile, RunConversation: w.RunConversation}
	if err := restarted.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	result, _ := d.Get(id)
	if result.Status != Completed || result.Report == nil || !result.Started.Equal(actual) {
		t.Fatalf("unexpected run result: %+v", result)
	}
}

func TestRejectedOfflineReportDoesNotBlockOtherRuns(t *testing.T) {
	d, secret, _ := setupDispatch(t)
	now := time.Now()
	at := LocalClusterCheckAt(now.Add(-24 * time.Hour))
	scopes := []string{"cluster:site-a/auth", "cluster:site-b/auth", "cluster:site-c/auth"}
	job := Job{ID: "S1020", Name: "S1020", LegacyName: "custom-probe", To: "local-codex", Enabled: true, Daily: "09:00", Profile: "cluster-read", CheckResult: true, CheckScopes: scopes, Slot: at}
	id := LocalClusterCheckID(job, at)
	if err := d.Enqueue(id, job, "probe", at); err != nil {
		t.Fatal(err)
	}
	drop := false
	server := workerServer(t, d, &drop)
	defer server.Close()
	w := &Worker{
		Config:        WorkerConfig{URL: server.URL, Device: "desk", SecretFile: secret, Root: t.TempDir()},
		State:         stateFile(t, filepath.Join(t.TempDir(), "worker.json")),
		SelectProfile: func(e Execution) (string, string, error) { return e.Job.Profile, "", nil },
		LocalResult: func(e Execution) (Result, *routine.Result, error) {
			if e.ID != id {
				return Result{}, nil, nil
			}
			// The receipt cannot be accepted with a timestamp from another day.
			report := &routine.Result{CheckStatus: "complete"}
			for _, scope := range scopes {
				report.Checks = append(report.Checks, routine.Check{Scope: scope, Status: "verified"})
			}
			return Result{Settled: true, Started: at.Add(-24 * time.Hour), Finished: at}, report, nil
		},
		RunConversation: func(context.Context, Execution, string) (string, error) { return "報告はありません。", nil },
	}
	ctx := context.Background()
	if err := w.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if err := d.Enqueue("another", testRemoteJob(), "another", now); err != nil {
		t.Fatal(err)
	}
	if err := w.Tick(ctx); err != nil {
		t.Fatalf("a rejected local report blocked the next poll: %v", err)
	}
	for range 2 {
		w.active.Wait()
		if err := w.Tick(ctx); err != nil {
			t.Fatal(err)
		}
	}
	rejected, _ := d.Get(id)
	another, _ := d.Get("another")
	if rejected.Status != Completed || !rejected.Result.Failed || rejected.Report != nil || another.Status != Completed || another.Result.Failed {
		t.Fatalf("rejected status %s, subsequent run %s", rejected.Status, another.Status)
	}
}
