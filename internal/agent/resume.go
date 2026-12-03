package agent

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/imos/lacia-system/internal/agentcli"
	"github.com/imos/lacia-system/internal/handover"
)

// launchProfile names the registered environment without keeping arbitrary
// arguments, environment values, or files from the credentials directory.
func (w *Watcher) launchProfile(kind agentcli.Kind, login agentcli.Login) (agentcli.Login, string, string) {
	var model []string
	if login.Model != nil {
		model = login.Model()
		login.Model = func() []string { return model }
	}
	home := kind.CLI().Identify(os.Getenv).Home
	command := login.Command
	if filepath.Base(command[0]) == "env" {
		key := "CODEX_HOME"
		if kind == agentcli.Claude {
			key = "CLAUDE_CONFIG_DIR"
		}
		command = command[1:]
		for len(command) > 0 {
			name, value, assignment := strings.Cut(command[0], "=")
			if !assignment {
				break
			}
			if name == key {
				home = value
			}
			command = command[1:]
		}
	}
	if len(command) == 0 {
		return login, "", ""
	}
	path, err := kind.Info().Program(w.resolve(command[0])).Find()
	if err != nil {
		return login, "", ""
	}
	path, err = filepath.EvalSymlinks(path)
	if err != nil {
		return login, "", ""
	}
	info, err := os.Stat(path)
	if err != nil {
		return login, "", ""
	}
	data, _ := json.Marshal([]any{kind, w.Dir, login.Profile, login.Name, home, login.Unattended, login.Metered, w.LoginRevision,
		path, info.Size(), info.ModTime().UnixNano(), model, settingsRevision(kind, home, w.Dir)})
	return login, fmt.Sprintf("%x", sha256.Sum256(data)), handover.HomeFingerprint(home)
}

func settingsRevision(kind agentcli.Kind, home, dir string) []string {
	names := []string{filepath.Join(home, "settings.json"), filepath.Join(dir, ".claude", "settings.json"),
		filepath.Join(dir, ".claude", "settings.local.json")}
	if kind == agentcli.Codex {
		home = agentcli.CodexHome(home, os.Getenv)
		names = []string{filepath.Join(home, "config.toml"), filepath.Join(dir, ".codex", "config.toml")}
	}
	var changes []string
	for _, name := range names {
		if info, err := os.Stat(name); err == nil {
			changes = append(changes, fmt.Sprintf("%s:%d:%d", name, info.Size(), info.ModTime().UnixNano()))
		}
	}
	return changes
}

func (w *Watcher) selectDelivery(ctx context.Context, item handover.Handover, kind agentcli.Kind, device agentcli.Device) agentcli.Selection {
	if item.Resume != nil {
		if item.Resume.Host == w.Host {
			for _, login := range device.Logins {
				chosen, profile, home := w.launchProfile(kind, login)
				if profile == item.Resume.Profile && home == item.Resume.Home {
					return agentcli.Selection{Login: chosen}
				}
			}
		}
		return agentcli.Selection{Unavailable: true}
	}
	return kind.CLI().Locate(device, agentcli.Offer{
		Conversation: item.Conversation, Sender: item.FromKey, Tried: len(item.Tried) > 0,
		Reuse: item.IsNotice() || item.Next == string(kind) && item.WaitID != "",
	}, func() []agentcli.Session { return w.sessions(ctx, string(kind)) })
}

// If the worker itself exited before it could report, require positive
// identification of the prior recipient and absence of all its processes.
func (w *Watcher) checkEndedDelivery(ctx context.Context, id string, a deliveryAttempt) {
	isAlive := w.Alive
	if isAlive == nil {
		isAlive = alive
	}
	if a.LaunchProfile == "" || isAlive(a.PID) {
		return
	}
	var h handover.Handover
	code, err := w.call(ctx, http.MethodGet, "/api/handovers/"+id, nil, &h)
	if code == http.StatusNotFound && !a.Resume || err == nil && (!h.Ended.IsZero() || h.State == handover.Cancelled || h.State == handover.Skipped) {
		w.rememberDelivery(id, deliveryAttempt{})
		return
	}
	if err != nil || !h.AckedLaunch || h.AckedHome != a.LaunchHome || h.Attempt != "" && h.Attempt != a.Token || h.Runner != w.Host {
		return
	}
	kind, ok := w.handoverKind(h)
	if !ok {
		return
	}
	for _, sess := range w.sessions(ctx, string(kind)) {
		if sess.Key != h.AckedKey || len(sess.PIDs) == 0 || sess.Running(isAlive) {
			continue
		}
		exit := -1
		a.End, a.ExitUnobserved = &exit, true
		if w.rememberDelivery(id, a) {
			w.reportDelivery(ctx, id, a)
		}
		return
	}
}
