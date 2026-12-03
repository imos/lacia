//go:build !darwin

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/imos/lacia-system/internal/effect/disk"
	"github.com/imos/lacia-system/internal/home"
)

// On Linux and Windows, lacia agent shows the notifications itself
// (--notify). lacia setup --notifier registers it as a second service
// beside the server, with its settings and its state in ~/.lacia/agent.

// notifierParts is what lacia uninstall takes away with the notifier.
const notifierParts = "通知を出す常駐（lacia agent）の登録と、その設定"

// agentLabel names the registration of the agent, as serveLabel names the
// server's.
func agentLabel() string {
	if label := os.Getenv("LACIA_LABEL"); label != "" {
		return label + ".agent"
	}
	return "jp.imoz.lacia.agent"
}

func notifierInstalled() bool {
	return fileExists(filepath.Join(home.Dir(os.Getenv), "agent", "config.json"))
}

// installNotifier writes the settings of the agent, when there are none,
// and registers and starts it. A running agent is stopped first, so that
// the new binary takes its place: Task Scheduler changes no task while it
// runs.
func installNotifier(ctx context.Context, tools *disk.Dir, bin, addr string) error {
	dir, err := tools.MakeSub("agent", 0o700)
	if err != nil {
		return err
	}
	defer dir.Close()
	if err := writeAgentConfig(dir, "http://"+addr); err != nil {
		return err
	}
	def, err := agentDefinition(bin, dir.Path())
	if err != nil {
		return err
	}
	service, label := osPlatform.Service, def.Label
	st, err := service.Status(ctx, label)
	if errors.Is(err, errors.ErrUnsupported) {
		fmt.Printf("この端末には、通知を出す常駐を登録する仕組みがありません（%v）。通知を受け取るときは、%s %sを動かしたままにしてください。\n", err, def.Binary, strings.Join(def.Args, " "))
		return nil
	}
	if err != nil {
		return err
	}
	if st.Foreign {
		return fmt.Errorf("%sは、別のものが置いたファイルのようです。そのままにしました", st.Where)
	}
	if st.Running {
		if err := service.Stop(ctx, label, agentDrain(dir)); err != nil {
			return err
		}
	}
	if _, err := service.Register(ctx, def); err != nil {
		return err
	}
	if err := service.Start(ctx, label, func() error { return nil }); err != nil {
		return err
	}
	fmt.Printf("通知を出す常駐（lacia agent）を登録して起動しました。確認待ちになったタスクと、会議の1分前を、この端末の通知でお知らせします。通知の設定は%sにあります。\n", filepath.Join(dir.Path(), "config.json"))
	return nil
}

// writeAgentConfig writes the settings the menu-bar app of macOS writes,
// for the server of this machine. Settings already there are the owner's,
// and are kept.
func writeAgentConfig(dir *disk.Dir, site string) error {
	if _, err := dir.Lstat("config.json"); !errors.Is(err, os.ErrNotExist) {
		return err
	}
	data, _ := json.MarshalIndent(map[string]any{
		"enabled": true, "task_notifications": true, "meeting_notifications": true,
		"meeting_source": "linked", "exclude_meetings": []any{},
		"site": site, "transport": map[string]string{"url": site},
	}, "", "  ")
	return dir.WriteFile("config.json", append(data, '\n'), 0o600)
}

// agentDrain asks the agent to end, where the OS cannot end it at once,
// and takes the request back after the wait.
func agentDrain(dir *disk.Dir) func() (func() error, error) {
	name := filepath.Join("state", agentStopName)
	return func() (func() error, error) {
		if err := dir.WriteFile(name, nil, 0o600); err != nil {
			return nil, err
		}
		fmt.Println("通知を出す常駐（lacia agent）が止まるのを待っています。30秒ほどかかります。")
		return func() error {
			if err := dir.RemoveFile(name); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
			return nil
		}, nil
	}
}

// uninstallNotifier stops the agent and takes its registration away. The
// settings go with ~/.lacia.
func uninstallNotifier(ctx context.Context, tools *disk.Dir) error {
	service, label := osPlatform.Service, agentLabel()
	st, err := service.Status(ctx, label)
	if errors.Is(err, errors.ErrUnsupported) || err == nil && (!st.Defined || st.Foreign) {
		return nil
	}
	if err != nil {
		return err
	}
	dir, err := tools.MakeSub("agent", 0o700)
	if err != nil {
		return err
	}
	defer dir.Close()
	if err := service.Stop(ctx, label, agentDrain(dir)); err != nil {
		return err
	}
	return service.Unregister(ctx, label)
}
