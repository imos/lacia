package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/imos/lacia-system/internal/agent"
	"github.com/imos/lacia-system/internal/effect/disk"
	"github.com/imos/lacia-system/internal/effect/program"
	"github.com/imos/lacia-system/internal/schedule"
)

// The morning check of the work cluster stays on macOS with the recovery
// of its login (agent_work_auth_darwin.go).

// addClusterCheck lets the worker run the morning check on this Mac, and
// returns what closes the directory of its results.
func addClusterCheck(worker *schedule.Worker, files *disk.Dir, cfg agentConfig, direct string) (func() error, error) {
	check, t := cfg.Schedule.ClusterCheck, cfg.Transport
	if check == nil || direct != "" || t.Context == "" {
		return func() error { return nil }, nil
	}
	checks, err := files.MakeSub("local-cluster-checks", 0o700)
	if err != nil {
		return nil, fmt.Errorf("Macの朝の認証確認の保存先を開けませんでした: %w", err)
	}
	local := clusterCheck{
		files: checks, now: time.Now, config: *check,
		jobs: func() []schedule.Job { return schedule.Load(cfg.TasksRepo) },
		probe: func(ctx context.Context, name, ns string) agent.ConnectionFailure {
			return checkKubernetes(ctx, t.Kubectl, name, ns)
		},
		recorded: func(job schedule.Job, at time.Time) bool { return recordedClusterCheck(cfg.TasksRepo, job.ID, at) },
	}
	worker.PrepareLocal, worker.LocalResult = local.prepare, local.load
	return checks.Close, nil
}

func recordedClusterCheck(root, routineID string, at time.Time) bool {
	// A restored journal must not repeat an occurrence recorded by the former worker.
	for _, run := range schedule.ReadRuns(root, routineID, at.Format("2006-01")) {
		if run.At.Equal(at) && !run.Started.IsZero() && run.Outcome != "" {
			return true
		}
	}
	return false
}

func checkKubernetes(ctx context.Context, kubectl, kubeContext, namespace string) agent.ConnectionFailure {
	ctx, cancel := context.WithTimeout(ctx, 18*time.Second)
	defer cancel()
	cmd := program.Kubectl(kubectl).Command(ctx, "--context", kubeContext, "-n", namespace,
		"--request-timeout=12s", "get", "pods", "-o", "name")
	var output agent.FailureOutput
	cmd.Stdout, cmd.Stderr = io.Discard, &output
	if err := cmd.Run(); err == nil {
		return ""
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return agent.Network
	}
	return output.Code()
}
