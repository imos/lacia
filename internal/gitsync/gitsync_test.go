package gitsync

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/imos/lacia-system/internal/effect/disk"
)

func run(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=test", "-c", "user.email=test@example.com", "-c", "init.defaultBranch=main"}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return string(out)
}

func TestSyncCommitsAndPushes(t *testing.T) {
	base := t.TempDir()
	remote, work := filepath.Join(base, "remote.git"), filepath.Join(base, "work")
	os.MkdirAll(remote, 0o755)
	run(t, remote, "init", "--bare", "--quiet")
	run(t, base, "clone", "--quiet", remote, work)
	run(t, work, "config", "user.name", "test")
	run(t, work, "config", "user.email", "test@example.com")
	os.WriteFile(filepath.Join(work, "README.md"), []byte("x\n"), 0o644)
	run(t, work, "add", ".")
	run(t, work, "commit", "--quiet", "-m", "first")
	run(t, work, "push", "--quiet", "-u", "origin", "HEAD")

	published := strings.TrimSpace(run(t, work, "rev-parse", "HEAD"))
	if got := (&Syncer{Dir: work}).PublishedRevision(context.Background()); got != published {
		t.Fatalf("published revision = %q, want %q", got, published)
	}
	prepared := 0
	s := &Syncer{Dir: work, Prepare: func() error { prepared++; return nil }}
	if err := s.Sync(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := run(t, work, "rev-list", "--count", "HEAD"); strings.TrimSpace(got) != "1" {
		t.Errorf("a clean repository got a commit: %s", got)
	}

	dir := filepath.Join(work, "work/tasks/2026-11/T1001-x")
	os.MkdirAll(dir, 0o755)
	os.WriteFile(filepath.Join(dir, "task.md"), []byte("a\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "log.md"), []byte("b\n"), 0o644)
	if err := s.Sync(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := run(t, work, "log", "-1", "--format=%s"); strings.TrimSpace(got) != "chore(sync): T1001の変更を保存" {
		t.Errorf("commit message = %q", got)
	}
	if got := run(t, remote, "rev-list", "--count", "HEAD"); strings.TrimSpace(got) != "2" {
		t.Errorf("remote has %s commits", strings.TrimSpace(got))
	}
	afterPush := strings.TrimSpace(run(t, work, "rev-parse", "HEAD"))
	run(t, work, "commit", "--allow-empty", "--quiet", "-m", "not yet pushed")
	if got := s.PublishedRevision(context.Background()); got != afterPush {
		t.Fatalf("published revision includes an unpushed commit: %q, want %q", got, afterPush)
	}
	if prepared != 2 {
		t.Errorf("Prepare ran %d times", prepared)
	}
}

func TestRunFinishesTheCurrentSaveBeforeTheFinalSave(t *testing.T) {
	work := t.TempDir()
	run(t, work, "init", "--quiet")
	run(t, work, "config", "user.name", "test")
	run(t, work, "config", "user.email", "test@example.com")
	write := func(name, content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(work, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("regular.txt", "regular save\n")

	ctx, cancel := context.WithCancel(t.Context())
	started := make(chan struct{})
	final := make(chan struct{})
	proceed := make(chan struct{}, 1)
	done := make(chan struct{})
	saves := 0
	s := &Syncer{Dir: work, Interval: time.Millisecond, Prepare: func() error {
		saves++
		switch saves {
		case 1:
			close(started)
		case 2:
			close(final)
		}
		<-proceed
		return nil
	}}
	go func() {
		defer close(done)
		s.Run(ctx)
	}()
	defer func() {
		cancel()
		close(proceed)
		<-done
	}()
	timeout := time.NewTimer(10 * time.Second)
	defer timeout.Stop()
	wait := func(ready <-chan struct{}, phase string) {
		t.Helper()
		select {
		case <-ready:
		case <-timeout.C:
			t.Fatalf("timed out waiting for %s", phase)
		}
	}
	wait(started, "regular save")
	cancel()
	proceed <- struct{}{}
	wait(final, "final save")
	if got := run(t, work, "show", "HEAD:regular.txt"); got != "regular save\n" {
		t.Errorf("regular save committed %q", got)
	}
	write("final.txt", "final save\n")
	proceed <- struct{}{}
	wait(done, "shutdown")
	if got := run(t, work, "show", "HEAD:final.txt"); got != "final save\n" {
		t.Errorf("final save committed %q", got)
	}
	if saves != 2 {
		t.Errorf("ran %d saves, want 2", saves)
	}
}

func TestRepeatedWritesToOneTaskAreGathered(t *testing.T) {
	base := t.TempDir()
	remote, work := filepath.Join(base, "remote.git"), filepath.Join(base, "work")
	os.MkdirAll(remote, 0o755)
	run(t, remote, "init", "--bare", "--quiet")
	run(t, base, "clone", "--quiet", remote, work)
	run(t, work, "config", "user.name", "test")
	run(t, work, "config", "user.email", "test@example.com")
	os.WriteFile(filepath.Join(work, "README.md"), []byte("x\n"), 0o644)
	run(t, work, "add", ".")
	run(t, work, "commit", "--quiet", "-m", "first")
	run(t, work, "push", "--quiet", "-u", "origin", "HEAD")

	now := time.Date(2026, 11, 19, 0, 0, 0, 0, time.UTC)
	s := &Syncer{Dir: work, Burst: 3, Refill: 5 * time.Minute, Now: func() time.Time { return now }}
	write := func(id, text string) {
		t.Helper()
		dir := filepath.Join(work, "work/tasks/2026-11", id)
		os.MkdirAll(dir, 0o755)
		f, err := os.OpenFile(filepath.Join(dir, "log.md"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
		if err != nil {
			t.Fatal(err)
		}
		f.WriteString(text + "\n")
		f.Close()
	}
	commits := func() int {
		t.Helper()
		n, _ := strconv.Atoi(strings.TrimSpace(run(t, work, "rev-list", "--count", "HEAD")))
		return n - 1
	}
	look := func() {
		t.Helper()
		if err := s.sync(context.Background(), false); err != nil {
			t.Fatal(err)
		}
	}

	// A loop writes to one task every ten seconds for ten minutes.
	for i := 0; i < 60; i++ {
		write("T1001", "again")
		look()
		now = now.Add(10 * time.Second)
	}
	// Three at once, then one when five minutes have passed.
	if got := commits(); got != 4 {
		t.Fatalf("60 writes to one task made %d commits, want 4", got)
	}
	if got := strings.TrimSpace(run(t, remote, "rev-list", "--count", "HEAD")); got != "5" {
		t.Errorf("remote has %s commits, want 5", got)
	}

	// Work on another task is saved at once, and carries the held changes.
	write("T1001", "held")
	look()
	if got := commits(); got != 4 {
		t.Fatalf("a held change was committed: %d", got)
	}
	write("T1002", "other")
	look()
	if got := commits(); got != 5 {
		t.Fatalf("another task's change was held: %d", got)
	}
	if got := strings.TrimSpace(run(t, work, "status", "--porcelain")); got != "" {
		t.Errorf("changes were left behind: %s", got)
	}
	if got := strings.TrimSpace(run(t, work, "log", "-1", "--format=%s")); got != "chore(sync): T1001, T1002の変更を保存" {
		t.Errorf("commit message = %q", got)
	}

	// The last save before the server stops ignores the budget.
	write("T1001", "last")
	look()
	if got := commits(); got != 5 {
		t.Fatalf("a held change was committed: %d", got)
	}
	if err := s.Sync(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := commits(); got != 6 {
		t.Fatalf("the forced save made %d commits, want 6", got)
	}

	// After a quiet spell the task has its burst back.
	now = now.Add(time.Hour)
	for i := 0; i < 3; i++ {
		write("T1001", "later")
		look()
	}
	if got := commits(); got != 9 {
		t.Fatalf("after a quiet hour: %d commits, want 9", got)
	}
}

func TestStaleIndexLockIsCleared(t *testing.T) {
	work := t.TempDir()
	run(t, work, "init", "--quiet")
	root, err := disk.OpenRecords(work)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	lock := filepath.Join(work, ".git", "index.lock")
	now := time.Now()
	s := &Syncer{Dir: work, Root: root, Now: func() time.Time { return now }}

	os.WriteFile(lock, nil, 0o644)
	s.clearStaleLock()
	if _, err := os.Stat(lock); err != nil {
		t.Fatalf("a fresh lock was removed: %v", err)
	}
	now = now.Add(staleLock + time.Minute)
	s.clearStaleLock()
	if _, err := os.Stat(lock); !os.IsNotExist(err) {
		t.Fatalf("a stale lock stayed: %v", err)
	}
}

func TestStuckReportsALookThatDoesNotEnd(t *testing.T) {
	now := time.Date(2026, 12, 4, 3, 0, 0, 0, time.Local)
	s := &Syncer{Now: func() time.Time { return now }}
	if got := s.Stuck(); got != "" {
		t.Fatalf("idle syncer is stuck: %q", got)
	}
	s.looking = now
	now = now.Add(stuckAfter - time.Second)
	if got := s.Stuck(); got != "" {
		t.Fatalf("a look within its time is stuck: %q", got)
	}
	now = now.Add(2 * time.Second)
	if got := s.Stuck(); !strings.Contains(got, "03:00") {
		t.Fatalf("Stuck = %q, want the start time", got)
	}
}
