package main

import (
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"

	"github.com/imos/lacia-system/internal/effect/disk"
	"github.com/imos/lacia-system/internal/home"
)

const maxServeLog = 10 << 20

// This rotation redirects file descriptors inherited from launchd.
func rotateServeLog(*disk.Dir, int64, ...*os.File) error { return nil }

// prepareServe takes the places from the arguments Task Scheduler passes,
// and copies the server's log to a file. The returned function closes it.
func prepareServe(args []string) ([]string, func(), error) {
	args, err := prepareWindowsServe(args)
	if err != nil {
		return nil, nil, err
	}
	log, err := openWindowsServeLog()
	if err != nil {
		slog.Warn("log: could not open the server log", "error", err)
		return args, func() {}, nil
	}
	slog.SetDefault(slog.New(slog.NewTextHandler(io.MultiWriter(log, os.Stderr), nil)))
	return args, func() { log.Close() }, nil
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

// prepareAgent takes the places from the arguments Task Scheduler passes,
// as for the server.
func prepareAgent(args []string) ([]string, error) { return prepareWindowsServe(args) }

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
