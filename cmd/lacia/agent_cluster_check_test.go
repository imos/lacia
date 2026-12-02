package main

import (
	"context"
	"testing"
	"time"

	"github.com/imos/lacia-system/internal/agent"
	"github.com/imos/lacia-system/internal/effect/disk"
	"github.com/imos/lacia-system/internal/schedule"
)

func TestClusterMorningCheckUsesSameDayAndRetainsActualTimes(t *testing.T) {
	dir, err := disk.OpenTools(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	now := time.Date(2026, 12, 1, 8, 59, 0, 0, time.FixedZone("JST", 9*60*60))
	targets := []clusterCheckTarget{
		{Scope: "cluster:site-a/auth", Context: "context-a", Namespace: "namespace-a"},
		{Scope: "cluster:site-b/auth", Context: "context-b", Namespace: "namespace-b"},
		{Scope: "cluster:site-c/auth", Context: "context-c", Namespace: "namespace-c"},
	}
	job := schedule.Job{ID: "S1020", Name: "S1020", LegacyName: "custom-probe", Enabled: true, Daily: "09:00",
		To: "local-codex", Profile: "cluster-read", CheckResult: true,
		CheckScopes: []string{targets[0].Scope, targets[1].Scope, targets[2].Scope}}
	config := clusterCheckConfig{Routine: job.ID, Targets: targets}
	checked := 0
	c := clusterCheck{files: dir, config: config, now: func() time.Time { return now },
		jobs: func() []schedule.Job { return []schedule.Job{job} },
		probe: func(_ context.Context, name, ns string) agent.ConnectionFailure {
			if target := targets[checked]; target.Context != name || target.Namespace != ns {
				t.Fatalf("unexpected probe target %s/%s", name, ns)
			}
			checked++
			if name == "context-c" {
				return agent.RefreshRejected
			}
			return ""
		}}
	ctx := context.Background()
	if err := c.prepare(ctx); err != nil || checked != 0 {
		t.Fatalf("pre-morning: checked %d: %v", checked, err)
	}
	now = now.Add(3 * time.Hour)
	for range 2 {
		if err := c.prepare(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if checked != 3 {
		t.Fatalf("checked %d times", checked)
	}
	job.Slot = schedule.LocalClusterCheckAt(now)
	id := schedule.LocalClusterCheckID(job, job.Slot)
	result, report, err := c.load(schedule.Execution{ID: id, Job: job})
	if err != nil || report == nil || report.CheckStatus != "partial" || !result.Started.Equal(now) || report.Checks[2].Reason != string(agent.RefreshRejected) {
		t.Fatalf("saved result = %+v, report = %+v: %v", result, report, err)
	}
	job.Slot = schedule.LocalClusterCheckAt(now.Add(24 * time.Hour))
	next := schedule.LocalClusterCheckID(job, job.Slot)
	if _, report, err := c.load(schedule.Execution{ID: next, Job: job}); err != nil || report != nil {
		t.Fatalf("reported the wrong day: %+v, %v", report, err)
	}
	mismatched := config
	mismatched.Routine = "S1021"
	if mismatched.matches(job) {
		t.Fatal("a different routine matched")
	}
	mismatched = config
	mismatched.Targets = append([]clusterCheckTarget(nil), config.Targets...)
	mismatched.Targets[0].Scope = mismatched.Targets[1].Scope
	if mismatched.matches(job) {
		t.Fatal("duplicate target scopes matched")
	}
}
