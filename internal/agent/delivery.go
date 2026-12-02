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
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/imos/lacia-system/internal/effect/program"
	"github.com/imos/lacia-system/internal/handover"
	"github.com/imos/lacia-system/internal/wait"
)

type deliveryAttempt struct {
	Token       string `json:"attempt"`
	Dispatching bool   `json:"dispatching,omitempty"`
	Via         string `json:"via,omitempty"`
	End         *int   `json:"end,omitempty"`
	Tail        string `json:"tail,omitempty"`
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
		} else if !open[id] {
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
		code, err := w.call(ctx, http.MethodPatch, path, map[string]any{"attempt": a.Token, "end": *a.End, "tail": a.Tail}, nil)
		if err == nil || code == http.StatusNotFound || code == http.StatusConflict {
			w.rememberDelivery(id, deliveryAttempt{})
		} else {
			slog.Warn("wait: end", "id", id, "error", err)
		}
	}
}

func (w *Watcher) start(ctx context.Context, item handover.Handover) {
	kind, found := w.handoverKind(item)
	if !found || kind == wait.NextCodex && len(w.Logins) == 0 || kind != wait.NextCodex && len(w.Runners[kind]) == 0 {
		return
	}
	a := w.delivery(item.ID)
	if !item.Runnable() && item.Conversation == "" && (a.Token == "" || a.Token != item.Attempt || a.Dispatching) {
		return
	}
	command, label := w.Runners[kind], "Claude"
	var selected deviceSession
	var login Login
	var socket string
	if kind == wait.NextClaude && item.Conversation != "" {
		var ready bool
		selected, socket, ready = w.namedClaude(ctx, item, w.sessions(ctx, wait.NextClaude))
		if !ready {
			return
		}
	}
	if kind == wait.NextCodex {
		login = w.Logins[0] // the device's configured default comes first
		switch {
		case item.Conversation != "":
			var ready bool
			selected, ready = w.namedCodex(ctx, item, w.sessions(ctx, wait.NextCodex))
			if !ready {
				return
			}
		case item.IsNotice(), item.Next == wait.NextCodex && item.WaitID != "":
			login, selected = w.selectCodex(item, w.sessions(ctx, wait.NextCodex))
		}
		command, label = login.exec(), login.title()
	}
	if a.Dispatching {
		return
	}
	w.mu.Lock()
	if w.running[item.ID] {
		w.mu.Unlock()
		return
	}
	w.running[item.ID] = true
	w.mu.Unlock()
	release := func() {
		w.mu.Lock()
		delete(w.running, item.ID)
		w.mu.Unlock()
	}
	a, reserved := w.reserveDelivery(ctx, item.ID, a)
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
	if socket != "" {
		w.sendClaude(ctx, item, selected, command, socket, note, finish)
		release()
		return
	}
	if selected.key != "" {
		used, via, err := w.queueCodexSession(ctx, item, selected, login)
		switch {
		case via != "":
			note(via)
			release()
			return
		case err != nil:
			// The command may have queued the notice before its result was lost.
			release()
			return
		case item.Conversation != "":
			finish(1, "指名されたCodexの会話に届けられませんでした。")
			release()
			return
		default:
			command, label = used.exec(), used.title()
		}
	}
	go func() {
		defer release()
		code, tail := w.runContinuation(ctx, item, kind, command, func() {
			note(fmt.Sprintf("%sで%sの新しい会話を起動しました", w.Host, label))
		})
		finish(code, tail)
	}()
}

func (w *Watcher) reserveDelivery(ctx context.Context, id string, a deliveryAttempt) (deliveryAttempt, bool) {
	if a.Token == "" {
		a.Token = rand.Text()
		if !w.rememberDelivery(id, a) {
			return a, false
		}
	}
	if code, err := w.call(ctx, http.MethodPatch, "/api/handovers/"+id, map[string]string{"start": w.Host, "place": w.place(), "attempt": a.Token}, nil); err != nil {
		if code != http.StatusConflict {
			slog.Warn("wait: start", "id", id, "error", err)
		}
		return a, false
	}
	a.Dispatching = true
	return a, w.rememberDelivery(id, a)
}

func (w *Watcher) namedCodex(ctx context.Context, item handover.Handover, sessions []deviceSession) (deviceSession, bool) {
	isAlive := w.Alive
	if isAlive == nil {
		isAlive = alive
	}
	for _, sess := range sessions {
		if sess.key != item.Conversation {
			continue
		}
		if sess.running(isAlive) {
			return sess, true
		}
		if len(sess.pids) != 0 {
			w.targetEnded(ctx, item)
		}
		break
	}
	return deviceSession{}, false
}

func (w *Watcher) targetEnded(ctx context.Context, item handover.Handover) {
	if _, err := w.call(ctx, http.MethodPatch, "/api/handovers/"+item.ID, map[string]bool{"target_ended": true}, nil); err != nil {
		slog.Warn("wait: target ended", "id", item.ID, "error", err)
	}
}

// namedClaude finds the socket on which the named Claude Code conversation
// takes messages from other conversations. Claude Code lists each running
// conversation in <config>/sessions/<process>.json. A conversation that has
// ended, or that the server no longer lists, is reported as ended, so that
// the message can go elsewhere.
func (w *Watcher) namedClaude(ctx context.Context, item handover.Handover, sessions []deviceSession) (deviceSession, string, bool) {
	isAlive := w.Alive
	if isAlive == nil {
		isAlive = alive
	}
	dir := w.ClaudeDir
	if dir == "" {
		dir = os.Getenv("CLAUDE_CONFIG_DIR")
	}
	if dir == "" {
		home, _ := os.UserHomeDir()
		dir = filepath.Join(home, ".claude")
	}
	for _, sess := range sessions {
		if sess.key != item.Conversation {
			continue
		}
		for _, pid := range sess.pids {
			var listed struct {
				Socket string `json:"messagingSocketPath"`
			}
			data, err := os.ReadFile(filepath.Join(dir, "sessions", fmt.Sprintf("%d.json", pid)))
			if err == nil && json.Unmarshal(data, &listed) == nil && listed.Socket != "" && isAlive(pid) {
				return sess, listed.Socket, true
			}
		}
	}
	w.targetEnded(ctx, item)
	return deviceSession{}, "", false
}

// sendClaude has a short Claude Code conversation pass the message on to
// the named one: a message between conversations can only be sent from
// within Claude Code. When Claude Code could not run, the attempt ends like
// a continuation that failed; when it ran and could not deliver, the
// conversation is reported as ended.
func (w *Watcher) sendClaude(ctx context.Context, item handover.Handover, sess deviceSession, command []string, socket string, note func(string), finish func(int, string)) {
	via, err := w.passOn(ctx, item, sess, command, socket)
	switch {
	case via != "":
		note(via)
	case err != nil:
		finish(1, err.Error())
	default:
		w.targetEnded(ctx, item)
	}
}

func (w *Watcher) passOn(ctx context.Context, item handover.Handover, sess deviceSession, command []string, socket string) (string, error) {
	message := QueueMessage(item, w.ownerName())
	prompt := fmt.Sprintf("Call the SendMessage tool exactly once, with to set to the exact string %q and message set to the text between the lines below. Do not call ListAgents. Report the SendMessage result verbatim.\n---\n%s\n---", "uds:"+socket, message)
	args := append(append([]string{}, command[1:]...), "--model", "haiku", "--permission-mode", "auto", prompt)
	run, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	out, errOut, code, err := w.Exec(run, program.ClaudeCode(w.resolve(command[0])), args...)
	slog.Info("wait: sent to claude", "id", item.ID, "session", sess.label, "code", code, "error", err, "output", firstLine(out))
	switch {
	case err != nil:
		return "", err
	case strings.Contains(out, `"success":true`):
		return fmt.Sprintf("%sで動いているClaude Codeの会話%sへ届けました", w.Host, sess.label), nil
	case code != 0:
		return "", fmt.Errorf("Claude Codeが終了コード%dで終わりました。%s", code, firstLine(errOut+out))
	}
	return "", nil
}
