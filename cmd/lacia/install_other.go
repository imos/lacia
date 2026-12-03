//go:build !windows

package main

import (
	"context"
	"flag"
	"fmt"
	"path/filepath"

	"github.com/imos/lacia-system/internal/effect/disk"
	"github.com/imos/lacia-system/internal/effect/program"
)

// These are the steps of lacia setup, lacia update and lacia uninstall that
// differ on macOS and Linux from Windows (install_windows.go).

const (
	installScript   = "https://raw.githubusercontent.com/imos/lacia-system/main/install.sh"
	installedBinary = "bin/lacia"
	previousBinary  = "bin/lacia.previous"
	unreleasedBuild = "この実行ファイルは、リリースではないビルドです。新しいリリースとは比べられません。クローンから入れた端末では、lacia updateが、クローンの取得元の変更を取り込んでビルドし直します。"
	commandLink     = "~/.local/bin/lacia のリンク"
)

// acquireInstallLock has nothing to hold: a binary in use is replaced by a
// rename, which a lacia setup run at the same time cannot break.
func acquireInstallLock(*disk.Dir) (func(), error) { return func() {}, nil }

// prepareBinaryUpdate has nothing to prepare: the running server keeps the
// file it started from, and starts the new one when it restarts.
func prepareBinaryUpdate(context.Context, *disk.Dir, string) (func(replaced bool) error, error) {
	return func(bool) error { return nil }, nil
}

func trialFlags(*flag.FlagSet, *setupOptions) {}

// putOnPath links the binary from ~/.local/bin, which the shell finds.
func putOnPath(bin string) (func(), error) { return func() {}, disk.LinkCommand("lacia", bin) }

// updateTrial leaves lacia update to the install script or the clone.
func updateTrial(context.Context, *disk.Dir) (bool, error) { return false, nil }

// runInstallScript takes the install script and runs it with sh, as the
// line of the install guide does. Its arguments are none: lacia setup of the
// new binary finds the settings of this machine and asks nothing.
func runInstallScript(ctx context.Context, tools *disk.Dir, script string) error {
	proto := "=https"
	if script[:5] == "http:" {
		proto = "=http"
	}
	file := filepath.Join(tools.Path(), "tmp", "install.sh")
	if _, err := program.Curl().Output(ctx, "", "--proto", proto, "--tlsv1.2", "-fsSL", "-o", file, "--create-dirs", script); err != nil {
		return fmt.Errorf("導入のスクリプトを取得できませんでした: %w", err)
	}
	defer tools.Remove("tmp/install.sh")
	return attached(program.Sh().Command(ctx, file), "")
}

// replaceBinary puts self at the installed binary, keeping the one it
// replaces as lacia.previous. The new file is moved into place by a rename,
// so a server that starts at that moment finds one or the other whole, and
// a signed file is never changed where it lies.
func replaceBinary(tools *disk.Dir, self string) error {
	if err := copyInto(tools, self, "bin/lacia.next"); err != nil {
		return err
	}
	if target := filepath.Join(tools.Path(), installedBinary); fileExists(target) {
		if err := copyInto(tools, target, previousBinary); err != nil {
			return err
		}
	}
	return tools.Rename("bin/lacia.next", "bin/lacia")
}

func checkUninstall(string) error { return nil }
