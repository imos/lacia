package main

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/imos/lacia-system/internal/agent"
	"github.com/imos/lacia-system/internal/effect/disk"
	"github.com/imos/lacia-system/internal/notify"
)

func TestWorkAuthRecoveryOneAttemptAndNotice(t *testing.T) {
	dir, err := disk.OpenTools(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	now := time.Date(2026, 12, 1, 6, 0, 0, 0, time.UTC)
	var attempts atomic.Int64
	release := make(chan struct{})
	defer close(release)
	r := &workAuthRecovery{files: dir, attempt: func(context.Context) workAuthPhase {
		attempts.Add(1)
		<-release
		return authVerified
	}}
	ctx := context.Background()
	r.observe(ctx, now, agent.RefreshRejected)
	r.observe(ctx, now.Add(30*time.Second), agent.Network)
	r.observe(ctx, now.Add(40*time.Second), agent.RefreshRejected)
	r.observe(ctx, now.Add(60*time.Second), agent.RefreshRejected)
	if r.state.ID != "" {
		t.Fatal("a network error and observations less than 30 seconds apart are insufficient")
	}
	r.observe(ctx, now.Add(80*time.Second), agent.RefreshRejected)
	first := r.state.ID
	if first == "" || r.state.Phase != authRunning {
		t.Fatal("confirmed refusal did not start recovery")
	}
	r.observe(ctx, now.Add(100*time.Second), agent.RefreshRejected)
	restarted := &workAuthRecovery{files: dir, attempt: r.attempt}
	restarted.load()
	restarted.observe(ctx, now.Add(120*time.Second), agent.RefreshRejected)
	if restarted.done != nil || restarted.state.ID != first || restarted.state.Phase != authManual {
		t.Fatal("restarting while SSO is pending did not preserve the one-attempt rule")
	}
	manifest := notify.Manifest{}
	restarted.display(&manifest, restarted.state.NoticeAt, true, agent.RefreshRejected)
	if len(manifest.Notices) != 1 || manifest.Notices[0].ID != first {
		t.Fatalf("missing stable Mac notice: %+v", manifest.Notices)
	}
	restarted.refresh(now.Add(130*time.Second), true)
	if restarted.state != (workAuthState{}) {
		t.Fatal("verified connection did not clear earlier outage")
	}
	deadline := time.Now().Add(time.Second)
	for attempts.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if attempts.Load() != 1 {
		t.Fatalf("attempt count = %d", attempts.Load())
	}
}

func TestWorkAuthLockedAndSuccess(t *testing.T) {
	now := time.Now()
	for _, phase := range []workAuthPhase{authScreen, authVerified} {
		t.Run(string(phase), func(t *testing.T) {
			dir, err := disk.OpenTools(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			defer dir.Close()
			r := &workAuthRecovery{files: dir, state: workAuthState{ID: "work-auth-one", Phase: authRunning, NoticeAt: now.Add(25 * time.Second)}, done: make(chan workAuthPhase, 1)}
			r.done <- phase
			r.refresh(now, false)
			manifest := notify.Manifest{}
			r.display(&manifest, now, true, agent.RefreshRejected)
			if r.state.Phase != phase || (len(manifest.Notices) == 1) != (phase == authScreen) {
				t.Fatalf("phase = %s; notices = %v", r.state.Phase, manifest.Notices)
			}
			r.refresh(now, true)
			if r.state.Phase != "" {
				t.Fatal("validated connection did not clear phase")
			}
		})
	}
}
