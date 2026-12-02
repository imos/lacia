package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/imos/lacia-system/internal/effect/disk"
	"github.com/imos/lacia-system/internal/home"
)

const windowsTaskMissing = "missing"
const windowsTaskDisabled = "1"
const windowsTaskQueued = "2"
const windowsTaskRunning = "4"

func keepWindowsServing(ctx context.Context, c *serveConfig, bin string, autostart, replaced bool) error {
	task, err := windowsTask(serveLabel())
	if err != nil {
		return err
	}
	state, err := task.call(ctx, "state", "")
	if err != nil {
		return err
	}
	if !autostart {
		return removeWindowsTask(ctx, task, c, state)
	}
	if replaced && (state == windowsTaskMissing || state == windowsTaskDisabled) {
		fmt.Println("Windowsには自動起動の有効な登録がありません。自動で起動するときは、lacia setupを実行してください。")
		return nil
	}
	if windowsTaskActive(state) {
		return nil
	}
	bin, err = filepath.Abs(bin)
	if err != nil {
		return err
	}
	config, err := filepath.Abs(*c.str("config"))
	if err != nil {
		return err
	}
	stateDir, err := filepath.Abs(*c.str("state"))
	if err != nil {
		return err
	}
	tools, err := filepath.Abs(home.Dir(os.Getenv))
	if err != nil {
		return err
	}
	definition, err := windowsServeTaskXML(task.sid, bin, tools, config, stateDir, c.root)
	if err != nil {
		return err
	}
	if _, err := task.call(ctx, "register", definition); err != nil {
		return err
	}
	if err := startWindowsTask(ctx, task, c); err != nil {
		return err
	}
	fmt.Println("Windowsにログオンしたとき、わたしのサーバーが自動で起動するようにしました。")
	return nil
}

func windowsTaskActive(state string) bool {
	return state == windowsTaskRunning || state == windowsTaskQueued
}

// stopWindowsServingForUpdate leaves the login registration in place. The
// installer will start it after the binary was replaced or restored.
func stopWindowsServingForUpdate(ctx context.Context, c *serveConfig) (bool, error) {
	task, err := windowsTask(serveLabel())
	if err != nil {
		return false, err
	}
	state, err := task.call(ctx, "state", "")
	if err != nil || !windowsTaskActive(state) {
		return false, err
	}
	return true, waitForWindowsTaskExit(ctx, task, c)
}

func startWindowsServing(ctx context.Context, c *serveConfig) error {
	task, err := windowsTask(serveLabel())
	if err != nil {
		return err
	}
	return startWindowsTask(ctx, task, c)
}

func startWindowsTask(ctx context.Context, task windowsServeTask, c *serveConfig) error {
	instance, err := task.call(ctx, "start", "")
	if err != nil {
		return err
	}
	err = waitServing(c.value("addr"))
	if err == nil || instance == "" {
		return err
	}
	// A failed update must be able to restore the previous executable.
	// Stop only the instance this attempt started.
	cleanup, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if _, stopErr := task.call(cleanup, "stop-started", instance); stopErr != nil {
		return errors.Join(err, stopErr)
	}
	_, waitErr := task.call(cleanup, "wait", "")
	return errors.Join(err, waitErr)
}

func removeWindowsServing(ctx context.Context, label string) error {
	task, err := windowsTask(label)
	if err != nil {
		return err
	}
	state, err := task.call(ctx, "state", "")
	if err != nil || state == windowsTaskMissing {
		return err
	}
	var c *serveConfig
	if windowsTaskActive(state) {
		c, err = loadServeConfig(nil)
		if err != nil {
			return err
		}
	}
	return removeWindowsTask(ctx, task, c, state)
}

func removeWindowsTask(ctx context.Context, task windowsServeTask, c *serveConfig, state string) error {
	if windowsTaskActive(state) {
		if err := waitForWindowsTaskExit(ctx, task, c); err != nil {
			return err
		}
	}
	if state == windowsTaskMissing {
		return nil
	}
	if _, err := task.call(ctx, "remove", ""); err != nil {
		return err
	}
	fmt.Println("Windowsにログオンしたときにサーバーを起動する登録を外しました。")
	return nil
}

func waitForWindowsTaskExit(ctx context.Context, task windowsServeTask, c *serveConfig) error {
	state, err := disk.OpenTools(*c.str("state"))
	if err != nil {
		return err
	}
	defer state.Close()
	err = state.CreateNew(restartRequestFile, nil, 0o600)
	created := err == nil
	if err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	wait, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	if _, err := task.call(wait, "wait", ""); err != nil {
		if created {
			cancelErr := state.RemoveFile(restartRequestFile)
			if !errors.Is(cancelErr, os.ErrNotExist) {
				err = errors.Join(err, cancelErr)
			}
		}
		return fmt.Errorf("処理が終わるまで待ちましたが、サーバーはまだ停止していません。処理が終わってからもう一度お試しください: %w", err)
	}
	// If the task stopped without reading the marker, do not leave it for
	// its next instance to consume.
	if created {
		if err := state.RemoveFile(restartRequestFile); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

// Task Scheduler does not redirect standard streams to a log file. Keep a
// local copy of the server's diagnostics, in the same place as on macOS.
func openWindowsServeLog() (*os.File, error) {
	tools, err := disk.OpenTools(home.Dir(os.Getenv))
	if err != nil {
		return nil, err
	}
	defer tools.Close()
	if err := tools.MkdirAll("logs"); err != nil {
		return nil, err
	}
	const name = "logs/serve.log"
	info, err := tools.Lstat(name)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if err == nil && info.Mode().IsRegular() && info.Size() >= maxServeLog {
		if err := tools.Rename(name, "logs/serve.log.1"); err != nil {
			return nil, err
		}
	}
	return tools.OpenAppend(name, 0o600)
}

func prepareWindowsServe(args []string) ([]string, error) {
	// Task Scheduler creates its own environment at logon. Restore the
	// tools directory from the definition, including a custom LACIA_HOME.
	if len(args) != 0 && args[0] == "--windows-task-home" {
		if len(args) < 2 || !filepath.IsAbs(args[1]) {
			return nil, errors.New("自動起動の定義に、道具の置き場所の絶対パスがありません")
		}
		if err := os.Setenv("LACIA_HOME", args[1]); err != nil {
			return nil, err
		}
		args = args[2:]
	}
	file, err := os.Executable()
	if err != nil {
		return nil, err
	}
	// Keep the owner's normal PATH and make the installed lacia visible to
	// the agents that the scheduled server starts.
	path := filepath.Dir(file) + string(os.PathListSeparator) + os.Getenv("PATH")
	return args, os.Setenv("PATH", path)
}
