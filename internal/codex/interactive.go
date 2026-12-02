package codex

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/imos/lacia-system/internal/effect/program"
	"github.com/imos/lacia-system/internal/request"
)

// Interactive runs one turn using the same protocol as an interactive client.
// Each run owns its server; a timed-out run cannot keep the next request waiting.
type Interactive struct {
	Command               []string
	Dir                   string
	Env                   []string
	Startup, Idle, Total  time.Duration
	RequestID, ApprovalUI string
}

// interactiveStop is safe to show in the original chat. The raw server errors
// and tool arguments can contain private information and stay on the device.
type interactiveStop struct {
	Reason string
	Cause  error
}

func (e *interactiveStop) Error() string          { return e.Reason }
func (e *interactiveStop) VisibleMessage() string { return e.Reason }
func (e *interactiveStop) Unwrap() error          { return e.Cause }

type interactiveSession struct {
	ctx            context.Context
	in             io.WriteCloser
	events         <-chan incoming
	idle           time.Duration
	progress       time.Time
	started        bool
	thread         string
	reply          string
	confirm        func(context.Context, nativeApproval) bool
	request        string
	approved       map[string]bool
	nextInspection int
	requestOrigin  string
	usedCalls      map[string]bool
}

func (cfg Interactive) Run(ctx context.Context, prompt string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, cfg.Total)
	defer cancel()
	args := append(append([]string{}, cfg.Command[1:]...), "app-server", "--listen", "stdio://")
	cmd := program.Codex(cfg.Command[0]).Command(ctx, args...)
	cmd.Dir, cmd.Env = cfg.Dir, append(os.Environ(), cfg.Env...)
	// This server and any command it started belong to this request.
	// Kill the group before reaping the leader to rule out PID reuse.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = sync.OnceValue(func() error {
		err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		if errors.Is(err, syscall.ESRCH) {
			return os.ErrProcessDone
		}
		return err
	})
	in, err := cmd.StdinPipe()
	if err != nil {
		return "", interactiveStartError()
	}
	defer in.Close()
	out, err := cmd.StdoutPipe()
	if err != nil {
		return "", interactiveStartError()
	}
	defer out.Close()
	if err := cmd.Start(); err != nil {
		return "", interactiveStartError()
	}
	defer func() {
		_ = cmd.Cancel()
		cancel()
		_ = cmd.Wait()
	}()
	s := interactiveSession{ctx: ctx, in: in, events: interactiveEvents(ctx, out), idle: cfg.Idle,
		request: cfg.RequestID, approved: map[string]bool{}, usedCalls: map[string]bool{},
		requestOrigin: webRequestOrigin(prompt)}
	if cfg.ApprovalUI != "" && cfg.RequestID != "" {
		s.confirm = func(ctx context.Context, approval nativeApproval) bool {
			return confirmNativeApproval(ctx, cfg.ApprovalUI, approval)
		}
	}
	return s.run(prompt, cfg.Startup)
}

func interactiveStartError() error {
	return &interactiveStop{Reason: "端末で対話用のCodexを起動できなかったため、依頼の処理を始められませんでした。次の依頼では新しく起動します。"}
}

func (s *interactiveSession) run(prompt string, startup time.Duration) (string, error) {
	deadline := time.Now().Add(startup)
	err := s.call(1, "initialize", map[string]any{
		"clientInfo":   map[string]string{"name": "lacia-device", "version": "1"},
		"capabilities": map[string]bool{"experimentalApi": true},
	}, deadline, nil)
	if err == nil {
		err = s.send(map[string]string{"method": "initialized"}, deadline)
	}
	var thread struct {
		Thread struct {
			ID string `json:"id"`
		} `json:"thread"`
	}
	if err == nil {
		// Match the local interactive launcher's configured approval and
		// sandbox policies. Web requests have no prior session to resume.
		err = s.call(2, "thread/start", map[string]bool{"ephemeral": true}, deadline, &thread)
	}
	if err != nil {
		return "", err
	}
	if thread.Thread.ID == "" {
		return "", interactiveStartError()
	}
	s.thread = thread.Thread.ID
	s.started = true // Once we attempt the write, execution is possible.
	s.progress = time.Now()
	input := []map[string]string{{"type": "text", "text": prompt}}
	message := map[string]any{"id": 3, "method": "turn/start", "params": map[string]any{"threadId": s.thread, "input": input}}
	if err := s.send(message, s.progress.Add(s.idle)); err != nil {
		return "", err
	}
	for {
		event, err := s.read(s.progress.Add(s.idle))
		if err != nil {
			return "", err
		}
		// A native confirmation consumes the request without returning it as a
		// protocol event. The next read handles the result of that same turn.
		if event.Method == "" && event.ID == nil {
			continue
		}
		var item struct {
			ThreadID string `json:"threadId"`
			Item     struct {
				Type  string `json:"type"`
				Text  string `json:"text"`
				Phase string `json:"phase"`
			} `json:"item"`
			Turn struct {
				Status string `json:"status"`
			} `json:"turn"`
		}
		if event.Error != nil && event.ID != nil && string(*event.ID) == "3" {
			return "", s.interrupted()
		}
		if json.Unmarshal(event.Params, &item) != nil || item.ThreadID != s.thread {
			continue
		}
		switch {
		case event.Method == "turn/completed":
			if item.Turn.Status != "completed" || s.reply == "" {
				return "", s.interrupted()
			}
			return s.reply, nil
		case event.Method == "item/completed" && item.Item.Type == "agentMessage" && (item.Item.Phase == "" || item.Item.Phase == "final_answer"):
			s.reply = item.Item.Text
		}
		if strings.HasPrefix(event.Method, "item/") || event.Method == "turn/started" {
			s.progress = time.Now()
		}
	}
}

func (s *interactiveSession) call(id int, method string, params any, deadline time.Time, out any) error {
	if err := s.send(map[string]any{"id": id, "method": method, "params": params}, deadline); err != nil {
		return err
	}
	for {
		event, err := s.read(deadline)
		if err != nil {
			return err
		}
		if event.ID == nil || string(*event.ID) != fmt.Sprint(id) || event.Method != "" {
			continue
		}
		if event.Error != nil || out != nil && json.Unmarshal(event.Result, out) != nil {
			return interactiveStartError()
		}
		return nil
	}
}

func (s *interactiveSession) send(message any, deadline time.Time) error {
	sent := make(chan error, 1)
	go func() { sent <- json.NewEncoder(s.in).Encode(message) }()
	ctx, cancel := context.WithDeadline(s.ctx, deadline)
	defer cancel()
	select {
	case <-ctx.Done():
		return s.timedOut()
	case err := <-sent:
		if err != nil {
			return s.interrupted()
		}
		return nil
	}
}

func (s *interactiveSession) read(deadline time.Time) (incoming, error) {
	ctx, cancel := context.WithDeadline(s.ctx, deadline)
	defer cancel()
	select {
	case <-ctx.Done():
		return incoming{}, s.timedOut()
	case event, ok := <-s.events:
		if !ok {
			return incoming{}, s.interrupted()
		}
		if event.ID != nil && event.Method != "" {
			if approval := summarizeApproval(event); approval != nil {
				if prompt, ok := s.nodeApproval(event); ok && !s.approved[string(*event.ID)] {
					return incoming{}, s.handleNativeApproval(event, prompt)
				}
				return incoming{}, approval
			}
			return incoming{}, s.interrupted()
		}
		return event, nil
	}
}

func (s *interactiveSession) handleNativeApproval(event incoming, prompt nativeApproval) error {
	ctx, cancel := context.WithTimeout(s.ctx, nativeApprovalWait)
	defer cancel()
	done := make(chan bool, 1)
	go func() { done <- s.confirm(ctx, prompt) }()
	stopped := &interactiveStop{Reason: "MacでChromeのサイトアクセスの承認を確認できなかったため中止しました。元の依頼は送り直していません。"}
	for {
		select {
		case <-ctx.Done():
			return stopped
		case next, ok := <-s.events:
			if !ok || next.Method == "turn/completed" || next.ID != nil && next.Method != "" {
				return stopped
			}
		case confirmed := <-done:
			if !confirmed || !s.approvalStillPending(ctx) {
				return stopped
			}
			s.approved[string(*event.ID)] = true
			s.usedCalls[prompt.callID] = true
			s.progress = time.Now()
			// No persistence metadata: the reply belongs to this RPC alone.
			return s.send(map[string]any{"id": event.ID, "result": map[string]string{"action": "accept"}}, s.progress.Add(s.idle))
		}
	}
}

func (s *interactiveSession) approvalStillPending(ctx context.Context) bool {
	for ctx.Err() == nil {
		select {
		case event, ok := <-s.events:
			if !ok || event.Method == "turn/completed" || event.ID != nil && event.Method != "" {
				return false
			}
		default:
			return true
		}
	}
	return false
}

func (s *interactiveSession) timedOut() error {
	reason := "端末のCodexが処理中に応答を返さなかったため、そのプロセスを停止しました。"
	switch {
	case errors.Is(s.ctx.Err(), context.Canceled):
		reason = "端末の実行の停止に合わせて、Codexのプロセスを停止しました。"
	case !s.started:
		reason = "端末のCodexから起動時の応答がなかったため、そのプロセスを停止しました。"
	case errors.Is(s.ctx.Err(), context.DeadlineExceeded):
		reason = "端末のCodexが実行時間の上限に達したため、そのプロセスを停止しました。"
	}
	var cause error
	if s.started {
		cause = request.ErrUncertain
	}
	return &interactiveStop{Reason: reason + "次の依頼では新しく起動します。", Cause: cause}
}

func (s *interactiveSession) interrupted() error {
	if !s.started {
		return interactiveStartError()
	}
	return &interactiveStop{Reason: "端末のCodexとの接続が処理の途中で切れました。次の依頼では新しく起動します。", Cause: request.ErrUncertain}
}

func interactiveEvents(ctx context.Context, reader io.Reader) <-chan incoming {
	events := make(chan incoming)
	go func() {
		defer close(events)
		scan := bufio.NewScanner(reader)
		scan.Buffer(make([]byte, 4096), 8<<20)
		for scan.Scan() {
			var event incoming
			if err := json.Unmarshal(scan.Bytes(), &event); err != nil {
				continue
			}
			select {
			case events <- event:
			case <-ctx.Done():
				return
			}
		}
	}()
	return events
}
