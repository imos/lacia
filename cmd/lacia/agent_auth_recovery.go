package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"os"
	"time"

	"github.com/imos/lacia-system/internal/agent"
	"github.com/imos/lacia-system/internal/effect/disk"
	"github.com/imos/lacia-system/internal/notify"
)

const workAuthStateName = "work-auth-recovery.json"

type workAuthConfig struct {
	Kubelogin     string `json:"kubelogin"`
	ChromeProfile string `json:"chrome_profile"`
	Identity      string `json:"identity"`
}

type workAuthPhase string

const (
	authRunning  workAuthPhase = "sso_running"
	authScreen   workAuthPhase = "screen_unavailable"
	authManual   workAuthPhase = "manual_required"
	authVerified workAuthPhase = "cluster_verified"
	authStorage  workAuthPhase = "state_unavailable"
)

type workAuthState struct {
	ID        string        `json:"id,omitempty"`
	FirstSeen time.Time     `json:"first_seen,omitzero"`
	NoticeAt  time.Time     `json:"notice_at,omitzero"`
	Phase     workAuthPhase `json:"phase,omitempty"`
}

type workAuthRecovery struct {
	state   workAuthState
	files   *disk.Dir
	attempt func(context.Context) workAuthPhase
	done    chan workAuthPhase
	erred   bool
}

func (r *workAuthRecovery) load() {
	data, err := r.files.ReadFile(workAuthStateName)
	if errors.Is(err, os.ErrNotExist) {
		return
	}
	if err != nil || json.Unmarshal(data, &r.state) != nil {
		r.erred = true
		return
	}
	if r.state.Phase == authRunning {
		// The SSO process may have updated credentials just before shutdown.
		// Check them as usual, and never begin a second flow for this outage.
		r.state.Phase, r.state.NoticeAt = authManual, time.Now()
		r.save()
	}
}

func (r *workAuthRecovery) save() bool {
	data, err := json.Marshal(r.state)
	if err == nil {
		err = r.files.WriteFile(workAuthStateName, data, 0o600)
	}
	if err != nil {
		r.erred = true
		return false
	}
	return true
}

func (r *workAuthRecovery) observe(ctx context.Context, now time.Time, failure agent.ConnectionFailure) {
	if r.erred || r.attempt == nil || r.state.ID != "" {
		return
	}
	if failure != agent.RefreshRejected {
		if !r.state.FirstSeen.IsZero() {
			r.state.FirstSeen = time.Time{}
			r.save()
		}
		return
	}
	if r.state.FirstSeen.IsZero() || now.Before(r.state.FirstSeen) || now.Sub(r.state.FirstSeen) > 2*time.Minute {
		r.state.FirstSeen = now
		r.save()
		return
	}
	if now.Sub(r.state.FirstSeen) < 30*time.Second {
		return
	}
	r.state.ID, r.state.Phase = "work-auth-"+rand.Text(), authRunning
	r.state.NoticeAt = now.Add(25 * time.Second)
	if !r.save() {
		return
	}
	r.done = make(chan workAuthPhase, 1)
	go func(result chan<- workAuthPhase) { result <- r.attempt(ctx) }(r.done)
}

func (r *workAuthRecovery) refresh(now time.Time, online bool) {
	if r == nil || r.erred {
		return
	}
	select {
	case phase := <-r.done:
		r.done = nil
		r.state.Phase = phase
		if phase == authManual || phase == authScreen {
			if r.state.NoticeAt.After(now) {
				r.state.NoticeAt = now
			}
		} else {
			r.state.NoticeAt = time.Time{}
		}
		r.save()
	default:
	}
	if online && r.state.Phase != authRunning && r.state != (workAuthState{}) {
		r.state = workAuthState{}
		r.save()
	}
}

func (r *workAuthRecovery) display(m *notify.Manifest, now time.Time, enabled bool, failure agent.ConnectionFailure) {
	if r == nil {
		return
	}
	switch {
	case r.erred:
		m.Health.WorkConnection = string(authStorage)
	case r.state.Phase != "":
		m.Health.WorkConnection = string(r.state.Phase)
	default:
		m.Health.WorkConnection = string(failure)
	}
	if !enabled || r.state.NoticeAt.IsZero() {
		return
	}
	fire := r.state.NoticeAt
	if now.Before(fire) || now.Sub(fire) >= 24*time.Hour {
		return
	}
	m.Notices = append(m.Notices, notify.Notice{
		ID: r.state.ID, Kind: "work-auth", Title: "仕事用レイシアの認証を確認してください",
		Body: "仕事用Chromeに認証画面が出た場合は操作してください。接続の状態はMacのメニューで確認できます。",
		Fire: float64(fire.Unix()), Expires: float64(fire.Add(24 * time.Hour).Unix()),
	})
}
