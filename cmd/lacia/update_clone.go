package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"time"

	"github.com/imos/lacia-system/internal/effect/program"
	"github.com/imos/lacia-system/internal/home"
	"github.com/imos/lacia-system/internal/update"
)

// A build from a clone has no version to compare with the releases. When
// the clone it was set up from is at hand (~/.lacia/src, which lacia update
// pulls and builds), the check compares the build with what lacia update
// would take in, and with the releases, by their notes (docs/design/install.md,
// 開発版の端末).

// buildCommit is the commit the binary was built from, or empty when the
// build did not record one. Tests put another in its place.
var buildCommit = func() string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return ""
	}
	for _, s := range info.Settings {
		if s.Key == "vcs.revision" {
			return s.Value
		}
	}
	return ""
}

// cloneSource is the clone this machine was set up from, or empty when it
// was set up from a release.
func cloneSource() string {
	src := filepath.Join(home.Dir(os.Getenv), "src")
	if info, err := os.Stat(src); err == nil && info.IsDir() {
		return src
	}
	return ""
}

// cloneFetchTimeout bounds the fetch from the clone's upstream, as Fetch
// bounds the list of releases.
const cloneFetchTimeout = 40 * time.Second

// clone is what a build from a clone has not of its upstream.
type clone struct {
	dir      string
	commit   string
	upstream string // the branch the clone follows, as origin/main; empty when none
	commits  int    // commits of upstream the build has not
}

func (c clone) git(ctx context.Context, args ...string) (string, error) {
	out, err := program.Git().Output(ctx, c.dir, args...)
	return strings.TrimSpace(string(out)), err
}

// readClone fetches the branch the clone follows and counts what the build
// has not of it. The fetch changes only the remote-tracking branch: the
// work tree, the branch checked out and the local branches stay as they are.
func readClone(ctx context.Context, dir, commit string) (clone, error) {
	c := clone{dir: dir, commit: commit}
	if commit == "" {
		return c, errors.New("この実行ファイルには、ビルドしたコミットが記録されていません")
	}
	ref, err := c.git(ctx, "rev-parse", "--symbolic-full-name", "@{upstream}")
	if err == nil && ref != "" {
		if err := c.fetch(ctx); err != nil {
			return c, err
		}
		c.upstream = strings.TrimPrefix(strings.TrimPrefix(ref, "refs/remotes/"), "refs/heads/")
	}
	if _, err := c.git(ctx, "cat-file", "-e", commit+"^{commit}"); err != nil {
		return c, fmt.Errorf("この実行ファイルのコミット%sが、クローン（%s）にありません", short(commit), dir)
	}
	if c.upstream != "" {
		count, err := c.git(ctx, "rev-list", "--count", commit+".."+ref)
		if err != nil {
			return c, err
		}
		fmt.Sscan(count, &c.commits)
	}
	return c, nil
}

// fetch takes in the branch the clone follows from its remote, as lacia
// update does before it builds. It asks nothing at the terminal, and goes
// to no other place than the remote the clone names.
func (c clone) fetch(ctx context.Context) error {
	branch, err := c.git(ctx, "symbolic-ref", "--quiet", "--short", "HEAD")
	if err != nil {
		return nil
	}
	remote, _ := c.git(ctx, "config", "--get", "branch."+branch+".remote")
	merge, _ := c.git(ctx, "config", "--get", "branch."+branch+".merge")
	if remote == "" || remote == "." || merge == "" {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, cloneFetchTimeout)
	defer cancel()
	cmd := program.Git().Command(ctx, "-c", "protocol.allow=never", "-c", "protocol.https.allow=always", "-c", "protocol.ssh.allow=always", "-c", "protocol.file.allow=always",
		"fetch", "--quiet", "--no-tags", "--no-recurse-submodules", "--no-write-fetch-head", remote, merge)
	cmd.Dir = c.dir
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return fmt.Errorf("クローンの取り込み元（%s）から、%v以内に取得できませんでした", remote, cloneFetchTimeout)
		}
		return fmt.Errorf("クローンの取り込み元（%s）から取得できませんでした: %v: %s", remote, err, strings.TrimSpace(stderr.String()))
	}
	return nil
}

// included tells whether the build has the release: whether the notes of
// the release are among its sources. A release is made from sources that
// have its notes.
func (c clone) included(ctx context.Context) func(string) bool {
	return func(version string) bool {
		_, err := c.git(ctx, "cat-file", "-e", c.commit+":docs/releases/"+version+".md")
		return err == nil
	}
}

func short(commit string) string {
	if len(commit) > 12 {
		return commit[:12]
	}
	return commit
}

// errNoComparison is a build from a clone on a machine without the clone:
// there is nothing to compare it with.
var errNoComparison = errors.New("リリースではないビルドで、比べるクローンもありません")

// findDevelopment compares a build from a clone with its upstream and the
// releases at the time due.
func findDevelopment(ctx context.Context, due time.Time) (update.Notice, error) {
	src := cloneSource()
	if src == "" {
		return update.Notice{}, errNoComparison
	}
	c, err := readClone(ctx, src, buildCommit())
	if err != nil {
		return update.Notice{}, err
	}
	releases, installed, err := updateFacts(ctx)
	if err != nil {
		return update.Notice{}, err
	}
	return update.Development(short(c.commit), c.upstream, c.commits, releases, c.included(ctx), installed, due), nil
}
