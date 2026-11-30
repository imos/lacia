package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The writer is told of both kinds of words once, and the text is saved.
func TestSavingAdvisesWords(t *testing.T) {
	t.Setenv("LACIA_API", "")
	root := t.TempDir()
	dir := taskMirrorFixture(t, root, false)
	file := filepath.Join(t.TempDir(), "body.md")
	body := "## ひとことで\n\n既定の場所を決めます。\n\n## 次にすること\n\nわたしが入口を直します。「経路」は残します。\n資料を点検しました。消防設備点検と法定点検の日程を確認します。\n"
	if err := os.WriteFile(file, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	out, _, err := captureMirrorTask(t, "write", "--root", root, "T1001", "task.md", file)
	if err != nil || strings.Count(out, "「既定」") != 1 || strings.Count(out, "7行目 入口（候補：") != 1 || strings.Contains(out, "経路（") || strings.Count(out, "8行目 点検（候補：確かめる、確認する") != 3 ||
		!strings.Contains(out, "残してよい場合：消防設備点検や法定点検のような正式な作業名") {
		t.Errorf("write: %q, %v", out, err)
	}
	if saved, _ := os.ReadFile(filepath.Join(dir, "task.md")); !strings.HasSuffix(string(saved), body) {
		t.Errorf("saved %q", saved)
	}
	out, _, err = captureMirrorTask(t, "lint", "--root", root, "T1001")
	if err != nil || !strings.Contains(out, "「既定」") || strings.Contains(out, "入口") || strings.Contains(out, "点検") {
		t.Errorf("lint: %q, %v", out, err)
	}
	out, _, err = captureMirrorTask(t, "attach", "--root", root, "T1001", file)
	if err != nil || !strings.Contains(out, "body.md: 一覧の言葉が5件あります。") {
		t.Errorf("attach: %q, %v", out, err)
	}
}

func TestWordsCheckNeedsAFile(t *testing.T) {
	for _, args := range [][]string{nil, {"check"}, {"list"}} {
		if runWords(args) == nil {
			t.Errorf("%v was accepted", args)
		}
	}
}
