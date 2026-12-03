package agent

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"path/filepath"
	"time"

	"github.com/imos/lacia-system/internal/agentcli"
	"github.com/imos/lacia-system/internal/handover"
)

type deliveryAttempt struct {
	Token            string `json:"attempt"`
	Dispatching      bool   `json:"dispatching,omitempty"`
	Via              string `json:"via,omitempty"`
	End              *int   `json:"end,omitempty"`
	Tail             string `json:"tail,omitempty"`
	LaunchProfile    string `json:"launch_profile,omitempty"`
	LaunchHome       string `json:"launch_home,omitempty"`
	ExitUnobserved   bool   `json:"exit_unobserved,omitempty"`
	Resume           bool   `json:"resume,omitempty"`
	PID              int    `json:"pid,omitempty"`
	RejectedSubagent bool   `json:"rejected_subagent,omitempty"`
}

// Save the reservation token before contacting the server. After dispatch
// begins, keep the token and never dispatch it again, even after a restart.
// A process that may still be running is left for the server to flag as late.
func (w *Watcher) saveDelivery(id string, a deliveryAttempt) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.attempts == nil {
		w.loadDeliveries()
	}
	old, exists := w.attempts[id]
	if a.Token == "" {
		delete(w.attempts, id)
	} else {
		w.attempts[id] = a
	}
	if w.Logs == nil {
		return nil
	}
	err := w.writeDeliveries()
	if err != nil {
		if exists {
			w.attempts[id] = old
		} else {
			delete(w.attempts, id)
		}
	}
	return err
}

func (w *Watcher) loadDeliveries() {
	w.attempts = map[string]deliveryAttempt{}
	if w.Logs == nil {
		return
	}
	data, err := w.Logs.ReadFile(filepath.Join(w.LogDir, "deliveries.json"))
	if errors.Is(err, fs.ErrNotExist) {
		return
	}
	var stored map[string]deliveryAttempt
	if err == nil {
		err = json.Unmarshal(data, &stored)
	}
	if err != nil {
		slog.Warn("wait: read delivery journal", "error", err)
	} else if stored != nil {
		w.attempts = stored
	}
}

func (w *Watcher) writeDeliveries() error {
	data, err := json.Marshal(w.attempts)
	if err != nil {
		return err
	}
	return w.Logs.WriteFile(filepath.Join(w.LogDir, "deliveries.json"), data, 0o600)
}

func (w *Watcher) delivery(id string) deliveryAttempt {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.attempts == nil {
		w.loadDeliveries()
	}
	return w.attempts[id]
}

func (w *Watcher) rememberDelivery(id string, a deliveryAttempt) bool {
	if err := w.saveDelivery(id, a); err != nil {
		slog.Warn("wait: save delivery journal", "id", id, "error", err)
		return false
	}
	return true
}

// Retry the result of an already attempted delivery, without starting a
// conversation or adding a second queue message.
func (w *Watcher) retryDeliveryReports(ctx context.Context, items []handover.Handover) {
	open := make(map[string]bool, len(items))
	for _, item := range items {
		open[item.ID] = true
	}
	w.mu.Lock()
	if w.attempts == nil {
		w.loadDeliveries()
	}
	pending := make(map[string]deliveryAttempt, len(w.attempts))
	for id, a := range w.attempts {
		if !w.running[id] {
			pending[id] = a
		}
	}
	w.mu.Unlock()
	for id, a := range pending {
		if a.Via != "" || a.End != nil {
			w.reportDelivery(ctx, id, a)
		} else if a.PID > 0 {
			w.checkEndedDelivery(ctx, id, a)
		} else if !open[id] && !a.Resume {
			w.rememberDelivery(id, deliveryAttempt{})
		}
	}
}

func (w *Watcher) reportDelivery(ctx context.Context, id string, a deliveryAttempt) {
	path := "/api/handovers/" + id
	if a.Via != "" {
		code, err := w.call(ctx, http.MethodPatch, path, map[string]string{"attempt": a.Token, "via": a.Via}, nil)
		if err != nil {
			slog.Warn("wait: via", "id", id, "error", err)
			if code == http.StatusNotFound && a.Resume {
				// An older server skips the newer reservation format.
				return
			}
			if code == http.StatusNotFound || code == http.StatusConflict {
				w.rememberDelivery(id, deliveryAttempt{})
				return
			}
		} else {
			a.Via = ""
			w.rememberDelivery(id, a)
		}
	}
	if a.End != nil {
		body := map[string]any{"attempt": a.Token, "end": *a.End, "tail": a.Tail, "launch_profile": a.LaunchProfile, "launch_home": a.LaunchHome, "exit_unobserved": a.ExitUnobserved}
		if a.RejectedSubagent {
			body["rejected_subagent"] = true
		}
		code, err := w.call(ctx, http.MethodPatch, path, body, nil)
		if code == http.StatusNotFound && a.Resume {
			return
		}
		if err == nil || code == http.StatusNotFound || code == http.StatusConflict {
			w.rememberDelivery(id, deliveryAttempt{})
		} else {
			slog.Warn("wait: end", "id", id, "error", err)
		}
	}
}

func (w *Watcher) start(ctx context.Context, item handover.Handover) {
	kind, found := w.handoverKind(item)
	device := w.deliveryDevice(kind)
	if !found || len(device.Logins) == 0 {
		return
	}
	a, ok := w.currentDelivery(item)
	if !ok || !item.Runnable() && item.Conversation == "" && (a.Token == "" || item.Attempt != "" && a.Token != item.Attempt || a.Dispatching) {
		return
	}
	cli := kind.CLI()
	pick := w.selectDelivery(ctx, item, kind, device)
	if pick.Unavailable {
		if pick.Ended {
			w.targetEnded(ctx, item)
		}
		return
	}
	if a.Dispatching || item.FailureFor != "" && pick.Address == "" {
		return
	}
	release, held := w.hold(item.ID)
	if !held {
		return
	}
	a, reserved := w.reserveDelivery(ctx, item, a)
	if !reserved {
		release()
		return
	}
	note := func(via string) {
		a.Via = via
		w.rememberDelivery(item.ID, a)
		w.reportDelivery(ctx, item.ID, a)
	}
	finish := func(code int, tail string) {
		a.Via = w.delivery(item.ID).Via
		a.End, a.Tail = &code, tail
		w.rememberDelivery(item.ID, a)
		report, cancel := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
		defer cancel()
		w.reportDelivery(report, item.ID, a)
	}
	if pick.Address != "" {
		result := cli.Deliver(ctx, device, pick, agentcli.Message{ID: item.ID, TaskID: item.TaskID, Text: handover.QueueMessage(item, w.ownerName())})
		switch {
		case result.Via != "":
			note(result.Via)
		case result.Uncertain:
			// The message may already be in the eventual recipient's inbox.
		case result.RejectedSubagent:
			a.RejectedSubagent = true
			finish(1, "Codexはサブエージェントへの配達を拒みました。")
		case result.Failure != nil:
			finish(1, result.Failure.Error())
		case result.Ended:
			w.targetEnded(ctx, item)
		default:
			pick.Login = result.Fallback
		}
		if item.FailureFor != "" || len(result.Fallback.Command) == 0 {
			release()
			return
		}
	}
	login, profile, home := w.launchProfile(kind, pick.Login)
	if item.Resume != nil && (profile != item.Resume.Profile || home != item.Resume.Home) {
		a.LaunchProfile, a.LaunchHome = item.Resume.Profile, item.Resume.Home
		finish(1, "登録済みの起動環境が変わりました。")
		release()
		return
	}
	command, label := cli.Continue(login), cli.ContinuationTitle(login)
	item.Attempt = a.Token
	a.LaunchProfile, a.LaunchHome = profile, home
	go func() {
		defer release()
		code, tail := w.runContinuation(ctx, item, string(kind), command, func(pid int) {
			a.PID = pid
			note(fmt.Sprintf("%sで%sの新しい会話を起動しました", w.Host, label))
		})
		finish(code, tail)
	}()
}

// hold marks a message as being delivered from this process, until the
// returned function is called. It is false when it already is.
func (w *Watcher) hold(id string) (func(), bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.running[id] {
		return nil, false
	}
	w.running[id] = true
	return func() {
		w.mu.Lock()
		delete(w.running, id)
		w.mu.Unlock()
	}, true
}

// currentDelivery is the attempt in the journal, unless the server has
// taken the message on to another conversation since: that one is
// forgotten. It is false when the journal could not be saved.
func (w *Watcher) currentDelivery(item handover.Handover) (deliveryAttempt, bool) {
	a := w.delivery(item.ID)
	if a.Dispatching && item.Resume == nil && item.Runnable() && a.Token != item.Attempt {
		a = deliveryAttempt{}
		return a, w.rememberDelivery(item.ID, a)
	}
	return a, true
}

func (w *Watcher) reserveDelivery(ctx context.Context, item handover.Handover, a deliveryAttempt) (deliveryAttempt, bool) {
	id := item.ID
	if a.Token == "" {
		a.Token = rand.Text()
		if !w.rememberDelivery(id, a) {
			return a, false
		}
	}
	body := map[string]string{"start": w.Host, "place": w.place(), "attempt": a.Token}
	if item.Resume != nil {
		body["launch_profile"] = item.Resume.Profile
	}
	if code, err := w.call(ctx, http.MethodPatch, "/api/handovers/"+id, body, nil); err != nil {
		if code != http.StatusConflict {
			slog.Warn("wait: start", "id", id, "error", err)
		}
		return a, false
	}
	a.Dispatching, a.Resume = true, item.Resume != nil
	return a, w.rememberDelivery(id, a)
}

func (w *Watcher) deliveryDevice(kind agentcli.Kind) agentcli.Device {
	isAlive := w.Alive
	if isAlive == nil {
		isAlive = alive
	}
	return agentcli.Device{Logins: w.Logins[kind], Host: w.Host, ClaudeDir: w.ClaudeDir, Alive: isAlive, Resolve: w.resolve, Exec: w.Exec}
}

func (w *Watcher) targetEnded(ctx context.Context, item handover.Handover) {
	if _, err := w.call(ctx, http.MethodPatch, "/api/handovers/"+item.ID, map[string]bool{"target_ended": true}, nil); err != nil {
		slog.Warn("wait: target ended", "id", item.ID, "error", err)
	}
}
