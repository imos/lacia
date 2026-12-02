package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/imos/lacia-system/internal/effect/disk"
	"github.com/imos/lacia-system/internal/effect/program"
)

const (
	windowsBinary   = "bin/lacia.exe"
	windowsNext     = "bin/lacia.next.exe"
	windowsPrevious = "bin/lacia.previous.exe"
)

func updateWindowsTrial(ctx context.Context, tools *disk.Dir) error {
	data, err := tools.ReadFile("windows-source")
	if errors.Is(err, os.ErrNotExist) {
		return errors.New("試験版のソースが登録されていません。更新するコミットを選んだソースでinstall-windows.ps1を実行してください")
	}
	if err != nil {
		return err
	}
	src := string(data)
	if !filepath.IsAbs(src) {
		return fmt.Errorf("試験版のソース（%s）を絶対パスで指定してください", src)
	}
	git := program.Git()
	// The script checks again before building, but it must already be clean
	// before we run it as a program.
	changes, err := git.Output(ctx, src, "status", "--porcelain", "--untracked-files=all", "--ignored=matching")
	if err != nil {
		return fmt.Errorf("ソース（%s）の状態を確かめられませんでした: %w", src, err)
	}
	if len(changes) != 0 {
		return fmt.Errorf("試験版のソース（%s）にローカルのファイルがあります。変更のないチェックアウトで実行してください", src)
	}
	commit, err := git.Output(ctx, src, "rev-parse", "--verify", "HEAD")
	if err != nil {
		return fmt.Errorf("ソース（%s）で更新するコミットを読めませんでした: %w", src, err)
	}
	powershell, err := program.PowerShell()
	if err != nil {
		return err
	}
	fmt.Printf("ソース（%s）のコミット%sでビルドします。\n", src, strings.TrimSpace(string(commit)))
	return attached(powershell.Command(ctx, "-NoLogo", "-NoProfile", "-File",
		filepath.Join(src, "install-windows.ps1"), "-Commit", strings.TrimSpace(string(commit)), "-Update"), src)
}

type windowsBinaryUpdate struct {
	config     *serveConfig
	wasRunning bool
	hadBinary  bool
}

func prepareWindowsBinaryUpdate(ctx context.Context, tools *disk.Dir, root string) (windowsBinaryUpdate, error) {
	var update windowsBinaryUpdate
	// A process interrupted between the two renames can leave only the previous binary.
	hadBinary, err := recoverInterruptedWindowsSwap(tools)
	if err != nil || !hadBinary {
		return update, err
	}
	self, err := os.Executable()
	if err != nil || sameBinary(filepath.Join(tools.Path(), windowsBinary), self) {
		return update, err
	}
	update.hadBinary = true
	update.config, err = loadServeConfig([]string{"--root", root})
	if err != nil {
		return update, err
	}
	wasRunning, err := stopWindowsServingForUpdate(ctx, update.config)
	if err != nil {
		return update, err
	}
	update.wasRunning = wasRunning
	// A server started by hand is not visible to Task Scheduler. Check
	// before replacing its executable or mistaking it for the new server.
	unlock, err := lockServeState(update.config)
	if err != nil {
		return update, errors.Join(err, update.recover(ctx, tools, false))
	}
	unlock()
	return update, nil
}

func (update windowsBinaryUpdate) recover(ctx context.Context, tools *disk.Dir, replaced bool) error {
	if update.hadBinary && replaced {
		if _, err := stopWindowsServingForUpdate(ctx, update.config); err != nil {
			return fmt.Errorf("ひとつ前の実行ファイルへ戻す前に、新しいサーバーを停止できませんでした: %w", err)
		}
		if err := restoreWindowsBinary(tools); err != nil {
			return fmt.Errorf("ひとつ前の実行ファイルへ戻せませんでした: %w", err)
		}
	}
	if update.wasRunning {
		if err := startWindowsServing(ctx, update.config); err != nil {
			return fmt.Errorf("ひとつ前のサーバーを起動し直せませんでした: %w", err)
		}
	}
	return nil
}

func recoverInterruptedWindowsSwap(tools *disk.Dir) (bool, error) {
	if fileExists(filepath.Join(tools.Path(), windowsBinary)) {
		return true, nil
	}
	if !fileExists(filepath.Join(tools.Path(), windowsPrevious)) {
		return false, nil
	}
	return true, tools.Rename(windowsPrevious, windowsBinary)
}

func installWindowsBinary(tools *disk.Dir, self string) error {
	if err := copyInto(tools, self, windowsNext); err != nil {
		return err
	}
	defer tools.Remove(windowsNext)
	hadBinary, err := recoverInterruptedWindowsSwap(tools)
	if err != nil {
		return err
	}
	// Windows can deny replacement of an executable while it is running.
	// Move it aside before moving the new file to the fixed path.
	if hadBinary {
		if err := tools.Rename(windowsBinary, windowsPrevious); err != nil {
			return err
		}
	}
	if err := tools.Rename(windowsNext, windowsBinary); err != nil {
		if hadBinary {
			return errors.Join(err, tools.Rename(windowsPrevious, windowsBinary))
		}
		return err
	}
	return nil
}

func restoreWindowsBinary(tools *disk.Dir) error {
	if err := tools.Rename(windowsBinary, windowsNext); err != nil {
		return err
	}
	if err := tools.Rename(windowsPrevious, windowsBinary); err != nil {
		return errors.Join(err, tools.Rename(windowsNext, windowsBinary))
	}
	return tools.Remove(windowsNext)
}

// Windows may keep the file backing this process open until it exits.
func checkWindowsUninstall(dir string) error {
	self, err := os.Executable()
	if err != nil {
		return err
	}
	self, err = filepath.EvalSymlinks(self)
	if err != nil {
		return err
	}
	resolved, err := filepath.EvalSymlinks(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if within(resolved, self) {
		return fmt.Errorf("Windowsでは、いま使っている実行ファイルを消せません。%sを別のフォルダーへコピーし、そのコピーでuninstallを実行してください", self)
	}
	return nil
}

func sameBinary(target, self string) bool {
	installed, err := os.Stat(target)
	if err != nil {
		return false
	}
	running, err := os.Stat(self)
	return err == nil && os.SameFile(installed, running)
}
