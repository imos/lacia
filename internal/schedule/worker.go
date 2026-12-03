package schedule

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/imos/lacia-system/internal/effect/disk"
	"github.com/imos/lacia-system/internal/effect/network"
	"github.com/imos/lacia-system/internal/effect/program"
	"github.com/imos/lacia-system/internal/request"
	"github.com/imos/lacia-system/internal/routine"
)

// WorkerConfig belongs to the device, outside the records repository.
// AuthCheck is read-only; exit 77 means that human authentication is needed.
type WorkerConfig struct {
	URL        string   `json:"url"`
	Device     string   `json:"device"`
	SecretFile string   `json:"secret_file"`
	Root       string   `json:"root"`
	AuthCheck  []string `json:"auth_check,omitempty"`
}
type workerRun struct {
	Claim          string          `json:"claim"`
	Execution      Execution       `json:"execution"`
	Phase          string          `json:"phase"`
	Result         Result          `json:"result"`
	Unknown        bool            `json:"unknown,omitempty"`
	LocalReport    *routine.Result `json:"local_report,omitempty"`
	FromLocalCheck bool            `json:"from_local_check,omitempty"`
}
type workerState struct {
	Runs   map[string]workerRun `json:"runs"`
	Events []DeviceStatus       `json:"events,omitempty"`
	Status string               `json:"status"`
}
type Worker struct {
	Config WorkerConfig
	State  StateFile
	Client *http.Client
	// Available guards the local forwarding port while it is down.
	Available func() bool
	// PrepareLocal runs configured checks before connecting. LocalResult reuses
	// a saved result when the server subsequently offers the corresponding run.
	PrepareLocal func(context.Context) error
	LocalResult  func(Execution) (Result, *routine.Result, error)
	// RunConversation receives the stored routing and the prepared request.
	SelectProfile   func(Execution) (profile, login string, err error)
	RunConversation func(context.Context, Execution, string) (string, error)
	// RunBuiltin does the work lacia has for a routine (execution: builtin)
	// on this device. Without it, the server hands the device no such run.
	RunBuiltin func(context.Context, Execution) (routine.Result, error)

	mu     sync.Mutex // guards what follows; conversations end while rounds go on
	data   workerState
	busy   map[string]int
	failed error          // a conversation's outcome could not be saved
	active sync.WaitGroup // conversations in progress
	wake   chan struct{}  // a conversation ended
}

// A device works on scheduled jobs one at a time, and on requests from the
// chat beside them, so that neither keeps the other waiting.
var laneSize = map[string]int{"schedule": 1, "chat": 2}

func laneOf(e Execution) string {
	if e.Request != "" {
		return "chat"
	}
	return "schedule"
}

var errWorkerState = errors.New("端末の実行記録を保存できませんでした")

func (w *Worker) save() error {
	if err := w.State.writeJSON(w.data); err != nil {
		return fmt.Errorf("%w: %v", errWorkerState, err)
	}
	return nil
}
func (w *Worker) event(status string) error {
	if w.data.Status == status {
		return nil
	}
	return w.update(func() {
		w.data.Status = status
		w.data.Events = append(w.data.Events, DeviceStatus{Status: status, At: time.Now(), ExecutionProfiles: w.SelectProfile != nil})
	})
}

// update changes what the device remembers and saves it.
func (w *Worker) update(change func()) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	change()
	return w.save()
}

func (w *Worker) setRun(id string, r workerRun) error {
	return w.update(func() { w.data.Runs[id] = r })
}

// Credential reads the mode-checked secret shared with the handover receiver.
func (w *Worker) Credential() (string, error) {
	secret, err := privateSecret(w.Config.SecretFile)
	if err != nil {
		return "", errors.New("端末の秘密ファイルを読めません")
	}
	return string(secret), nil
}

func (w *Worker) call(ctx context.Context, path string, in, out any) error {
	if w.Available != nil && !w.Available() {
		return errors.New("予約を管理する側への接続を待っています")
	}
	secret, err := w.Credential()
	if err != nil {
		return err
	}
	raw, err := json.Marshal(in)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, "POST", strings.TrimRight(w.Config.URL, "/")+"/api/schedule-worker/"+w.Config.Device+path, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+secret)
	req.Header.Set("Content-Type", "application/json")
	client := w.Client
	if client == nil {
		client = network.Server(15 * time.Second)
	}
	copyClient := *client
	copyClient.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := copyClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return errWorkerAuth
	}
	if resp.StatusCode != http.StatusOK {
		return workerHTTPError(resp.StatusCode)
	}
	if out != nil {
		return json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(out)
	}
	return nil
}

var errWorkerAuth = errors.New("端末の認証を待っています")

type workerHTTPError int

func (status workerHTTPError) Error() string {
	return fmt.Sprintf("予約を管理するサーバーがHTTP %dを返しました", int(status))
}

func (w *Worker) Validate() error {
	u, err := url.Parse(w.Config.URL)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return errors.New("予約を管理するサーバーのURLが正しくありません")
	}
	host := u.Hostname()
	ip := net.ParseIP(host)
	if u.Scheme != "https" && !(u.Scheme == "http" && (host == "localhost" || ip != nil && ip.IsLoopback())) {
		return errors.New("端末の接続にはHTTPSか手元の転送ポートを使ってください")
	}
	if !namePattern.MatchString(w.Config.Device) || w.Config.Device == "local" || w.Config.Root == "" || w.Config.SecretFile == "" {
		return errors.New("端末のID、秘密ファイルと記録のディレクトリーを指定してください")
	}
	if w.RunConversation == nil {
		return errors.New("予約を動かす会話を指定してください")
	}
	return nil
}

// Run holds an OS lock for the lifetime of the worker. Each execution's
// started marker is durable before spawning, and is never replayed after
// restart. Completed results remain in the outbox until acknowledged.
func (w *Worker) Run(ctx context.Context) error {
	if err := w.Validate(); err != nil {
		return err
	}
	lock, err := w.State.Dir.OpenLock(w.State.Name+".lock", 0o600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err = disk.LockFile(lock, false); err != nil {
		return errors.New("この端末では、予約を受け取る処理がすでに動いています")
	}
	if err = w.load(); err != nil {
		return err
	}
	// Conversations end with ctx; their outcomes are saved before the lock goes.
	defer w.active.Wait()
	for {
		if ctx.Err() != nil {
			return nil
		}
		if err = w.Tick(ctx); err != nil {
			if ctx.Err() != nil {
				return nil
			}
			if errors.Is(err, errWorkerState) {
				return err
			}
			slog.Warn("schedule worker: waiting", "error", err)
		}
		select {
		case <-ctx.Done():
			return nil
		case <-w.wake:
		case <-time.After(20 * time.Second):
		}
	}
}
func (w *Worker) load() error {
	w.data = workerState{Runs: map[string]workerRun{}}
	w.busy, w.wake = map[string]int{}, make(chan struct{}, 1)
	raw, err := w.State.read()
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err == nil {
		if err = json.Unmarshal(raw, &w.data); err != nil {
			return err
		}
		if w.data.Runs == nil {
			return errors.New("端末の実行記録が壊れています")
		}
	}
	for id, r := range w.data.Runs {
		if r.Phase == "started" {
			r.Phase = "finished"
			r.Unknown = true
			r.Result.Settled, r.Result.Failed = true, true
			r.Result.Error = "端末が止まったため、結果が分かりません。この回は自動でやり直さず、結果の確認を待ちます。"
			r.Result.Finished = time.Now()
			w.data.Runs[id] = r
		}
	}
	return w.save()
}

// Tick is one round: it reports what ended, asks for work, and starts what
// there is room for. It does not wait for the conversations it starts.
func (w *Worker) Tick(ctx context.Context) error {
	if w.data.Runs == nil {
		if err := w.load(); err != nil {
			return err
		}
	}
	w.mu.Lock()
	failed := w.failed
	w.mu.Unlock()
	if failed != nil {
		return failed
	}
	if w.PrepareLocal != nil {
		if err := w.PrepareLocal(ctx); err != nil {
			slog.Warn("local schedule check", "error", err)
		}
	}
	ready, err := w.authenticated(ctx)
	if err != nil || !ready {
		return err
	}
	// Replay locally observed outages before publishing readiness. This works
	// even when authentication was a prerequisite to reaching the API itself.
	if err := w.replayEvents(ctx); err != nil {
		return w.connectionError(err)
	}
	if err := w.deliver(ctx); err != nil {
		return err
	}
	var executions []Execution
	if err := w.call(ctx, "/poll", DeviceStatus{Status: "ready", At: time.Now(), ExecutionProfiles: w.SelectProfile != nil, Builtin: w.RunBuiltin != nil}, &executions); err != nil {
		return w.connectionError(err)
	}
	if err := w.update(func() { w.data.Status = "ready" }); err != nil {
		return err
	}
	for _, e := range executions {
		if err := w.begin(ctx, e); err != nil {
			return err
		}
	}
	return nil
}

// authenticated runs the read-only probe, when there is one. A failure is
// told to the server if it can be reached, without claiming work.
func (w *Worker) authenticated(ctx context.Context) (bool, error) {
	if len(w.Config.AuthCheck) == 0 {
		return true, nil
	}
	probeCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	err := program.AuthCheck(w.Config.AuthCheck[0]).Command(probeCtx, w.Config.AuthCheck[1:]...).Run()
	cancel()
	if err == nil {
		return true, nil
	}
	status := WaitingConnection
	if code, ok := program.ExitCode(err); ok && code == 77 {
		status = WaitingAuth
	}
	if err := w.event(status); err != nil {
		return false, err
	}
	// The API may still be reachable when a service login is needed.
	return false, w.replayEvents(ctx)
}

// replayEvents and the rounds that call it run one at a time, so the events
// only grow at the end while one is being sent.
func (w *Worker) replayEvents(ctx context.Context) error {
	for len(w.data.Events) > 0 {
		if err := w.call(ctx, "/poll", w.data.Events[0], nil); err != nil {
			return err
		}
		if err := w.update(func() { w.data.Events = w.data.Events[1:] }); err != nil {
			return err
		}
	}
	return nil
}

// deliver reports the outcomes that wait for the server to have them.
func (w *Worker) deliver(ctx context.Context) error {
	w.mu.Lock()
	finished := map[string]workerRun{}
	for id, r := range w.data.Runs {
		if r.Phase == "finished" {
			finished[id] = r
		}
	}
	w.mu.Unlock()
	for id, r := range finished {
		if err := w.call(ctx, "/"+id+"/finish", FinishRequest{Claim: r.Claim, Result: r.Result, Unknown: r.Unknown, LocalReport: r.LocalReport}, nil); err != nil {
			switch {
			case r.LocalReport != nil && errors.Is(err, workerHTTPError(http.StatusUnprocessableEntity)):
				// The account and claim were valid, but this check cannot be
				// imported. Close it as failed using the regular finish path.
				r.Result = Result{Device: r.Result.Device, Profile: r.Result.Profile, Settled: true, Failed: true, Finished: time.Now(),
					Error: "Macで保存した認証確認の時刻または確認範囲を受け付けられませんでした。"}
				if r.Execution.Job.Builtin {
					r.Result.Error = "端末で実行した本体の処理の結果を、サーバーが受け付けられませんでした。"
				}
				r.LocalReport = nil
			case (r.LocalReport != nil || r.FromLocalCheck) && errors.Is(err, workerHTTPError(http.StatusConflict)):
				// A different claim or a removed occurrence cannot be fixed by
				// replaying indefinitely. Keep the local result for inspection.
				r.Phase = "report_rejected"
			default:
				return w.connectionError(err)
			}
			slog.Warn("offline schedule result rejected", "id", id, "error", err)
			if err := w.setRun(id, r); err != nil {
				return err
			}
			continue
		}
		r.Phase = "acknowledged"
		if err := w.setRun(id, r); err != nil {
			return err
		}
	}
	return nil
}

// begin claims an execution and starts its conversation, unless it is known
// already or its lane is full. The claim waits with the execution, so one
// that is stopped meanwhile does not run.
func (w *Worker) begin(ctx context.Context, e Execution) error {
	lane := laneOf(e)
	w.mu.Lock()
	r, exists := w.data.Runs[e.ID]
	full := w.busy[lane] >= laneSize[lane]
	w.mu.Unlock()
	if full || exists && r.Phase != "prepared" || !exists && e.Status == Executing {
		return nil
	}
	if !exists {
		nonce := make([]byte, 32)
		if _, err := rand.Read(nonce); err != nil {
			return err
		}
		r = workerRun{Execution: e, Phase: "prepared", Claim: hex.EncodeToString(nonce)}
		if err := w.setRun(e.ID, r); err != nil {
			return err
		}
	}
	var local Result
	var localReport *routine.Result
	if w.LocalResult != nil {
		var err error
		local, localReport, err = w.LocalResult(e)
		if err != nil {
			return err
		}
	}
	if err := w.call(ctx, "/"+e.ID+"/start", StartRequest{Claim: r.Claim}, nil); err != nil {
		return w.connectionError(err)
	}
	if localReport != nil {
		local.Device = w.Config.Device
		r.Phase, r.Result, r.LocalReport, r.FromLocalCheck = "finished", local, localReport, true
		return w.setRun(e.ID, r)
	}
	if e.Job.Builtin {
		r.Phase = "started"
		r.Result = Result{Device: w.Config.Device, Started: time.Now()}
		if err := w.update(func() { w.data.Runs[e.ID] = r; w.busy[lane]++ }); err != nil {
			return err
		}
		w.active.Go(func() { w.runBuiltin(ctx, e, r) })
		return nil
	}
	profile, loginName := "", ""
	var selectionErr error
	if w.SelectProfile != nil {
		profile, loginName, selectionErr = w.SelectProfile(e)
	} else if e.Job.Profile != "" {
		selectionErr = errors.New("この端末は実行プロファイルに対応していません")
	}
	r.Phase = "started"
	r.Result = Result{Profile: profile, Login: loginName, Device: w.Config.Device, Started: time.Now()}
	if err := w.update(func() { w.data.Runs[e.ID] = r; w.busy[lane]++ }); err != nil {
		return err
	}
	w.active.Go(func() { w.converse(ctx, e, r, selectionErr) })
	return nil
}

// converse holds one conversation and saves how it ended. The next round
// reports it.
func (w *Worker) converse(ctx context.Context, e Execution, r workerRun, selectionErr error) {
	err := selectionErr
	if err == nil {
		r.Result.Reply, err = w.execute(ctx, e)
	}
	r.Phase = "finished"
	r.Result.Settled, r.Result.Failed, r.Result.Finished = true, err != nil, time.Now()
	if err != nil {
		r.Result.Error = "端末の実行コマンドが正常に終わりませんでした。端末の記録を確かめてください。"
	}
	var visible interface{ VisibleMessage() string }
	if selectionErr != nil {
		r.Result.Error = selectionErr.Error()
	} else if errors.As(err, &visible) {
		r.Result.Error = visible.VisibleMessage()
		slog.Warn("device conversation stopped", "id", e.ID, "detail", r.Result.Error)
	}
	if ctx.Err() != nil || errors.Is(err, request.ErrUncertain) {
		r.Unknown = true
	}
	w.ended(e, r)
}

// runBuiltin does the work lacia has for the routine and keeps its result
// to report, as the server keeps that of its own run.
func (w *Worker) runBuiltin(ctx context.Context, e Execution, r workerRun) {
	report, err := routine.Result{}, errors.New("この端末では、本体に入っている処理を実行できません")
	if w.RunBuiltin != nil {
		report, err = w.RunBuiltin(ctx, e)
	}
	r.Phase = "finished"
	r.Result.Settled, r.Result.Failed, r.Result.Finished = true, err != nil, time.Now()
	switch {
	case ctx.Err() != nil:
		r.Unknown = true
	case err != nil:
		r.Result.Error = err.Error()
	default:
		r.Result.Reply, r.LocalReport = nothingReply+"。", &report
	}
	w.ended(e, r)
}

// ended saves how a run on this device ended. The next round reports it.
func (w *Worker) ended(e Execution, r workerRun) {
	w.mu.Lock()
	w.data.Runs[e.ID] = r
	w.busy[laneOf(e)]--
	if err := w.save(); err != nil {
		w.failed = err
	}
	w.mu.Unlock()
	select {
	case w.wake <- struct{}{}:
	default:
	}
}

func (w *Worker) connectionError(err error) error {
	status := WaitingConnection
	if errors.Is(err, errWorkerAuth) {
		status = WaitingAuth
	}
	if saveErr := w.event(status); saveErr != nil {
		return saveErr
	}
	return err
}

func (w *Worker) execute(ctx context.Context, execution Execution) (string, error) {
	if execution.Request != "" && execution.OwnerInput != "" {
		return w.RunConversation(ctx, execution, execution.OwnerInput)
	}
	label := execution.Job.Title
	if label == "" {
		label = execution.Job.Name
	}
	source := "予約「" + label + "」"
	if execution.Request != "" {
		source = label
	}
	prompt := request.Prompt(request.Request{ID: execution.ID, Kind: request.System, Source: source, ReplyTo: execution.Job.ReplyTo, Side: execution.Job.Side, Text: execution.Prompt})
	return w.RunConversation(ctx, execution, prompt)
}

type StartRequest struct {
	Claim string `json:"claim"`
}

type FinishRequest struct {
	Claim       string          `json:"claim"`
	Result      Result          `json:"result"`
	Unknown     bool            `json:"unknown"`
	LocalReport *routine.Result `json:"local_report,omitempty"`
}
