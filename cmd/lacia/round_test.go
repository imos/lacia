package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/imos/lacia-system/internal/task"
	"github.com/imos/lacia-system/internal/testrecords"
)

func TestTaskCommandsFollowARound(t *testing.T) {
	t.Setenv("LACIA_API", "")
	t.Setenv("LACIA_TASKS", "")
	root := t.TempDir()
	taskMirrorFixture(t, root, false)
	t.Chdir(root)
	run := func(args ...string) (string, string, error) {
		t.Helper()
		return captureMirrorTask(t, append(args, "--root", root)...)
	}
	save := func(report string) {
		t.Helper()
		path := filepath.Join(t.TempDir(), "body.md")
		text := "## ひとことで\n\n回を確かめるタスクです。\n\n## 次にすること\n\nオーナーさん、結果を読みましたら、お知らせください。\n\n## 今回したこと\n\n" + report + "\n\n## いまの状況\n\n- [ ] 直す\n"
		os.WriteFile(path, []byte(text), 0o600)
		if _, _, err := run("write", "T1001", "task.md", path); err != nil {
			t.Fatal(err)
		}
	}
	const rules = "# タスクの本文を書く手順"
	if _, shown, err := run("set", "T1001", "doing"); err != nil || !strings.Contains(shown, rules) {
		t.Fatalf("the start of a round shows %q: %v", shown, err)
	}
	save("日付のない報告です。")
	if _, shown, err := run("set", "T1001", "review"); err == nil || !strings.Contains(err.Error(), "日付で始まっていません") || !strings.Contains(shown, rules) {
		t.Fatalf("a refusal shows %q: %v", shown, err)
	}
	save("2026-12-01にいただいたご依頼を受け、調べました。")
	if out, _, err := run("check", "T1001", "直す"); err != nil || !strings.Contains(out, "「直す」に印を付けました。") {
		t.Fatalf("%q %v", out, err)
	}
	if _, _, err := run("set", "T1001", "review"); err != nil {
		t.Fatal(err)
	}
	if out, _, err := run("log", "T1001", "--rounds"); err != nil || !strings.Contains(out, "1  ") || !strings.Contains(out, "2026-12-01にいただいたご依頼を受け、調べました。") {
		t.Errorf("rounds = %q %v", out, err)
	}
	if out, _, err := run("log", "T1001", "--round", "1"); err != nil || !strings.Contains(out, "- [x] 直す") {
		t.Errorf("round 1 = %q %v", out, err)
	}
	if _, _, err := run("log", "T1001", "--round", "2"); err == nil {
		t.Error("a round that has not ended was shown")
	}
	store, _ := task.Open(root)
	testrecords.CloseLater(t, store)
	if got, _ := store.Get("T1001"); got.Status != task.Review {
		t.Errorf("status = %s", got.Status)
	}
}
