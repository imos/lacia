package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/imos/lacia-system/internal/caller"
	"github.com/imos/lacia-system/internal/effect/disk"
	"github.com/imos/lacia-system/internal/effect/program"
	"github.com/imos/lacia-system/internal/home"
	"github.com/imos/lacia-system/internal/login"
	"github.com/imos/lacia-system/internal/web"
)

// webLogins is the page /logins: the logins of GitHub, Codex and Claude
// Code on this machine, and the company account in the nearby browser.
func webLogins(c *serveConfig) *web.Logins {
	l := &web.Logins{Accounts: loginAccounts, SSOHint: *c.str("browser-sso-hint"),
		AddProfile: addLoginProfile, RemoveProfile: removeLoginProfile}
	if checkNearbyBrowser(*c.str("browser-cdp")) == nil {
		l.Browser, l.SSOStart = *c.str("browser-cdp"), *c.str("browser-sso")
	}
	return l
}

// loginAccounts reads the list of logins afresh for every page, so that a
// profile added or taken out shows without a restart.
func loginAccounts() []web.LoginAccount {
	accounts := []web.LoginAccount{githubLogin()}
	list, err := login.LoadList(login.ListPath(os.Getenv))
	if err != nil {
		slog.Warn("logins", "error", err)
		list = &login.List{}
	}
	for _, kind := range []string{caller.Codex, caller.Claude} {
		profiles := list.ProfilesOf(kind)
		if len(profiles) == 0 {
			p, _ := list.Profile(kind, "")
			profiles = []login.Profile{p}
		}
		for _, p := range profiles {
			a := agentLogin(p)
			_, a.Removable = list.Profiles[p.Name]
			accounts = append(accounts, a)
		}
	}
	return accounts
}

func addLoginProfile(_ context.Context, p web.NewLoginProfile) (string, error) {
	n := login.NewProfile{Kind: p.Kind, Name: p.Name}
	return n.Entry().Billing, editLoginList(func(path string, data []byte) ([]byte, error) {
		return login.AddProfile(path, data, n)
	})
}

// removeLoginProfile takes the profile out of the list; with logout, it
// signs the profile out first, which removes what the agent keeps of the
// login. The directory of the profile is left.
func removeLoginProfile(ctx context.Context, name string, logout bool) error {
	if logout {
		list, err := login.LoadList(login.ListPath(os.Getenv))
		if err != nil {
			return err
		}
		kind, _, _ := strings.Cut(name, "-")
		p, err := list.Profile(kind, name)
		if err != nil {
			return err
		}
		cmd := agentProgram(p).Command(ctx, append(slices.Clone(p.Command[1:]), setupArgs(p.Kind, "logout", nil)...)...)
		cmd.Env = profileEnv(p, os.Environ())
		if out, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("ログアウトできませんでした（%v）: %s", err, strings.TrimSpace(string(out)))
		}
	}
	return editLoginList(func(path string, data []byte) ([]byte, error) {
		return login.RemoveProfile(path, data, name)
	})
}

var loginListMu sync.Mutex

// editLoginList changes logins.json, keeping a copy of what was there
// beside it first (logins.json.<time>.bak), so that a change can be undone.
func editLoginList(change func(path string, data []byte) ([]byte, error)) error {
	loginListMu.Lock()
	defer loginListMu.Unlock()
	path := home.Logins(os.Getenv).New
	dir, err := disk.OpenLoginList(path)
	if err != nil {
		return fmt.Errorf("%sの場所を開けません: %w", path, err)
	}
	defer dir.Close()
	name := filepath.Base(path)
	data, err := dir.ReadFile(name)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	next, err := change(path, data)
	if err != nil {
		return err
	}
	if data != nil {
		backup := name + "." + time.Now().Format("20060102-150405.000") + ".bak"
		if err := dir.WriteFile(backup, data, 0o600); err != nil {
			return fmt.Errorf("書き換える前の控え（%s）を置けません: %w", backup, err)
		}
	}
	return dir.WriteFile(name, next, 0o600)
}

// signedIn runs a status command: success means signed in, another exit
// code means not, and a command that cannot run is a problem to show.
func signedIn(cmd *program.Cmd) (bool, error) {
	err := cmd.Run()
	if _, ok := program.ExitCode(err); ok {
		return false, nil
	}
	return err == nil, err
}

func githubLogin() web.LoginAccount {
	gh := program.Gh()
	a := web.LoginAccount{ID: "github", Group: "GitHub", Title: "GitHub", Link: "https://github.com/login/device",
		Check: func(ctx context.Context) (bool, error) {
			return signedIn(gh.Command(ctx, "auth", "status", "--hostname", "github.com"))
		},
		Start: func(ctx context.Context) (*program.Cmd, error) {
			cmd := gh.Command(ctx, "auth", "login", "--hostname", "github.com", "--git-protocol", "https", "--web")
			// The owner opens the page on their own device; nothing opens here.
			cmd.Env = append(os.Environ(), "GH_BROWSER=false", "BROWSER=false", "GH_PROMPT_DISABLED=1")
			return cmd, nil
		},
		After: func(ctx context.Context) error {
			_, err := gh.Output(ctx, "", "auth", "setup-git")
			return err
		},
	}
	a.Missing = func() string {
		if _, err := gh.Find(); err != nil {
			return "GitHubのコマンド（gh）が、この端末に入っていません。"
		}
		return ""
	}
	return a
}

func agentLogin(p login.Profile) web.LoginAccount {
	group, extra, link := "Codex", []string{"--device-auth"}, "https://auth.openai.com/codex/device"
	if p.Kind == caller.Claude {
		group, extra, link = "Claude Code", nil, ""
	}
	command := func(ctx context.Context, word string, rest []string) *program.Cmd {
		cmd := agentProgram(p).Command(ctx, append(slices.Clone(p.Command[1:]), setupArgs(p.Kind, word, rest)...)...)
		cmd.Env = append(profileEnv(p, os.Environ()), "BROWSER=false")
		return cmd
	}
	a := web.LoginAccount{ID: p.Name, Group: group, Title: p.Title(), Link: link,
		Check: func(ctx context.Context) (bool, error) { return signedIn(command(ctx, "status", nil)) },
		Start: func(ctx context.Context) (*program.Cmd, error) {
			if dir := p.Home(os.Getenv); dir != "" {
				if err := disk.MakeLoginDir(dir); err != nil {
					return nil, fmt.Errorf("「%s」の設定の置き場所（%s）を作れません: %w", p.Name, dir, err)
				}
			}
			return command(ctx, "login", extra), nil
		},
	}
	a.Missing = func() string {
		if _, err := agentProgram(p).Find(); err != nil {
			return fmt.Sprintf("%s（%s）が、この端末に入っていません。", group, p.Command[0])
		}
		return ""
	}
	return a
}
