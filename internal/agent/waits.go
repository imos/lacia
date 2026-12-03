package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/imos/lacia-system/internal/agentcli"

	"github.com/imos/lacia-system/internal/caller"
	"github.com/imos/lacia-system/internal/effect/disk"
	"github.com/imos/lacia-system/internal/effect/program"
	"github.com/imos/lacia-system/internal/handover"
	"github.com/imos/lacia-system/internal/platform"
	"github.com/imos/lacia-system/internal/wait"

	"github.com/imos/lacia-system/internal/task"
)

// Watcher checks jobs and files from the device that has the credentials
// for those targets. It reports what it saw to the server and hands work
// to a conversation addressed to this device. The server can run on the
// same device or somewhere else.
//
// The server stores the waits. A small local journal records the delivery
// attempts and reports that must survive a lost connection or restart.
type Watcher struct {
	Kubectl        string
	Base           func() string // the server's address
	Client         *http.Client
	Host           string
	Place          string // configured conversation place, local by default
	HandoverSecret func() (string, error)
	Dir            string // the task repository; continuations run here
	Logs           *disk.Dir
	LogDir         string // where in Logs the output of continuations is kept
	// Logins lists usable accounts, in the order they can start a
	// continuation. For Claude Code, only the default account is listed.
	Logins map[agentcli.Kind][]agentcli.Login
	// LoginRevision changes when the registered configuration file changes.
	LoginRevision string
	// Alive reports whether a process exists. Replaced in tests.
	Alive func(pid int) bool
	// ClaudeDir is the fallback for older callers without a Claude home.
	// When empty, use the watcher's CLAUDE_CONFIG_DIR or ~/.claude.
	ClaudeDir string
	// Path is prepended to PATH for the continuations, so that they find
	// lacia and kubectl even when a menu-bar app started the agent.
	Path []string
	// Every is how often one target is looked at.
	Every time.Duration
	// Awake holds off idle sleep while there is work. Nil holds nothing.
	Awake platform.Awake
	// Exec runs a command and returns its output and exit code. Replaced
	// in tests.
	Exec func(ctx context.Context, p program.Program, args ...string) (stdout, stderr string, code int, err error)

	tick     sync.Mutex // held while a Tick is looking
	mu       sync.Mutex
	looked   map[string]time.Time
	posted   map[string]posted
	running  map[string]bool
	attempts map[string]deliveryAttempt
	release  func() // ends what Awake holds
}

type posted struct {
	seen, detail string
	at           time.Time
}

func run(ctx context.Context, p program.Program, args ...string) (string, string, int, error) {
	cmd := p.Command(ctx, args...)
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	err := cmd.Run()
	if code, ok := program.ExitCode(err); ok {
		return out.String(), errOut.String(), code, nil
	}
	return out.String(), errOut.String(), 0, err
}

func (w *Watcher) call(ctx context.Context, method, path string, in, out any) (int, error) {
	var body io.Reader
	if in != nil {
		data, err := json.Marshal(in)
		if err != nil {
			return 0, err
		}
		body = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, w.Base()+path, body)
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	if w.HandoverSecret != nil && (req.URL.Path == "/api/handovers" || strings.HasPrefix(req.URL.Path, "/api/handovers/")) {
		secret, err := w.HandoverSecret()
		if err != nil {
			return 0, err
		}
		req.Header.Set("Authorization", "Bearer "+secret)
	}
	resp, err := w.Client.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return resp.StatusCode, err
	}
	if resp.StatusCode >= 300 {
		return resp.StatusCode, fmt.Errorf("%sが%dを返しました", path, resp.StatusCode)
	}
	if out != nil {
		return resp.StatusCode, json.Unmarshal(data, out)
	}
	return resp.StatusCode, nil
}

// Tick looks at what is due and starts what is ready. It returns after the
// looking; continuations go on in the background. A Tick that comes while
// the previous one is still looking, as when kubectl hangs, does nothing.
func (w *Watcher) Tick(ctx context.Context) {
	if !w.tick.TryLock() {
		return
	}
	defer w.tick.Unlock()
	w.mu.Lock()
	if w.looked == nil {
		w.looked, w.posted, w.running = map[string]time.Time{}, map[string]posted{}, map[string]bool{}
	}
	if w.Exec == nil {
		w.Exec = run
	}
	if w.Every == 0 {
		w.Every = time.Minute
	}
	w.mu.Unlock()

	var waits []wait.Wait
	if _, err := w.call(ctx, http.MethodGet, "/api/waits", nil, &waits); err != nil {
		// Watching may be disabled while handovers remain available.
		slog.Debug("waits", "error", err)
	}
	now := time.Now()
	busy := false
	for _, item := range waits {
		switch {
		case item.State == wait.Waiting:
			busy = true
			w.mu.Lock()
			due := now.Sub(w.looked[item.ID]) >= w.Every
			if due {
				w.looked[item.ID] = now
			}
			w.mu.Unlock()
			if due {
				w.report(ctx, item, now)
			}
		}
	}
	var handovers []handover.Handover
	handoverPath := "/api/handovers"
	if w.HandoverSecret != nil {
		handoverPath += "?place=" + url.QueryEscape(w.place())
	}
	if _, err := w.call(ctx, http.MethodGet, handoverPath, nil, &handovers); err != nil {
		slog.Debug("handovers", "error", err)
	} else {
		w.retryDeliveryReports(ctx, handovers)
		for _, item := range handovers {
			if _, found := w.handoverKind(item); found {
				busy = busy || item.Runnable() && item.Resume == nil
				w.start(ctx, item)
			}
		}
	}
	w.mu.Lock()
	busy = busy || len(w.running) > 0
	w.mu.Unlock()
	w.keepAwake(busy)
}

// report looks at one target and tells the server when what it sees has
// changed, or every ten minutes so that the page shows the watch is alive.
func (w *Watcher) report(ctx context.Context, item wait.Wait, now time.Time) {
	if item.Progress != nil {
		w.reportProgress(ctx, item)
	}
	look, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()
	seen, detail := w.Look(look, item)
	w.mu.Lock()
	last := w.posted[item.ID]
	w.mu.Unlock()
	if last.seen == seen && last.detail == detail && now.Sub(last.at) < 10*time.Minute {
		return
	}
	if _, err := w.call(ctx, http.MethodPost, "/api/waits/"+item.ID, map[string]string{"seen": seen, "detail": detail}, nil); err != nil {
		slog.Warn("wait: report", "id", item.ID, "error", err)
		return
	}
	slog.Info("wait seen", "id", item.ID, "task", item.TaskID, "seen", seen, "detail", detail)
	w.mu.Lock()
	w.posted[item.ID] = posted{seen, detail, now}
	w.mu.Unlock()
}

// NoticesPerLook is how many new progress notices one look reads.
const NoticesPerLook = 50

// reportProgress reads the notices that came after the last one recorded
// and sends them to the server, which records them in the task's history.
// The server, not the watcher, decides whether one of them ends the wait.
func (w *Watcher) reportProgress(ctx context.Context, item wait.Wait) {
	look, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()
	p := *item.Progress
	names, err := w.ListNotices(look, p)
	if err != nil {
		slog.Warn("wait: progress", "id", item.ID, "error", err)
		return
	}
	names = p.New(names, NoticesPerLook)
	if len(names) == 0 {
		return
	}
	notices, err := w.ReadNotices(look, p, names)
	if err != nil {
		slog.Warn("wait: progress", "id", item.ID, "error", err)
		return
	}
	if _, err := w.call(ctx, http.MethodPost, "/api/waits/"+item.ID, map[string]any{"progress": notices}, nil); err != nil {
		slog.Warn("wait: progress report", "id", item.ID, "error", err)
		return
	}
	slog.Info("wait progress", "id", item.ID, "task", item.TaskID, "notices", len(notices), "last", notices[len(notices)-1].Name)
}

// ListNotices lists the names of the regular files in a progress
// directory. A directory that does not exist yet has no notices.
func (w *Watcher) ListNotices(ctx context.Context, p wait.Progress) ([]string, error) {
	if w.Exec == nil {
		w.Exec = run
	}
	args := []string{"--context", p.Context, "-n", p.Namespace, "--request-timeout=20s", "exec", p.Name, "--", "sh", "-c",
		`cd "$1" 2>/dev/null || exit 7; for f in *; do if [ -f "$f" ]; then printf '%s\n' "$f"; fi; done`, "sh", p.Dir}
	out, errOut, code, err := w.Exec(ctx, program.Kubectl(w.Kubectl), args...)
	switch {
	case err != nil:
		return nil, err
	case code == 7:
		return nil, nil
	case code != 0:
		return nil, fmt.Errorf("kubectl execが失敗しました: %s", program.OutputSummary(errOut))
	}
	var names []string
	for _, name := range strings.Split(out, "\n") {
		if name = strings.TrimSuffix(name, "\r"); name != "" {
			names = append(names, name)
		}
	}
	return names, nil
}

// ReadNotices reads the first line that is not blank in the first 300 bytes
// of each named notice.
func (w *Watcher) ReadNotices(ctx context.Context, p wait.Progress, names []string) ([]wait.Notice, error) {
	if w.Exec == nil {
		w.Exec = run
	}
	args := []string{"--context", p.Context, "-n", p.Namespace, "--request-timeout=20s", "exec", p.Name, "--", "sh", "-c",
		`cd "$1" || exit 7; shift; for f in "$@"; do printf '%s\t' "$f"; head -c 300 "$f" | tr -d '\r' | tr '\t\n' ' \r'; printf '\n'; done`, "sh", p.Dir}
	args = append(args, names...)
	out, errOut, code, err := w.Exec(ctx, program.Kubectl(w.Kubectl), args...)
	switch {
	case err != nil:
		return nil, err
	case code != 0:
		return nil, fmt.Errorf("kubectl execが失敗しました: %s", program.OutputSummary(errOut))
	}
	lines := map[string]string{}
	for _, row := range strings.Split(out, "\n") {
		if name, line, ok := strings.Cut(row, "\t"); ok {
			// Newlines came as carriage returns; the first line that is
			// not blank is the one that counts, as for the end marker.
			lines[name] = program.OutputSummary(strings.ReplaceAll(line, "\r", "\n"))
		}
	}
	var notices []wait.Notice
	for _, name := range names {
		line, ok := lines[name]
		if !ok {
			// A notice that could not be read is left for the next look,
			// and so are the ones after it, to keep the order.
			break
		}
		notices = append(notices, wait.Notice{Name: name, Line: line})
	}
	return notices, nil
}

// Look says what the target of a wait is doing now.
func (w *Watcher) Look(ctx context.Context, item wait.Wait) (seen, detail string) {
	base := []string{"--context", item.Context, "-n", item.Namespace, "--request-timeout=20s"}
	if item.Kind == wait.File {
		// The file is the sign that the work ended. Its first line says
		// how: a line starting with "fail" means it ended badly.
		args := append(base, "exec", item.Name, "--", "sh", "-c", `if [ -e "$1" ]; then head -c 300 "$1"; else exit 7; fi`, "sh", item.Path)
		out, errOut, code, err := w.Exec(ctx, program.Kubectl(w.Kubectl), args...)
		switch {
		case err != nil:
			return wait.Unseen, program.OutputSummary(err.Error())
		case code == 7:
			return wait.Running, "終了の印のファイルは、まだありません"
		case code != 0:
			return wait.Unseen, program.OutputSummary(errOut)
		}
		line := program.OutputSummary(out)
		if wait.Failure(line) {
			return wait.Failed, line
		}
		return wait.Succeeded, line
	}
	out, errOut, code, err := w.Exec(ctx, program.Kubectl(w.Kubectl), append(base, "get", "job", item.Name, "-o", "json")...)
	switch {
	case err != nil:
		return wait.Unseen, program.OutputSummary(err.Error())
	case code != 0 && strings.Contains(errOut, "NotFound"):
		return wait.Gone, ""
	case code != 0:
		return wait.Unseen, program.OutputSummary(errOut)
	}
	var job struct {
		Spec struct {
			Suspend bool `json:"suspend"`
		} `json:"spec"`
		Status struct {
			Active     int `json:"active"`
			Succeeded  int `json:"succeeded"`
			Failed     int `json:"failed"`
			Conditions []struct {
				Type, Status, Reason, Message string
			} `json:"conditions"`
		} `json:"status"`
	}
	if err := json.Unmarshal([]byte(out), &job); err != nil {
		return wait.Unseen, "kubectlの出力を読めませんでした"
	}
	for _, c := range job.Status.Conditions {
		if c.Status != "True" {
			continue
		}
		switch c.Type {
		case "Complete":
			return wait.Succeeded, ""
		case "Failed":
			return wait.Failed, program.OutputSummary(strings.TrimSpace(c.Reason + " " + c.Message))
		}
	}
	switch {
	case job.Status.Active > 0:
		detail := ""
		if job.Status.Failed > 0 {
			detail = fmt.Sprintf("これまでに失敗したPodは%d個です", job.Status.Failed)
		}
		return wait.Running, detail
	case job.Spec.Suspend:
		return wait.Pending, "止められた状態（Suspended）で、開始を待っています"
	}
	return wait.Pending, ""
}

func (w *Watcher) place() string {
	if w.Place == "" {
		return "local"
	}
	return w.Place
}

func (w *Watcher) handoverKind(item handover.Handover) (agentcli.Kind, bool) {
	to, err := caller.ParseDestination(item.Next)
	if err != nil || to.Kind == "" {
		return "", false
	}
	if to.Place == "" {
		to.Place = "local"
	}
	return agentcli.Kind(to.Kind), to.Place == w.place()
}

// sessions lists the conversations of a kind that ran the lacia command on
// this device inside the task repository, the most recently heard first.
func (w *Watcher) sessions(ctx context.Context, kind string) []agentcli.Session {
	var rows []struct {
		Label  string        `json:"label"`
		Key    string        `json:"key"`
		Last   time.Time     `json:"last"`
		Active bool          `json:"active"`
		Caller caller.Caller `json:"caller"`
	}
	if _, err := w.call(ctx, http.MethodGet, "/api/sessions", nil, &rows); err != nil {
		slog.Warn("wait: sessions", "error", err)
		return nil
	}
	var out []agentcli.Session
	for _, row := range rows {
		c := row.Caller
		if c.Place != w.place() || c.Host != w.Host || len(c.Agents) == 0 || c.Agents[0].Kind != kind || c.Agents[0].Session == "" {
			continue
		}
		if c.Dir != w.Dir && !strings.HasPrefix(c.Dir, strings.TrimSuffix(w.Dir, "/")+"/") {
			continue
		}
		a := c.Agents[0]
		sess := agentcli.Session{Label: row.Label, Key: row.Key, Thread: a.Session, Home: a.Home, Last: row.Last, Active: row.Active}
		// The nearest process may be replaced while the conversation goes
		// on (the Codex app-server is restarted by the loop above it when
		// it updates); the ones above it belong to the same agent.
		for _, p := range a.Procs() {
			if p.PID > 0 {
				sess.PIDs = append(sess.PIDs, p.PID)
			}
		}
		out = append(out, sess)
	}
	return out
}

func alive(pid int) bool {
	if pid <= 0 {
		return false
	}
	return program.ProcessAlive(pid)
}

// ownerName resolves the name for the record receiving this handover.
func (w *Watcher) ownerName() string {
	if w.Dir == "" {
		return (task.Config{}).OwnerName()
	}
	cfg, _ := task.LoadConfig(w.Dir)
	return cfg.OwnerName()
}

// resolve finds a command in the added directories first: exec.LookPath
// uses this process's PATH, which a menu-bar app leaves short.
func (w *Watcher) resolve(name string) string {
	if strings.ContainsAny(name, `/`+string(filepath.Separator)) {
		return name
	}
	names := []string{name}
	if platform.ExeSuffix != "" {
		names = append(names, name+platform.ExeSuffix)
	}
	for _, dir := range w.Path {
		for _, name := range names {
			if info, err := os.Stat(filepath.Join(dir, name)); err == nil && !info.IsDir() {
				return filepath.Join(dir, name)
			}
		}
	}
	return name
}

// runContinuation runs the conversation to its end and returns the exit
// code and the last part of what it printed.
func (w *Watcher) runContinuation(ctx context.Context, item handover.Handover, kind string, command []string, started func(int)) (int, string) {
	args := make([]string, len(command))
	for i, a := range command {
		args[i] = strings.ReplaceAll(a, "{dir}", w.Dir)
	}
	path := strings.Join(append(append([]string{}, w.Path...), os.Getenv("PATH")), string(os.PathListSeparator))
	name := w.resolve(args[0])
	run, cancel := context.WithTimeout(ctx, 6*time.Hour)
	defer cancel()
	start := agentcli.Kind(kind).Info().Program
	cmd := start(name).Command(run, args[1:]...)
	cmd.Dir = w.Dir
	env := agentcli.WithoutSession(os.Environ())
	cmd.Env = append(env, "PATH="+path, "LACIA_PROFILE="+w.place(), "LACIA_TASKS="+w.Dir, "LACIA_HANDOVER="+item.ID, "LACIA_HANDOVER_ATTEMPT="+item.Attempt, "LACIA_WAIT="+item.WaitID)
	if w.Base != nil {
		cmd.Env = append(cmd.Env, "LACIA_API="+w.Base())
	}
	cmd.Env = agentcli.Kind(kind).CLI().ContinueEnv(cmd.Env)
	cmd.Stdin = strings.NewReader(handover.ContinuationPrompt(item, w.ownerName()))
	var out io.Writer = io.Discard
	tail := &tailBuffer{limit: 2000}
	if w.Logs != nil {
		if f, err := w.Logs.OpenAppend(filepath.Join(w.LogDir, item.ID+".log"), 0o600); err == nil {
			defer f.Close()
			out = f
		}
	}
	cmd.Stdout, cmd.Stderr = io.MultiWriter(out, tail), io.MultiWriter(out, tail)
	err := cmd.Start()
	if err == nil {
		slog.Info("wait: continuation started", "id", item.ID, "task", item.TaskID, "command", name)
		started(cmd.Process.Pid)
		err = cmd.Wait()
	}
	code, exited := program.ExitCode(err)
	if err != nil && !exited {
		code = -1
		fmt.Fprintf(tail, "\n起動できませんでした: %v", err)
	}
	slog.Info("wait: continuation ended", "id", item.ID, "task", item.TaskID, "code", code)
	return code, tail.String()
}

type tailBuffer struct {
	mu    sync.Mutex
	limit int
	data  []byte
}

func (t *tailBuffer) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.data = append(t.data, p...)
	if len(t.data) > t.limit {
		t.data = t.data[len(t.data)-t.limit:]
	}
	return len(p), nil
}

func (t *tailBuffer) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return strings.ToValidUTF8(string(t.data), "")
}

// keepAwake holds off idle sleep while the watcher is busy. It does not
// prevent sleep when the lid closes.
func (w *Watcher) keepAwake(busy bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	switch {
	case busy && w.release == nil && w.Awake != nil:
		release, err := w.Awake.Hold(context.Background(), "レイシアが作業しています")
		if err != nil {
			slog.Debug("awake", "error", err)
			return
		}
		w.release = release
	case !busy && w.release != nil:
		w.release()
		w.release = nil
	}
}

// Stop releases the idle-sleep assertion when one is active.
func (w *Watcher) Stop() { w.keepAwake(false) }
