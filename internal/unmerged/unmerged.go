// Package unmerged finds the changes of a task that are still only in its
// working files: what is not committed, and what the default branch lacks.
package unmerged

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/imos/lacia-system/internal/effect/program"
)

// maxDepth is how far below the task's directory a checkout is looked for.
const maxDepth = 4

// Find describes the checkouts of the task under the records' local/, one line
// each. Checkouts whose origin is another directory or missing are fixtures
// and build copies, and are left out. So are detached commits, which are made
// to compare or build and not to be merged.
func Find(ctx context.Context, root, id string) []string {
	var found []string
	fetched := map[string]error{}
	for _, dir := range checkouts(root, id) {
		url, err := git(ctx, dir, "config", "--get", "remote.origin.url")
		if err != nil || !onServer(url) {
			continue
		}
		state := describe(ctx, dir, fetched)
		if ctx.Err() != nil {
			return append(found, "時間がかかったので、残りは調べていません。")
		}
		if state != "" {
			rel, _ := filepath.Rel(root, dir)
			found = append(found, fmt.Sprintf("`%s`：%s", filepath.ToSlash(rel), state))
		}
	}
	return found
}

func checkouts(root, id string) []string {
	var dirs []string
	for _, parent := range []string{"local", filepath.Join("local", "worktrees")} {
		entries, _ := os.ReadDir(filepath.Join(root, parent))
		for _, entry := range entries {
			if entry.IsDir() && (entry.Name() == id || strings.HasPrefix(entry.Name(), id+"-")) {
				dirs = append(dirs, walk(filepath.Join(root, parent, entry.Name()))...)
			}
		}
	}
	return dirs
}

func walk(top string) []string {
	var dirs []string
	// An unreadable directory is skipped: the list is a help, not a check.
	_ = filepath.WalkDir(top, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || !entry.IsDir() {
			return nil
		}
		if _, err := os.Lstat(filepath.Join(path, ".git")); err == nil {
			dirs = append(dirs, path)
			return filepath.SkipDir
		}
		rel, _ := filepath.Rel(top, path)
		if entry.Name() == "node_modules" || strings.Count(rel, string(filepath.Separator)) >= maxDepth-1 {
			return filepath.SkipDir
		}
		return nil
	})
	return dirs
}

func describe(ctx context.Context, dir string, fetched map[string]error) string {
	status, err := git(ctx, dir, "status", "--porcelain")
	if err != nil {
		return "Gitの状態を調べられませんでした。"
	}
	var parts []string
	if status != "" {
		parts = append(parts, fmt.Sprintf("コミットしていない変更が%d件あります。", strings.Count(status, "\n")+1))
	}
	if branch, _ := git(ctx, dir, "branch", "--show-current"); branch != "" {
		if state := describeBranch(ctx, dir, branch, fetched); state != "" {
			parts = append(parts, state)
		}
	}
	return strings.Join(parts, "")
}

func describeBranch(ctx context.Context, dir, branch string, fetched map[string]error) string {
	base := defaultBranch(ctx, dir)
	if base == "" {
		return fmt.Sprintf("ブランチ`%s`の取り込み先が分かりません。", branch)
	}
	if merged(ctx, dir, base) {
		return ""
	}
	// The merge may have happened on the server after the last fetch. Worktrees
	// of one clone share what a fetch brings, so each clone is fetched once.
	clone, _ := git(ctx, dir, "rev-parse", "--path-format=absolute", "--git-common-dir")
	err, done := fetched[clone]
	if !done {
		_, err = git(ctx, dir, "fetch", "--quiet", "origin", strings.TrimPrefix(base, "origin/"))
		fetched[clone] = err
	}
	if err != nil {
		return fmt.Sprintf("ブランチ`%s`のコミットは、手元で分かる範囲では`%s`にありません。最新の状態は取得できませんでした。", branch, base)
	}
	if merged(ctx, dir, base) {
		return ""
	}
	count, _ := git(ctx, dir, "rev-list", "--count", base+"..HEAD")
	return fmt.Sprintf("ブランチ`%s`に、`%s`にないコミットが%s件あります。", branch, base, count)
}

func defaultBranch(ctx context.Context, dir string) string {
	if ref, err := git(ctx, dir, "symbolic-ref", "--quiet", "--short", "refs/remotes/origin/HEAD"); err == nil {
		return ref
	}
	for _, ref := range []string{"origin/main", "origin/master"} {
		if _, err := git(ctx, dir, "rev-parse", "--quiet", "--verify", ref); err == nil {
			return ref
		}
	}
	return ""
}

// merged holds also after a squash, whose commit has none of the branch's
// commits behind it: merging the branch once more then changes nothing.
func merged(ctx context.Context, dir, base string) bool {
	if _, err := git(ctx, dir, "merge-base", "--is-ancestor", "HEAD", base); err == nil {
		return true
	}
	before, err := git(ctx, dir, "rev-parse", base+"^{tree}")
	if err != nil {
		return false
	}
	after, err := git(ctx, dir, "merge-tree", "--write-tree", base, "HEAD")
	return err == nil && after == before
}

func onServer(url string) bool {
	if strings.Contains(url, "://") {
		return !strings.HasPrefix(url, "file://")
	}
	// On Windows, as Git reads it, C:\... is a directory, not a host C.
	if filepath.VolumeName(url) != "" {
		return false
	}
	host, _, scp := strings.Cut(url, ":")
	return scp && !strings.Contains(host, "/")
}

// git never waits for a password, nor starts what the checkout's own settings
// name for watching files.
func git(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := program.Git().Command(ctx, append([]string{"--no-optional-locks", "-c", "core.fsmonitor=false"}, args...)...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "GIT_SSH_COMMAND=ssh -o BatchMode=yes")
	out, err := cmd.Output()
	return strings.TrimSpace(string(out)), err
}
