package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/imos/lacia-system/internal/effect/disk"
	"github.com/imos/lacia-system/internal/effect/program"
)

// The recovery of the login to the work cluster stays on macOS: it asks for
// approval through Touch ID in the menu-bar app, and changes the kubeconfig
// of the Mac. mac_other.go holds what the other OSes do instead: nothing.

// startWorkAuthRecovery sets up the recovery for lacia agent. It is nil
// when the settings do not ask for it.
func startWorkAuthRecovery(files *disk.Dir, cfg agentConfig, direct, approvalUI string, parentPID int) *workAuthRecovery {
	t := cfg.Transport
	if direct != "" || t.Context == "" || t.Namespace == "" || cfg.WorkAuth == nil {
		return nil
	}
	recovery := &workAuthRecovery{files: files}
	helper := notifierApprovalPath(approvalUI, parentPID)
	if helper != "" {
		recoverWorkKubeLock()
	}
	recovery.attempt = func(ctx context.Context) workAuthPhase {
		return runWorkAuth(ctx, *cfg.WorkAuth, helper, t.Kubectl, t.Context, t.Namespace)
	}
	recovery.load()
	return recovery
}

// This path is a property of the installed Mac helper and is independent of
// the record, the request, the selected login and the agent's PATH.
func notifierApprovalPath(path string, parentPID int) string {
	if path == "" || parentPID <= 1 || os.Getppid() != parentPID {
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

func recoverWorkKubeLock() {
	dir, err := disk.OpenWorkKubeConfig()
	if err != nil {
		return
	}
	defer dir.Close()
	clearStaleWorkKubeLock(dir, func(pid int) bool { return !program.ProcessAlive(pid) })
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
	backup := "config-before-lacia-auth-" + time.Now().Format("20060102-150405") + "-" + rand.Text()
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
