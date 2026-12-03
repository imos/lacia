package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"

	"github.com/imos/lacia-system/internal/effect/disk"
	"github.com/imos/lacia-system/internal/effect/program"
)

// Windows takes lacia from a release with install.ps1, as macOS and Linux
// do with install.sh. A machine set up from a clone of the source with
// install-windows.ps1 is built from that source again (docs/windows-trial.md).
// These are the steps of lacia setup, lacia update and lacia uninstall on
// Windows; install_other.go holds what macOS and Linux do in their place.

const (
	installScript   = "https://raw.githubusercontent.com/imos/lacia-system/main/install.ps1"
	installedBinary = windowsBinary
	previousBinary  = windowsPrevious
	windowsBinary   = "bin/lacia.exe"
	windowsNext     = "bin/lacia.next.exe"
	windowsPrevious = "bin/lacia.previous.exe"
	// unreleasedBuild is what lacia update --check says of a binary that is
	// not a release.
	unreleasedBuild = "この実行ファイルは、リリースではないビルドです。新しいリリースとは比べられません。ソースから入れた端末では、更新したいコミットをソースで取り出してから、lacia updateを実行してください。"
	// commandLink is the link to lacia that lacia uninstall takes away.
	// Windows puts the tools directory in PATH instead.
	commandLink = ""
)

// Closing the handle releases the lock even after the updater crashes.
func acquireInstallLock(tools *disk.Dir) (func(), error) {
	file, err := tools.OpenLock("install.lock", 0o600)
	if err != nil {
		return nil, err
	}
	var position windows.Overlapped
	if err := windows.LockFileEx(windows.Handle(file.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, &position); err != nil {
		file.Close()
		if errors.Is(err, windows.ERROR_LOCK_VIOLATION) {
			return nil, errors.New("レイシアの導入または更新が進んでいます。終わってから、もう一度実行してください")
		}
		return nil, fmt.Errorf("導入や更新のためにロックを取れませんでした: %w", err)
	}
	return func() { file.Close() }, nil
}

// trialFlags are the options of lacia setup for the trial.
func trialFlags(fs *flag.FlagSet, o *setupOptions) {
	fs.StringVar(&o.windowsSource, "windows-source", "", "Windowsの試験版をビルドしたソースの絶対パスです")
	fs.BoolVar(&o.windowsUpdate, "windows-update", false, "Windowsの試験版を更新します。自動起動の登録を引き継ぎます")
}

// putOnPath puts the tools directory in PATH while lacia setup runs, so that
// what it starts finds lacia.
func putOnPath(bin string) (func(), error) {
	oldPath := os.Getenv("PATH")
	os.Setenv("PATH", filepath.Dir(bin)+string(os.PathListSeparator)+oldPath)
	return func() { os.Setenv("PATH", oldPath) }, nil
}

// updateTrial is lacia update of a machine set up from the source with
// install-windows.ps1: it builds the commit taken out in the source. A
// machine set up from a release is left to the install script.
func updateTrial(ctx context.Context, tools *disk.Dir) (bool, error) {
	if !fileExists(filepath.Join(tools.Path(), "windows-source")) {
		return false, nil
	}
	return true, updateWindowsTrial(ctx, tools)
}

// runInstallScript runs install.ps1 in Windows PowerShell, as the line of
// the install guide does. lacia setup of the new binary finds the settings
// of this machine and asks nothing.
func runInstallScript(ctx context.Context, _ *disk.Dir, script string) error {
	if strings.ContainsAny(script, "'\"`") {
		return fmt.Errorf("導入のスクリプトのURL（%s）に、使えない文字があります", script)
	}
	powershell, err := program.PowerShell()
	if err != nil {
		return err
	}
	return attached(powershell.Command(ctx, "-NoLogo", "-NoProfile", "-ExecutionPolicy", "Bypass", "-Command",
		"& ([scriptblock]::Create((Invoke-RestMethod -UseBasicParsing -Uri '"+script+"')))"), "")
}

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

// prepareBinaryUpdate stops the server before its binary is replaced, and
// returns what puts the previous one back when lacia setup fails.
func prepareBinaryUpdate(ctx context.Context, tools *disk.Dir, root string) (func(replaced bool) error, error) {
	update, err := prepareWindowsBinaryUpdate(ctx, tools, root)
	return func(replaced bool) error { return update.recover(ctx, tools, replaced) }, err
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
	wasRunning, err := stopForUpdate(ctx, update.config)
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
		if _, err := stopForUpdate(ctx, update.config); err != nil {
			return fmt.Errorf("ひとつ前の実行ファイルへ戻す前に、新しいサーバーを停止できませんでした: %w", err)
		}
		if err := restoreWindowsBinary(tools); err != nil {
			return fmt.Errorf("ひとつ前の実行ファイルへ戻せませんでした: %w", err)
		}
	}
	if update.wasRunning {
		if err := startServing(ctx, update.config); err != nil {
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

// replaceBinary puts self at the installed binary, keeping the one it
// replaces.
func replaceBinary(tools *disk.Dir, self string) error {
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

// checkUninstall refuses to take away the tools directory from the binary
// in it: Windows may keep the file backing this process open until it exits.
func checkUninstall(dir string) error {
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
	if disk.Within(resolved, self) {
		return fmt.Errorf("Windowsでは、いま使っている実行ファイルを消せません。%sを別のフォルダーへコピーし、そのコピーでuninstallを実行してください", self)
	}
	return nil
}
