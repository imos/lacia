package main

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/imos/lacia-system/internal/agentcli"
	"github.com/imos/lacia-system/internal/caller"
	"github.com/imos/lacia-system/internal/effect/disk"
	"github.com/imos/lacia-system/internal/effect/network"
	"github.com/imos/lacia-system/internal/effect/program"
	"github.com/imos/lacia-system/internal/home"
)

// setupTool is a program lacia needs that lacia setup can install when it
// is missing: Git on Windows, gh, Claude Code and Codex. Each comes from
// where its makers distribute it, and is installed only on the owner's word
// (docs/design/install.md#足りないソフトを入れる).
type setupTool struct {
	name, about string
	// from tells what install runs or takes, before the owner is asked.
	from string
	// later tells how to install it by hand, when the owner declines.
	later   string
	install func(ctx context.Context) error
}

// The answers of --install-tools: install what is missing without asking,
// or install nothing. Without the option, lacia setup asks an owner at the
// terminal, and installs nothing when no one is there.
const (
	installToolsYes = "yes"
	installToolsNo  = "no"
)

func checkInstallTools(v string) error {
	switch v {
	case "", installToolsYes, installToolsNo:
		return nil
	}
	return fmt.Errorf("--install-toolsには、yesかnoを指定してください（いまの値: %s）", v)
}

// setUpTools installs, on the owner's word, what this machine lacks of the
// tools lacia uses, and helps the owner log in to GitHub with gh. It is
// run before anything needs them: a new machine may have none.
func setUpTools(ctx context.Context, tools *disk.Dir, o setupOptions) error {
	mode := o.installTools
	owner := ownerTerminal(os.Stdin, os.Stdout) != nil
	if mode == "" && !owner {
		mode = installToolsNo
	}
	// What an earlier run or an installer put where this shell does not
	// look yet counts as installed.
	refreshPath(tools.Path())
	a := newAsker()
	if offerTools(ctx, a, os.Stdout, missingTools(tools, o.agents), mode) {
		refreshPath(tools.Path())
	}
	if owner && mode != installToolsNo {
		return loginGitHub(ctx, a)
	}
	return nil
}

// offerTools asks about each missing tool, installs the ones the owner
// takes, and tells how to install the others later. It reports whether it
// installed any. A tool that fails to install does not stop lacia setup:
// what needs it tells so in its turn.
func offerTools(ctx context.Context, a *asker, out io.Writer, missing []setupTool, mode string) bool {
	if len(missing) == 0 {
		return false
	}
	names := make([]string, len(missing))
	for i, t := range missing {
		names[i] = t.name
	}
	fmt.Fprintf(out, "このパソコンには、わたしが使うソフトのうち、%sが見つかりませんでした。\n", strings.Join(names, "、"))
	installed := false
	for _, t := range missing {
		take := mode == installToolsYes
		if mode == "" {
			answer, err := a.ask(fmt.Sprintf("%s（%s）を入れますか。%s 入れるときはEnterを、入れないときはnを入力してください。", t.name, t.about, t.from), "y", "--install-tools")
			take = err == nil && !strings.HasPrefix(strings.ToLower(strings.TrimSpace(answer)), "n")
		}
		if !take {
			fmt.Fprintf(out, "%sは入れずに進めます。あとで入れるときは、%s\n", t.name, t.later)
			continue
		}
		fmt.Fprintf(out, "%sを入れます。\n", t.name)
		if err := t.install(ctx); err != nil {
			fmt.Fprintf(out, "%sを入れられませんでした: %v\nあとで入れるときは、%s\n", t.name, err, t.later)
			continue
		}
		installed = true
	}
	return installed
}

// missingTools lists what this machine lacks, in the order they are
// needed: Git and gh to make the records, then the agents.
func missingTools(tools *disk.Dir, agents string) []setupTool {
	var missing []setupTool
	if _, err := program.Git().Find(); err != nil {
		if git, ok := gitTool(); ok {
			missing = append(missing, git)
		}
	}
	if _, err := program.Gh().Find(); err != nil {
		missing = append(missing, setupTool{
			name:    "GitHub CLI（gh）",
			about:   "GitHubのコマンドです。記録のリポジトリーを作り、記録を保存するときのログインに使います",
			from:    "GitHubが配布しているものを取得し、チェックサムを確かめてから、" + filepath.Join(tools.Path(), "bin") + "に置きます。",
			later:   "lacia setup --install-tools=yesを実行するか、https://cli.github.com/ の手順で入れてください。",
			install: func(ctx context.Context) error { return installGh(ctx, tools, ghReleases) },
		})
	}
	for _, kind := range agentsToOffer(agents) {
		info := agentcli.Kind(kind).Info()
		from, install := agentInstaller(kind)
		missing = append(missing, setupTool{
			name:    info.Title,
			about:   info.Maker + "のAIです。わたしは、これを通して考えたり、作業したりします",
			from:    info.Maker + "の公式の導入のコマンド（" + from + "）を実行します。",
			later:   "ターミナルで「" + from + "」を実行してください。",
			install: install,
		})
	}
	return missing
}

// agentsToOffer are the agents to offer to install. Where one is installed
// and none was chosen, that one is used alone, as chooseAgents does, so
// nothing more is offered.
func agentsToOffer(agents string) []string {
	claude, codex := installed(caller.Claude), installed(caller.Codex)
	switch agents {
	case caller.Claude:
		if !claude {
			return []string{caller.Claude}
		}
	case caller.Codex:
		if !codex {
			return []string{caller.Codex}
		}
	default:
		if !claude && !codex {
			return []string{caller.Codex, caller.Claude}
		}
	}
	return nil
}

// loginGitHub logs gh in to GitHub, in the browser, when it is installed
// and not logged in, and makes Git use that login: the server pushes the
// records with it (docs/install-guide.md#github-へつなぐ).
func loginGitHub(ctx context.Context, a *asker) error {
	if _, err := program.Gh().Find(); err != nil {
		return nil
	}
	if _, err := program.Gh().Output(ctx, "", "auth", "status", "--hostname", "github.com"); err == nil {
		return nil
	}
	answer, err := a.ask("GitHubにログインしますか。ブラウザーでログインすると、わたしが記録のリポジトリーを作り、記録を保存できるようになります。ログインするときはEnterを、あとにするときはnを入力してください。", "y", "--install-tools=no")
	if err != nil || strings.HasPrefix(strings.ToLower(strings.TrimSpace(answer)), "n") {
		fmt.Println("GitHubへのログインは、あとでgh auth loginとgh auth setup-gitを実行して済ませてください。")
		return nil
	}
	if err := attached(program.Gh().Command(ctx, "auth", "login", "--hostname", "github.com", "--git-protocol", "https", "--web"), ""); err != nil {
		return fmt.Errorf("GitHubにログインできませんでした。gh auth loginを実行してから、lacia setupをもう1度実行してください: %w", err)
	}
	return attached(program.Gh().Command(ctx, "auth", "setup-git"), "")
}

// ghReleases is where gh is taken from: the releases of GitHub CLI.
const ghReleases = "https://github.com/cli/cli/releases"

// installGh takes the latest gh for this machine from base, checks it
// against the checksums of the release, and puts it in the tools
// directory, where refreshPath finds it.
func installGh(ctx context.Context, tools *disk.Dir, base string) error {
	client := network.Internet(10 * time.Minute)
	version, err := latestGh(ctx, client, base)
	if err != nil {
		return err
	}
	asset, err := ghAsset(version)
	if err != nil {
		return err
	}
	download := base + "/download/v" + version + "/"
	sums, err := fetch(ctx, client, download+"gh_"+version+"_checksums.txt")
	if err != nil {
		return err
	}
	archive, err := fetch(ctx, client, download+asset)
	if err != nil {
		return err
	}
	got := sha256.Sum256(archive)
	if want := checksumOf(sums, asset); want == "" || want != hex.EncodeToString(got[:]) {
		return fmt.Errorf("取得した%sが、チェックサムの一覧と合いません", asset)
	}
	gh, err := ghFromArchive(asset, archive)
	if err != nil {
		return err
	}
	if err := tools.WriteFile(ghBinary, gh, 0o755); err != nil {
		return err
	}
	return linkGh(filepath.Join(tools.Path(), ghBinary))
}

// latestGh reads the version of the latest release from where its page
// redirects.
func latestGh(ctx context.Context, client *http.Client, base string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, base+"/latest", nil)
	if err != nil {
		return "", err
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("GitHub CLIの最新のリリースを調べられませんでした: %w", err)
	}
	resp.Body.Close()
	tag := path.Base(resp.Request.URL.Path)
	if resp.StatusCode != http.StatusOK || !strings.HasPrefix(tag, "v") {
		return "", fmt.Errorf("GitHub CLIの最新のリリースを調べられませんでした（%s）", resp.Status)
	}
	return strings.TrimPrefix(tag, "v"), nil
}

// ghAsset is the name of the archive of gh for this machine.
func ghAsset(version string) (string, error) {
	if runtime.GOARCH != "amd64" && runtime.GOARCH != "arm64" {
		return "", fmt.Errorf("この端末のCPU（%s）向けのGitHub CLIは、lacia setupでは入れられません", runtime.GOARCH)
	}
	return "gh_" + version + "_" + ghPlatform + "_" + runtime.GOARCH + ghArchive, nil
}

func fetch(ctx context.Context, client *http.Client, url string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%sを取得できませんでした: %w", url, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%sを取得できませんでした（%s）", url, resp.Status)
	}
	return io.ReadAll(resp.Body)
}

// checksumOf finds the SHA-256 of name in a list in the form of sha256sum.
func checksumOf(sums []byte, name string) string {
	for _, line := range strings.Split(string(sums), "\n") {
		if sum, file, ok := strings.Cut(strings.TrimSpace(line), " "); ok && strings.TrimLeft(file, " *") == name {
			return strings.ToLower(sum)
		}
	}
	return ""
}

// ghFromArchive takes bin/gh, or bin/gh.exe, out of the archive of a
// release, under whatever directory the archive puts it.
func ghFromArchive(asset string, archive []byte) ([]byte, error) {
	isGh := func(name string) bool {
		return path.Base(path.Dir(name)) == "bin" && strings.TrimSuffix(path.Base(name), ".exe") == "gh"
	}
	if strings.HasSuffix(asset, ".zip") {
		r, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
		if err != nil {
			return nil, err
		}
		for _, f := range r.File {
			if isGh(f.Name) {
				rc, err := f.Open()
				if err != nil {
					return nil, err
				}
				defer rc.Close()
				return io.ReadAll(rc)
			}
		}
	} else {
		gz, err := gzip.NewReader(bytes.NewReader(archive))
		if err != nil {
			return nil, err
		}
		r := tar.NewReader(gz)
		for {
			h, err := r.Next()
			if err != nil {
				if errors.Is(err, io.EOF) {
					break
				}
				return nil, err
			}
			if h.Typeflag == tar.TypeReg && isGh(h.Name) {
				return io.ReadAll(r)
			}
		}
	}
	return nil, fmt.Errorf("%sに、ghの実行ファイルが入っていません", asset)
}

// prependPath puts the directories in front of PATH, for the programs
// lacia setup starts after it installed them, leaving out those already
// there.
func prependPath(dirs ...string) {
	current := os.Getenv("PATH")
	have := map[string]bool{}
	for _, dir := range filepath.SplitList(current) {
		have[dir] = true
	}
	var add []string
	for _, dir := range dirs {
		if dir != "" && !have[dir] {
			add = append(add, dir)
			have[dir] = true
		}
	}
	if len(add) > 0 {
		os.Setenv("PATH", strings.Join(append(add, current), string(os.PathListSeparator)))
	}
}

// userBin is where the installers of Claude Code and Codex put them.
func userBin() string { return filepath.Join(home.User(os.Getenv), ".local", "bin") }
