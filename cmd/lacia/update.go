package main

import (
	"context"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/imos/lacia-system/internal/effect/disk"
	"github.com/imos/lacia-system/internal/effect/program"
	"github.com/imos/lacia-system/internal/home"
	"github.com/imos/lacia-system/internal/update"
)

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
	if handled, err := updateTrial(ctx, tools); handled {
		return err
	}
	src := filepath.Join(tools.Path(), "src")
	if !pathExists(src) {
		script, err := installScriptURL()
		if err != nil {
			return err
		}
		// Read before the installer replaces this binary: after it, the
		// releases are no longer above the version in use.
		var fixes []string
		if update.Comparable(release) {
			if notice, err := findUpdate(ctx, time.Now()); err == nil {
				fixes = notice.Fixes
			}
		}
		if err := runInstallScript(ctx, tools, script); err != nil {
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
	return installFromClone(ctx, src)
}

// installScriptURL is the install script of this OS that lacia update runs
// again. LACIA_INSTALL_URL replaces it, for a test against a script served
// from this machine; the script then takes the release from where
// LACIA_DOWNLOAD_URL says.
func installScriptURL() (string, error) {
	script := os.Getenv("LACIA_INSTALL_URL")
	if script == "" {
		return installScript, nil
	}
	if u, err := url.Parse(script); err == nil && (u.Scheme == "https" || u.Scheme == "http" && (u.Hostname() == "127.0.0.1" || u.Hostname() == "localhost")) {
		return script, nil
	}
	return "", fmt.Errorf("LACIA_INSTALL_URLには、https://で始まるURLを指定してください")
}

// installFromClone does what make install does, without make: it builds
// lacia in the clone with the Go of this machine, and runs lacia setup of
// the new binary, which puts it in place.
func installFromClone(ctx context.Context, src string) error {
	if _, err := program.Go().Find(); err != nil {
		return fmt.Errorf("Goが見つかりません。https://go.dev/dl/ から入れてから、もう1度実行してください: %w", err)
	}
	build, err := disk.TempDir("lacia-build-")
	if err != nil {
		return err
	}
	defer disk.RemoveTempDir(build)
	// With a directory as the output, go build names the binary for the
	// OS, as lacia or lacia.exe.
	if err := attached(program.Go().Command(ctx, "build", "-o", build+string(filepath.Separator), "./cmd/lacia"), src); err != nil {
		return fmt.Errorf("%sでlaciaをビルドできませんでした: %w", src, err)
	}
	entries, err := os.ReadDir(build)
	if err != nil || len(entries) != 1 {
		return fmt.Errorf("%sに、ビルドした実行ファイルが見つかりません: %v", build, err)
	}
	return attached(program.Lacia(filepath.Join(build, entries[0].Name())).Command(ctx, "setup"), src)
}

// explainUpdate prints what a conversation needs to tell the owner about the
// releases above this binary. It reads, and changes nothing.
func explainUpdate(ctx context.Context, out io.Writer, since string) error {
	if !update.Comparable(release) {
		if since != "" || cloneSource() == "" {
			fmt.Fprintln(out, unreleasedBuild)
			return nil
		}
		now := time.Now()
		notice, err := findDevelopment(ctx, now)
		if err != nil {
			return err
		}
		fmt.Fprint(out, notice.Explain(now))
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
	if err := checkUninstall(dir); err != nil {
		return err
	}
	root, _ := machineRoot()
	src := filepath.Join(dir, "src")
	if info, err := os.Lstat(src); err == nil && info.IsDir() {
		if changes, _ := program.Git().Output(ctx, src, "status", "--porcelain"); len(strings.TrimSpace(string(changes))) > 0 && !*yes {
			return fmt.Errorf("%sに、コミットしていない変更があります。残すものを別の場所へ移してから実行するか、消してよろしければ--yesを付けてください", src)
		}
	}
	fmt.Printf("次のものを消します。記録（%s）と、GitHubのリポジトリーは残します。\n  ログインのときにサーバーを起動する登録\n  %s\n", orNone(root), dir)
	if commandLink != "" {
		fmt.Println("  " + commandLink)
	}
	if notifierInstalled() {
		fmt.Println("  " + notifierParts)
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
	if err := stopServing(ctx, serveLabel(), nil); err != nil {
		return err
	}
	if notifierInstalled() {
		tools, err := disk.OpenTools(dir)
		if err != nil {
			return err
		}
		err = uninstallNotifier(ctx, tools)
		tools.Close()
		if err != nil {
			return err
		}
	}
	for _, name := range []string{"lacia", "gh"} {
		if link, err := os.Readlink(filepath.Join(home.User(os.Getenv), ".local", "bin", name)); err == nil && disk.Within(dir, link) {
			if err := disk.UnlinkCommand(name); err != nil {
				return err
			}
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
