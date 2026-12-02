package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/imos/lacia-system/internal/effect/disk"
	"github.com/imos/lacia-system/internal/effect/program"
	"github.com/imos/lacia-system/internal/home"
	"github.com/imos/lacia-system/internal/update"
)

const installScript = "https://raw.githubusercontent.com/imos/lacia-system/main/install.sh"

// runUpdate runs the way in that set this machine up once more: make install
// in the clone at ~/.lacia/src, or the install script. Either ends in lacia
// setup of the new binary, which replaces this one.
func runUpdate(args []string) error {
	fs := commandFlags("update")
	check := fs.Bool("check", false, "更新せずに、新しいリリースがあるかと、更新が記録に及ぼす変化を表示します")
	since := fs.String("since", "", "--checkと一緒に使います。このバージョンからいまのバージョンまでに入ったリリースの説明と、記録の直しを表示します")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 || *since != "" && !*check {
		return usageError("update")
	}
	ctx := context.Background()
	if *check {
		return explainUpdate(ctx, os.Stdout, *since)
	}
	tools, err := disk.OpenTools(home.Dir(os.Getenv))
	if err != nil {
		return err
	}
	defer tools.Close()
	if runtime.GOOS == "windows" {
		return updateWindowsTrial(ctx, tools)
	}
	src := filepath.Join(tools.Path(), "src")
	if !pathExists(src) {
		if _, err := program.Curl().Output(ctx, "", "--proto", "=https", "--tlsv1.2", "-fsSL", "-o", filepath.Join(tools.Path(), "tmp", "install.sh"), "--create-dirs", installScript); err != nil {
			return fmt.Errorf("導入のスクリプトを取得できませんでした: %w", err)
		}
		defer tools.Remove("tmp/install.sh")
		// Read before the installer replaces this binary: after it, the
		// releases are no longer above the version in use.
		var fixes []string
		if update.Comparable(release) {
			if notice, err := findUpdate(ctx, time.Now()); err == nil {
				fixes = notice.Fixes
			}
		}
		if err := attached(program.Sh().Command(ctx, filepath.Join(tools.Path(), "tmp", "install.sh")), ""); err != nil {
			return err
		}
		if len(fixes) > 0 {
			// An owner who updates at the terminal has no conversation
			// that goes on to fix the records.
			fmt.Printf("入れたリリース（%s）には、記録の直しがあります。会話から更新したときは、わたしが続けて行います。ターミナルで更新したときは、わたしに「更新のあとの直しをして」とお伝えください。手順は、lacia update --check --since %sで読めます。\n", strings.Join(fixes, "、"), release)
		}
		return nil
	}
	git := program.Git()
	if changes, err := git.Output(ctx, src, "status", "--porcelain"); err != nil {
		return err
	} else if len(strings.TrimSpace(string(changes))) > 0 {
		fmt.Printf("%sに手元の変更があるので、取得せずに、いまあるものをビルドします。\n", src)
	} else if _, err := git.Output(ctx, src, "rev-parse", "--abbrev-ref", "@{upstream}"); err == nil {
		if err := attached(git.Command(ctx, "pull", "--ff-only"), src); err != nil {
			return err
		}
	}
	return attached(program.Make().Command(ctx, "install"), src)
}

// explainUpdate prints what a conversation needs to tell the owner about the
// releases above this binary. It reads, and changes nothing.
func explainUpdate(ctx context.Context, out io.Writer, since string) error {
	if !update.Comparable(release) {
		if runtime.GOOS == "windows" {
			fmt.Fprintln(out, "この実行ファイルは、ソースから作ったWindowsの試験版です。更新したいコミットをソースで取り出してから、lacia updateを実行してください。")
			return nil
		}
		fmt.Fprintln(out, "この実行ファイルは、リリースではないビルドです。新しいリリースとは比べられません。クローンから入れた端末では、lacia updateが、クローンの取得元の変更を取り込んでビルドし直します。")
		return nil
	}
	if since != "" && !update.Comparable(since) {
		return fmt.Errorf("--sinceには、v0.1.3のようなバージョンを指定してください")
	}
	releases, installed, err := updateFacts(ctx)
	if err != nil {
		return err
	}
	now := time.Now()
	notice := update.Check(release, releases, installed, now)
	if since != "" {
		notice = update.Updated(since, release, releases, installed)
	}
	fmt.Fprint(out, notice.Explain(now))
	return nil
}

// attached runs the command with this terminal, so that its questions and
// what it prints reach the person.
func attached(cmd *program.Cmd, dir string) error {
	cmd.Dir, cmd.Stdin, cmd.Stdout, cmd.Stderr = dir, os.Stdin, os.Stdout, os.Stderr
	return cmd.Run()
}

// runUninstall takes away what lacia setup put on this machine: the
// registration of the server, the notifier, the link in ~/.local/bin and
// ~/.lacia. The records, and the repository on GitHub, are left.
func runUninstall(args []string) error {
	fs := commandFlags("uninstall")
	yes := fs.Bool("yes", false, "確かめずに消します")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return usageError("uninstall")
	}
	ctx := context.Background()
	dir := home.Dir(os.Getenv)
	if runtime.GOOS == "windows" {
		if err := checkWindowsUninstall(dir); err != nil {
			return err
		}
	}
	root, _ := machineRoot()
	src := filepath.Join(dir, "src")
	if info, err := os.Lstat(src); err == nil && info.IsDir() {
		if changes, _ := program.Git().Output(ctx, src, "status", "--porcelain"); len(strings.TrimSpace(string(changes))) > 0 && !*yes {
			return fmt.Errorf("%sに、コミットしていない変更があります。残すものを別の場所へ移してから実行するか、消してよろしければ--yesを付けてください", src)
		}
	}
	fmt.Printf("次のものを消します。記録（%s）と、GitHubのリポジトリーは残します。\n  ログインのときにサーバーを起動する登録\n  %s\n", orNone(root), dir)
	if runtime.GOOS != "windows" {
		fmt.Println("  ~/.local/bin/lacia のリンク")
	}
	if notifierInstalled() {
		fmt.Println("  通知アプリと、その設定")
	}
	if !*yes {
		answer, err := newAsker().ask("消してよろしければ、yesと入力してください。", "", "--yes")
		if err != nil {
			return err
		}
		if answer != "yes" {
			return fmt.Errorf("何も消さずに止めました")
		}
	}
	if err := stopServing(ctx, serveLabel()); err != nil {
		return err
	}
	if notifierInstalled() {
		tools, err := disk.OpenTools(dir)
		if err != nil {
			return err
		}
		err = withNotifierSource(tools, func(src string) error { return manage(ctx, src, "uninstall", "--remove-state") })
		tools.Close()
		if err != nil {
			return err
		}
	}
	if link, err := os.Readlink(filepath.Join(home.User(os.Getenv), ".local", "bin", "lacia")); err == nil && within(dir, link) {
		if err := disk.UnlinkCommand(); err != nil {
			return err
		}
	}
	if err := disk.RemoveTools(dir); err != nil {
		return err
	}
	fmt.Println("消しました。記録は残っています。")
	return nil
}

func orNone(s string) string {
	if s == "" {
		return "ありません"
	}
	return s
}
