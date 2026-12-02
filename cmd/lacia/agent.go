package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/imos/lacia-system/internal/agent"
	"github.com/imos/lacia-system/internal/effect/disk"
	"github.com/imos/lacia-system/internal/effect/network"
	"github.com/imos/lacia-system/internal/login"
	"github.com/imos/lacia-system/internal/notify"
	"github.com/imos/lacia-system/internal/schedule"
	"github.com/imos/lacia-system/internal/task"
)

// localSite is the server in the local environment, used when the config names no other.
const localSite = "http://127.0.0.1:10148"

// agentConfig is the part of the notifier's config.json that the agent
// itself reads. The planning options are parsed by the notify package.
type agentConfig struct {
	Transport struct {
		// URL names a server reached directly, such as one in the local environment
		// (http://127.0.0.1:10148). When set, no port-forward is kept and
		// the fields below are not used.
		URL        string `json:"url"`
		Kubectl    string `json:"kubectl"`
		Context    string `json:"context"`
		Namespace  string `json:"namespace"`
		Port       int    `json:"port"`
		Target     string `json:"target"`      // e.g. service/lacia
		RemotePort int    `json:"remote_port"` // the port of the target
	} `json:"transport"`
	Site      string               `json:"site"`       // base URL opened from a notification; default transport.url, then localSite
	TasksRepo string               `json:"tasks_repo"` // read-only copy to keep up to date
	Place     string               `json:"place"`      // this agent's place for handovers; default local
	Schedule  *agentScheduleConfig `json:"schedule,omitempty"`
	WorkAuth  *workAuthConfig      `json:"work_auth_recovery,omitempty"`
}

// runAgent talks to lacia serve locally or on another server. It starts a
// port-forward only when configured, reads tasks and the calendar, and writes the
// notifications to show into manifest.json, which the menu-bar app reads.
// It is started by that app and stops when the app goes away.
func runAgent(args []string) error {
	fs := commandFlags("agent")
	configPath := fs.String("config", "", "設定ファイル（config.json）。接続先を省くと、手元で動いているlacia serveへつなぎます")
	stateDir := fs.String("state", "", "端末の状態を記録するディレクトリー")
	parentPID := fs.Int("parent-pid", 0, "この番号のプロセスが親でなくなったら、lacia agentを終了します")
	approvalUI := fs.String("approval-ui", "", "通知アプリの端末確認画面を開く実行ファイルです")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *configPath == "" || *stateDir == "" {
		return errors.New("--configと--stateを指定してください")
	}
	files, err := disk.OpenNotifierState(*stateDir)
	if err != nil {
		return err
	}
	defer files.Close()
	logFile, err := openLog(files, "worker.log")
	if err != nil {
		return err
	}
	defer logFile.Close()
	slog.SetDefault(slog.New(slog.NewTextHandler(logFile, nil)))

	raw, err := os.ReadFile(*configPath)
	if err != nil {
		return err
	}
	var cfg agentConfig
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return fmt.Errorf("設定ファイルを読めませんでした: %w", err)
	}
	t := cfg.Transport
	if (t.Kubectl != "" || t.Context != "") && (t.Target == "" || t.RemotePort == 0) {
		return errors.New("設定のtransportに、つなぐ先（target）とそのポート（remote_port）を書いてください")
	}
	direct := strings.TrimRight(t.URL, "/")
	if direct == "" && t.Kubectl == "" && t.Context == "" {
		// No transport is configured: the server in the local environment.
		direct = localSite
	}
	if cfg.Site == "" && direct != "" {
		cfg.Site = direct
	}
	if cfg.Site == "" {
		cfg.Site = localSite
	}
	if cfg.Place == "" {
		cfg.Place = "local"
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	forward := &agent.Forward{Kubectl: t.Kubectl, Context: t.Context, Namespace: t.Namespace, Target: t.Target, LocalPort: t.Port, RemotePort: t.RemotePort}
	const manifestName, stateName = "manifest.json", "agent-state.json"
	state, err := notify.LoadState(files, stateName)
	if err != nil {
		slog.Error("state", "detail", "通知の状態を読み取れませんでした。", "error", err)
		return err
	}
	mirror := mirrorPoll{dir: cfg.TasksRepo, site: cfg.Site, files: files, stateName: stateName, state: state}
	var recovery *workAuthRecovery
	var transportFailure agent.ConnectionFailure
	if runtime.GOOS == "darwin" && direct == "" && t.Context != "" && t.Namespace != "" && cfg.WorkAuth != nil {
		recovery = &workAuthRecovery{files: files}
		helper := notifierApprovalPath(*approvalUI, *parentPID)
		if helper != "" {
			recoverWorkKubeLock()
		}
		recovery.attempt = func(ctx context.Context) workAuthPhase {
			return runWorkAuth(ctx, *cfg.WorkAuth, helper, t.Kubectl, t.Context, t.Namespace)
		}
		recovery.load()
		defer func() {
			stop()
			if recovery.done != nil {
				<-recovery.done
			}
		}()
	}
	writeOffline := func() {
		now := time.Now()
		configData, _ := os.ReadFile(*configPath)
		config, _ := notify.ParseConfig(configData)
		mirror.fail(now)
		manifest := notify.Manifest{Version: notify.Version, Health: notify.Health{
			CheckedAt: float64(now.Unix()), Tasks: notify.HealthDisabled,
			Calendar: notify.HealthDisabled, Transport: notify.HealthFailed,
		}}
		mirror.display(&manifest, now, config.Enabled)
		recovery.display(&manifest, now, config.Enabled, transportFailure)
		if err := notify.WriteManifest(files, manifestName, manifest); err != nil {
			slog.Error("write manifest", "detail", "通知アプリに渡す通知の一覧を保存できませんでした。", "error", err)
		}
	}
	var forwardReady atomic.Bool
	base := forward.URL
	alive := func() bool { return forwardReady.Load() && forward.Alive() }
	if direct != "" {
		// The server is reached as it is; whether it answers shows in
		// each poll.
		base, alive = func() string { return direct }, func() bool { return true }
		slog.Info("agent started", "url", direct, "version", version())
	} else {
		defer forward.Stop()
		slog.Info("agent started", "target", t.Target, "port", t.Port, "version", version())
	}

	client := network.Server(15 * time.Second)
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	get := func(path string) ([]byte, string, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, base()+path, nil)
		if err != nil {
			return nil, "", err
		}
		resp, err := client.Do(req)
		if err != nil {
			return nil, "", err
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return nil, "", fmt.Errorf("%sが%dを返しました", path, resp.StatusCode)
		}
		data, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
		return data, resp.Header.Get(task.RevisionHeader), err
	}

	// Waits: look at the cluster jobs conversations registered, and start
	// the conversation that continues when one ends.
	watcher := &agent.Watcher{Kubectl: t.Kubectl, Base: base, Client: client, Dir: cfg.TasksRepo, Logs: files, LogDir: "waits", Runners: map[string][]string{}, Place: cfg.Place}
	watcher.Host, _ = os.Hostname()
	// The logins of this machine (the same list `lacia codex --login`
	// reads), the default one first. Without any, Codex as it is installed.
	list, err := login.LoadList(login.ListPath(os.Getenv))
	if err != nil {
		return err
	}
	for _, name := range list.Names() {
		if entry := list.Logins[name]; len(entry.Codex) > 0 {
			watcher.Logins = append(watcher.Logins, agent.Login{Name: name, Label: entry.Label, Command: entry.Codex, Home: entry.CodexHome, Unattended: entry.Unattended})
		}
	}
	if len(watcher.Logins) == 0 {
		watcher.Logins = agent.DefaultLogins()
	}
	if _, command, err := list.DefaultCommand("claude"); err == nil {
		watcher.Runners["claude"] = append(append([]string{}, command...), "-p")
	}
	if self, err := os.Executable(); err == nil {
		watcher.Path = append(watcher.Path, filepath.Dir(self))
	}
	if home, err := os.UserHomeDir(); err == nil {
		watcher.Path = append(watcher.Path, filepath.Join(home, ".local", "bin"))
	}
	watcher.Path = append(watcher.Path, list.CommandDirs()...)
	if t.Kubectl != "" {
		watcher.Path = append(watcher.Path, filepath.Dir(t.Kubectl))
	}
	watcher.Path = append(watcher.Path, "/opt/homebrew/bin", "/usr/local/bin")
	// The launchers of Codex are scripts that look for their own tools; a
	// menu-bar app starts this process with a short PATH.
	os.Setenv("PATH", strings.Join(append(append([]string{}, watcher.Path...), os.Getenv("PATH")), string(os.PathListSeparator)))
	defer watcher.Stop()
	if cfg.Schedule != nil {
		conversations := scheduleConversations{root: cfg.TasksRepo, state: files, base: base(), place: cfg.Place, logins: list,
			approvalUI: notifierApprovalPath(*approvalUI, *parentPID)}
		worker := &schedule.Worker{
			Config: schedule.WorkerConfig{URL: base(), Device: cfg.Schedule.Device, Root: cfg.TasksRepo,
				SecretFile: resolvePath(filepath.Dir(*configPath), cfg.Schedule.SecretFile), AuthCheck: cfg.Schedule.AuthCheck},
			State: schedule.StateFile{Dir: files, Name: "schedule-worker.json"}, Client: client, Available: alive, RunConversation: conversations.run, SelectProfile: conversations.selection,
		}
		if check := cfg.Schedule.ClusterCheck; check != nil && runtime.GOOS == "darwin" && direct == "" && t.Context != "" {
			checks, checkErr := files.MakeSub("local-cluster-checks", 0o700)
			if checkErr != nil {
				return fmt.Errorf("Macの朝の認証確認の保存先を開けませんでした: %w", checkErr)
			}
			defer checks.Close()
			local := clusterCheck{
				files: checks, now: time.Now, config: *check,
				jobs: func() []schedule.Job { return schedule.Load(cfg.TasksRepo) },
				probe: func(ctx context.Context, name, ns string) agent.ConnectionFailure {
					return checkKubernetes(ctx, t.Kubectl, name, ns)
				},
				recorded: func(job schedule.Job, at time.Time) bool { return recordedClusterCheck(cfg.TasksRepo, job.ID, at) },
			}
			worker.PrepareLocal, worker.LocalResult = local.prepare, local.load
		}
		if err := worker.Validate(); err != nil {
			slog.Error("scheduled work misconfigured", "detail", "この端末で予約を実行できません。通知アプリの予約の設定を確かめてください。", "error", err)
		} else {
			watcher.HandoverSecret = worker.Credential
			done := make(chan struct{})
			go func() {
				defer close(done)
				if err := worker.Run(ctx); err != nil && ctx.Err() == nil {
					slog.Error("scheduled work stopped", "detail", "この端末で予約を受け取る処理が止まりました。", "error", err)
				}
			}()
			defer func() { stop(); <-done }()
		}
	}

	var lastSnapshot string
	var lastHealth notify.Health
	seen := map[string]bool{}
	for {
		if *parentPID > 1 && os.Getppid() != *parentPID {
			slog.Info("parent is gone; stopping", "detail", "起動元のアプリが終了したため、通知を用意する処理を止めます。")
			return nil
		}
		if direct == "" && !alive() {
			forwardReady.Store(false)
			if err := forward.Start(ctx); err != nil {
				if ctx.Err() != nil {
					return nil
				}
				transportFailure = agent.Failure(err)
				slog.Error("port-forward", "detail", "サーバーへのポート転送を開始できませんでした。", "reason", transportFailure)
				if recovery != nil {
					now := time.Now()
					recovery.refresh(now, false)
					recovery.observe(ctx, now, transportFailure)
				}
				writeOffline()
				// Keep the enrollment alive so the authentication probe can
				// record what happened even before the API is reachable.
				select {
				case <-ctx.Done():
					return nil
				case <-time.After(20 * time.Second):
					continue
				}
			}
			forwardReady.Store(true)
		}
		raw, err := os.ReadFile(*configPath)
		config := notify.DefaultConfig()
		if err == nil {
			config, err = notify.ParseConfig(raw)
		}
		if err != nil {
			slog.Error("config", "detail", "通知アプリの設定を読み取れませんでした。", "error", err)
		}
		if repoConfig, err := task.LoadConfig(cfg.TasksRepo); err == nil {
			config.Location = repoConfig.Location()
		}
		checks := notify.MeetingRechecks(state, time.Now())
		if config.Enabled && config.MeetingNotifications && config.MeetingSource == "linked" && len(checks) > 0 {
			req, err := http.NewRequestWithContext(ctx, http.MethodPost, base()+"/api/calendar/refresh", nil)
			if err == nil {
				var response *http.Response
				response, err = client.Do(req)
				if err == nil {
					response.Body.Close()
					if response.StatusCode != http.StatusOK {
						err = fmt.Errorf("予定の更新先がHTTP %dを返しました", response.StatusCode)
					}
				}
			}
			notify.RecordMeetingRechecks(state, checks)
			slog.Info("meeting cancellation check", "checkpoints", checks, "error", errText(err))
		}
		in := notify.Input{Config: config, Now: time.Now(), SiteURL: cfg.Site, Transport: "ok"}
		data, revision, err := get("/api/tasks")
		if err != nil {
			in.TasksErr = err
		} else if err := json.Unmarshal(data, &in.Tasks); err != nil {
			in.TasksErr = err
		} else if in.Tasks == nil {
			in.Tasks = []task.Task{}
		}
		if recovery != nil {
			_, _, healthErr := get("/healthz")
			if healthErr != nil || in.TasksErr != nil {
				transportFailure = "server"
				recovery.refresh(in.Now, false)
			} else {
				transportFailure = ""
				recovery.refresh(in.Now, true)
			}
		}
		// A server too old to list them has no alerts to tell about.
		if data, _, err := get("/api/schedule-troubles"); err == nil {
			in.AlertsOK = json.Unmarshal(data, &in.Alerts) == nil
		}
		if config.Enabled && config.TaskNotifications {
			if data, _, err := get("/api/routine-notices?action=1"); err == nil {
				if err := json.Unmarshal(data, &in.RoutineNotices); err != nil {
					in.RoutineNotices = nil
				}
			}
		}
		in.Snapshot, _, in.SnapshotErr = get("/api/calendar/snapshot")
		if in.SnapshotErr == nil {
			var observed struct {
				UpdatedAt string `json:"updated_at"`
				Sources   []struct {
					Account   string `json:"account"`
					Calendar  string `json:"calendar_id"`
					UpdatedAt string `json:"updated_at"`
					Status    string `json:"status"`
				} `json:"sources"`
			}
			if json.Unmarshal(in.Snapshot, &observed) == nil && observed.UpdatedAt != lastSnapshot {
				slog.Info("calendar snapshot observed", "updated_at", observed.UpdatedAt, "sources", observed.Sources)
				lastSnapshot = observed.UpdatedAt
			}
		}
		// The server says which calendars it shows. One too old to say
		// produces no meeting notices.
		if data, _, err := get("/api/calendar/scope"); err == nil {
			var scope []struct {
				Account    string `json:"account"`
				CalendarID string `json:"calendar_id"`
			}
			if json.Unmarshal(data, &scope) == nil {
				in.Config.Sources = [][2]string{}
				for _, entry := range scope {
					in.Config.Sources = append(in.Config.Sources, [2]string{entry.Account, entry.CalendarID})
				}
			}
		}
		mirror.observe(ctx, in.Now, revision, in.TasksErr)
		manifest := notify.Plan(in, state)
		mirror.display(&manifest, in.Now, config.Enabled)
		recovery.display(&manifest, in.Now, config.Enabled, transportFailure)
		stateErr := notify.SaveState(files, stateName, state)
		if stateErr != nil {
			slog.Error("save state", "detail", "通知の状態を保存できませんでした。", "error", stateErr)
		}
		manifestErr := notify.WriteManifest(files, manifestName, manifest)
		if manifestErr != nil {
			slog.Error("write manifest", "detail", "通知アプリに渡す通知の一覧を保存できませんでした。", "error", manifestErr)
		}
		if stateErr == nil && manifestErr == nil {
			ackRoutineNotices(ctx, client, base(), in.RoutineNotices, manifest)
		}
		// Log what changed, so that a missing notification can be traced.
		h := manifest.Health
		if h.Tasks != lastHealth.Tasks || h.Calendar != lastHealth.Calendar || h.Transport != lastHealth.Transport || h.Sync != lastHealth.Sync {
			slog.Info("health", "tasks", h.Tasks, "calendar", h.Calendar, "transport", h.Transport, "sync", h.Sync, "tasks_error", errText(in.TasksErr), "calendar_error", errText(in.SnapshotErr))
			lastHealth = h
		}
		current := map[string]bool{}
		for _, n := range manifest.Notices {
			current[n.ID] = true
			if !seen[n.ID] {
				slog.Info("notice planned", "id", n.ID, "kind", n.Kind, "fire", time.Unix(int64(n.Fire), 0).In(commandLocation()).Format("01-02 15:04:05"), "body", n.Body)
			}
		}
		for id := range seen {
			if !current[id] {
				slog.Info("notice dropped", "id", id)
			}
		}
		seen = current

		if cfg.TasksRepo != "" {
			// Looking at clusters may be slow; the notices do not wait for it.
			go watcher.Tick(ctx)
		}

		select {
		case <-ctx.Done():
			return nil
		case <-time.After(notify.NextMeetingCheck(state, time.Now())):
		}
	}
}

func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// openLog appends to the log, starting over when it has grown large.
func openLog(dir *disk.Dir, name string) (*os.File, error) {
	if info, err := dir.Lstat(name); err == nil && info.Size() > 2<<20 {
		dir.Rename(name, name+".old")
	}
	return dir.OpenAppend(name, 0o600)
}

// This path is a property of the installed Mac helper and is independent of
// the record, the request, the selected login and the agent's PATH.
func notifierApprovalPath(path string, parentPID int) string {
	if runtime.GOOS != "darwin" || path == "" || parentPID <= 1 || os.Getppid() != parentPID {
		return ""
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	expected := filepath.Join(home, "Applications", "Lacia Notifications.app", "Contents", "MacOS", "LaciaNotifier")
	if path != expected {
		return ""
	}
	info, err := os.Lstat(expected)
	if err != nil || !info.Mode().IsRegular() {
		return ""
	}
	return expected
}
