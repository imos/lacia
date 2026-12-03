package unmerged

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func run(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "init.defaultBranch=main", "-c", "commit.gpgsign=false", "-c", "protocol.file.allow=always"}, args...)...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func write(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// remote stands for a server: a rewrite rule maps its URL to a local directory.
func fixture(t *testing.T) (root, server, clone string) {
	t.Helper()
	home := t.TempDir()
	root, server = filepath.Join(home, "records"), filepath.Join(home, "server")
	run(t, home, "init", "-q", server)
	write(t, filepath.Join(server, "a"), "1\n")
	run(t, server, "add", "a")
	run(t, server, "commit", "-qm", "first")
	config := filepath.Join(home, "gitconfig")
	// Git reads a backslash in its settings as an escape; C:/... reaches
	// the same directory on Windows.
	write(t, config, "[url \""+filepath.ToSlash(server)+"\"]\n\tinsteadOf = https://git.example.com/a/b\n[user]\n\tname = t\n\temail = t@example.com\n")
	t.Setenv("GIT_CONFIG_GLOBAL", config)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	clone = filepath.Join(root, "local", "git", "b")
	if err := os.MkdirAll(filepath.Dir(clone), 0o755); err != nil {
		t.Fatal(err)
	}
	run(t, home, "clone", "-q", "https://git.example.com/a/b", clone)
	return root, server, clone
}

func commit(t *testing.T, dir, name string) {
	t.Helper()
	write(t, filepath.Join(dir, name), "x\n")
	run(t, dir, "add", name)
	run(t, dir, "commit", "-qm", name)
}

func TestFindTellsWhatIsNotMerged(t *testing.T) {
	root, server, clone := fixture(t)
	tree := filepath.Join(root, "local", "T1001", "b")
	run(t, clone, "worktree", "add", "-q", "-b", "fix", tree)
	find := func() string { return strings.Join(Find(context.Background(), root, "T1001"), "\n") }

	if got := find(); got != "" {
		t.Errorf("a fresh worktree: %q", got)
	}
	write(t, filepath.Join(tree, "new"), "x\n")
	if got := find(); !strings.Contains(got, "`local/T1001/b`") || !strings.Contains(got, "コミットしていない変更が1件") {
		t.Errorf("an uncommitted file: %q", got)
	}
	commit(t, tree, "new")
	commit(t, tree, "new2")
	if got := find(); !strings.Contains(got, "`origin/main`にないコミットが2件") || strings.Contains(got, "コミットしていない") {
		t.Errorf("unmerged commits: %q", got)
	}
	// Squashed on the server, and not yet fetched here.
	run(t, server, "fetch", "-q", clone, "fix")
	run(t, server, "merge", "-q", "--squash", "FETCH_HEAD")
	run(t, server, "commit", "-qm", "squashed")
	if got := find(); got != "" {
		t.Errorf("after a squash merge: %q", got)
	}
	commit(t, tree, "new3")
	write(t, filepath.Join(os.Getenv("GIT_CONFIG_GLOBAL")), "[url \""+server+"-gone\"]\n\tinsteadOf = https://git.example.com/a/b\n")
	if got := find(); !strings.Contains(got, "最新の状態は取得できませんでした") {
		t.Errorf("an unreachable server: %q", got)
	}
}

func TestFindLeavesOutOtherCheckouts(t *testing.T) {
	root, server, clone := fixture(t)
	fixtureRepo := filepath.Join(root, "local", "T1001", "fixture")
	run(t, filepath.Dir(root), "init", "-q", fixtureRepo)
	commit(t, fixtureRepo, "x")
	run(t, filepath.Dir(root), "clone", "-q", server, filepath.Join(root, "local", "T1001", "copy"))
	commit(t, filepath.Join(root, "local", "T1001", "copy"), "x")
	detached := filepath.Join(root, "local", "T1001", "compare")
	run(t, clone, "worktree", "add", "-q", "--detach", detached)
	commit(t, detached, "x")
	run(t, clone, "worktree", "add", "-q", "-b", "other", filepath.Join(root, "local", "T10012", "b"))
	commit(t, filepath.Join(root, "local", "T10012", "b"), "x")
	if got := Find(context.Background(), root, "T1001"); len(got) != 0 {
		t.Errorf("found %q", got)
	}
	for _, dir := range []string{"T1001-again", "worktrees/T1001/deep"} {
		tree := filepath.Join(root, "local", filepath.FromSlash(dir), "b")
		run(t, clone, "worktree", "add", "-q", "-b", strings.ReplaceAll(dir, "/", "-"), tree)
		commit(t, tree, "x")
	}
	if got := Find(context.Background(), root, "T1001"); len(got) != 2 {
		t.Errorf("found %q, want the two places named after the task", got)
	}
}

func TestOnServer(t *testing.T) {
	urls := map[string]bool{
		"https://github.com/a/b.git": true, "git@github.com:a/b.git": true, "ssh://git@example.com/a/b": true,
		"/home/me/b": false, "../b": false, "file:///home/me/b": false, "": false, "./x:y": false,
	}
	if runtime.GOOS == "windows" {
		urls[`C:\Users\me\b`], urls["C:/Users/me/b"] = false, false
	}
	for url, want := range urls {
		if onServer(url) != want {
			t.Errorf("%q: want %v", url, want)
		}
	}
}
