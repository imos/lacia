package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/imos/lacia-system/internal/agent"
	"github.com/imos/lacia-system/internal/effect/disk"
	"github.com/imos/lacia-system/internal/effect/program"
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

func runWorkAuth(ctx context.Context, config workAuthConfig, helper, kubectl, kubeContext, namespace string) workAuthPhase {
	if helper == "" {
		return authScreen
	}
	cmd := program.NotifierApproval(helper).Command(ctx, "--work-sso-console")
	if cmd.Run() != nil {
		return authScreen
	}
	if !filepath.IsAbs(config.Kubelogin) || config.ChromeProfile == "" || config.Identity == "" {
		return authManual
	}
	// Only the standard per-Mac file may be changed. Use a private copy
	// beside it, so relative certificate paths continue to resolve.
	home, err := os.UserHomeDir()
	if err != nil || (os.Getenv("KUBECONFIG") != "" && os.Getenv("KUBECONFIG") != filepath.Join(home, ".kube", "config")) {
		return authManual
	}
	kube, err := disk.OpenWorkKubeConfig()
	if err != nil {
		return authManual
	}
	defer kube.Close()
	info, err := kube.Lstat("config")
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0o600 {
		return authManual
	}
	original, err := kube.ReadFile("config")
	if err != nil {
		return authManual
	}
	name := ".lacia-sso-" + rand.Text()
	if kube.CreateNew(name, original, 0o600) != nil {
		return authManual
	}
	defer kube.Remove(name)
	staged := filepath.Join(kube.Path(), name)
	if !dedicatedWorkContext(ctx, kubectl, staged, kubeContext) {
		return authManual
	}

	login := program.KubeLogin(config.Kubelogin).Command(ctx, "--kubeconfig", staged, "--context", kubeContext,
		"--grant-type=authcode", "--browser-command", helper, "--authentication-timeout-sec=150")
	login.Env = append(os.Environ(), "LACIA_WORK_SSO_PROFILE="+config.ChromeProfile)
	login.Stdout, login.Stderr = io.Discard, io.Discard
	if login.Run() != nil || !confirmWorkIdentity(ctx, kubectl, staged, kubeContext, namespace, config.Identity) {
		return authManual
	}

	updated, err := kube.ReadFile(name)
	if err != nil {
		return authManual
	}
	backups, err := kube.MakeSub("backups", 0o700)
	if err != nil {
		return authManual
	}
	defer backups.Close()
	backup := "config-before-lacia-work-" + time.Now().Format("20060102-150405") + "-" + rand.Text()
	if backups.CreateNewSync(backup, original, 0o600) != nil {
		return authManual
	}

	// Cooperate with client-go's lock during the brief compare and replace.
	unlock, err := acquireWorkKubeLock(kube, os.Getpid())
	if err != nil {
		return authManual
	}
	defer unlock()
	current, err := kube.ReadFile("config")
	if err != nil || !bytes.Equal(current, original) || kube.WriteFile("config", updated, 0o600) != nil {
		return authManual
	}
	return authVerified
}

// kubelogin updates the selected user. Check that no other context can see
// that user's credentials, and that the existing config is standalone OIDC.
func dedicatedWorkContext(ctx context.Context, kubectl, file, kubeContext string) bool {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	tool := program.Kubectl(kubectl).Command(ctx, "--kubeconfig", file, "config", "view", "-o", "json")
	var out bytes.Buffer
	tool.Stdout, tool.Stderr = &out, io.Discard
	if tool.Run() != nil {
		return false
	}
	var config struct {
		Contexts []struct {
			Name    string
			Context struct{ User string }
		}
		Users []struct {
			Name string
			User struct {
				OIDC struct{ Name string } `json:"auth-provider"`
			}
		}
	}
	if json.Unmarshal(out.Bytes(), &config) != nil {
		return false
	}
	var user string
	for _, entry := range config.Contexts {
		if entry.Name == kubeContext {
			user = entry.Context.User
		}
	}
	if user == "" {
		return false
	}
	for _, entry := range config.Contexts {
		if entry.Name != kubeContext && entry.Context.User == user {
			return false
		}
	}
	for _, entry := range config.Users {
		if entry.Name == user {
			return entry.User.OIDC.Name == "oidc"
		}
	}
	return false
}

func confirmWorkIdentity(ctx context.Context, kubectl, file, kubeContext, namespace, identity string) bool {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	args := []string{"--kubeconfig", file, "--context", kubeContext, "-n", namespace, "--request-timeout=12s"}
	tool := program.Kubectl(kubectl)
	command := tool.Command(ctx, append(args, "auth", "whoami", "-o", "json")...)
	var output bytes.Buffer
	command.Stdout, command.Stderr = &output, io.Discard
	if command.Run() != nil {
		return false
	}
	var who struct {
		Status struct {
			UserInfo struct{ Username string }
		}
	}
	if json.Unmarshal(output.Bytes(), &who) != nil || who.Status.UserInfo.Username != identity {
		return false
	}
	list := tool.Command(ctx, append(args, "get", "pods", "-o", "name")...)
	list.Stdout, list.Stderr = io.Discard, io.Discard
	return list.Run() == nil
}
