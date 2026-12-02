package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"slices"
	"strings"
	"time"

	"github.com/imos/lacia-system/internal/agent"
	"github.com/imos/lacia-system/internal/effect/disk"
	"github.com/imos/lacia-system/internal/effect/program"
	"github.com/imos/lacia-system/internal/routine"
	"github.com/imos/lacia-system/internal/schedule"
)

type clusterCheckConfig struct {
	Routine string               `json:"routine"`
	Targets []clusterCheckTarget `json:"targets"`
}

type clusterCheckTarget struct {
	Scope     string `json:"scope"`
	Context   string `json:"context"`
	Namespace string `json:"namespace"`
}

func (c clusterCheckConfig) matches(job schedule.Job) bool {
	if c.Routine == "" || c.Routine != job.ID || !schedule.IsLocalClusterJob(job) ||
		len(c.Targets) != len(job.CheckScopes) {
		return false
	}
	scopes := make(map[string]bool, len(c.Targets))
	for _, target := range c.Targets {
		if target.Context == "" || target.Namespace == "" || !slices.Contains(job.CheckScopes, target.Scope) || scopes[target.Scope] {
			return false
		}
		scopes[target.Scope] = true
	}
	return true
}

type clusterCheck struct {
	files    *disk.Dir
	config   clusterCheckConfig
	probe    func(context.Context, string, string) agent.ConnectionFailure
	now      func() time.Time
	jobs     func() []schedule.Job
	recorded func(schedule.Job, time.Time) bool
}

type clusterCheckResult struct {
	Result schedule.Result `json:"result"`
	Report routine.Result  `json:"report"`
}

func (c clusterCheck) prepare(ctx context.Context) error {
	start := c.now()
	at := schedule.LocalClusterCheckAt(start)
	if start.Before(at) {
		return nil
	}
	var job schedule.Job
	for _, candidate := range c.jobs() {
		if c.config.matches(candidate) {
			job = candidate
			break
		}
	}
	if job.ID == "" {
		return nil
	}
	id := schedule.LocalClusterCheckID(job, at)
	if _, err := c.files.Lstat(id + ".json"); !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if c.recorded != nil && c.recorded(job, at) {
		return nil
	}
	report := routine.Result{Version: 1}
	var failures []string
	for _, cluster := range c.config.Targets {
		if err := ctx.Err(); err != nil {
			return err
		}
		check := routine.Check{Scope: cluster.Scope, Status: "verified"}
		if failure := c.probe(ctx, cluster.Context, cluster.Namespace); failure != "" {
			check.Status, check.Reason = "unverified", string(failure)
			failures = append(failures, strings.ToUpper(strings.TrimSuffix(strings.TrimPrefix(cluster.Scope, "cluster:"), "/auth"))+"（"+connectionFailureText(failure)+"）")
		}
		report.Checks = append(report.Checks, check)
	}
	report.Summary = "Macで設定したクラスタへの接続と認証を確かめました。"
	report.CheckStatus = "complete"
	switch len(failures) {
	case 0:
	case len(c.config.Targets):
		report.CheckStatus = "unavailable"
	default:
		report.CheckStatus = "partial"
	}
	if len(failures) > 0 {
		report.Summary = "Macで確認できなかった拠点は" + strings.Join(failures, "、") + "です。"
	}
	data, err := json.Marshal(clusterCheckResult{
		Result: schedule.Result{Profile: "cluster-read", Started: start, Finished: c.now(), Settled: true},
		Report: report,
	})
	if err != nil {
		return err
	}
	return c.files.WriteFileNoSync(id+".json", data, 0o600)
}

func (c clusterCheck) load(e schedule.Execution) (schedule.Result, *routine.Result, error) {
	if !c.config.matches(e.Job) || !schedule.IsLocalClusterCheck(e) {
		return schedule.Result{}, nil, nil
	}
	raw, err := c.files.ReadFile(e.ID + ".json")
	if errors.Is(err, fs.ErrNotExist) {
		return schedule.Result{}, nil, nil
	}
	var saved clusterCheckResult
	if err != nil || json.Unmarshal(raw, &saved) != nil {
		return schedule.Result{}, nil, fmt.Errorf("Macで保存した朝の認証確認を読み取れませんでした")
	}
	return saved.Result, &saved.Report, nil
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

func connectionFailureText(reason agent.ConnectionFailure) string {
	switch reason {
	case agent.RefreshRejected:
		return "認証情報の更新を拒否されました"
	case agent.ClusterAuth:
		return "クラスタが認証を受け付けませんでした"
	case agent.Permission:
		return "クラスタの読み取り権限を確認してください"
	case agent.TLS:
		return "証明書または暗号化通信を確認してください"
	case agent.Network:
		return "クラスタとの通信を確認できませんでした"
	case agent.Configuration:
		return "Macの接続設定を確認してください"
	default:
		return "接続できない原因を確認できていません"
	}
}
