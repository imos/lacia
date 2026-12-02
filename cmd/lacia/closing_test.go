package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/imos/lacia-system/internal/effect/program"
	"github.com/imos/lacia-system/internal/task"
)

func TestRemindersForTheTwoWaysOfWaitingOnTheUser(t *testing.T) {
	// A note on a closing task usually means that work has resumed.
	if line := resumeReminder(task.Task{ID: "T1001", Status: task.Closing}); !strings.Contains(line, "「完了確認待ち」のままです") || !strings.Contains(line, "lacia task set T1001 doing") {
		t.Errorf("resume reminder for closing: %q", line)
	}
	for status, wantCommand := range map[task.Status]string{
		task.Review: "closing", task.Closing: "review", task.Doing: "", task.Waiting: "", task.Todo: "", task.Done: "", task.Cancelled: "",
	} {
		line := reviewStatusReminder(task.Task{ID: "T1001", Status: status})
		if wantCommand == "" {
			if line != "" {
				t.Errorf("%s: unexpected reminder %q", status, line)
			}
			continue
		}
		if !strings.Contains(line, "調査や確認の答えを読んでいただく") || !strings.Contains(line, "lacia task set T1001 "+wantCommand) {
			t.Errorf("%s: reminder lacks the guidance or command: %q", status, line)
		}
		if line := reviewStatusReminder(task.Task{ID: "S1011", Status: status, Routine: true}); line != "" {
			t.Errorf("%s: unexpected reminder for a routine: %q", status, line)
		}
	}
}

func TestNoticeReminderComesWhenWorkReachesTheOwner(t *testing.T) {
	for status, want := range map[task.Status]bool{
		task.Todo: false, task.Doing: false, task.Waiting: false, task.Cancelled: false,
		task.Review: true, task.Closing: true, task.Done: true,
	} {
		line := noticeReminder(task.Task{ID: "T1001", Status: status})
		if strings.Contains(line, "lacia notice --task T1001") != want {
			t.Errorf("%s: %q, want the reminder = %v", status, line, want)
		}
		if strings.Contains(line, "思っていたことと違ったこと、相手について見えたこと、気づいた手間、心が動いたこと") != want {
			t.Errorf("%s: %q does not name what to write down", status, line)
		}
		if line := noticeReminder(task.Task{ID: "S1011", Status: status, Routine: true}); line != "" {
			t.Errorf("a routine's %s got %q", status, line)
		}
	}
}

// The state changes either way: ending without a merge is ordinary.
func TestClosingTellsWhatIsNotMerged(t *testing.T) {
	t.Setenv("LACIA_API", "")
	t.Setenv("LACIA_TASKS", "")
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	root := t.TempDir()
	taskMirrorFixture(t, root, false)
	tree := filepath.Join(root, "local", "T1001", "repo")
	for _, args := range [][]string{{"init", "-q", tree}, {"-C", tree, "remote", "add", "origin", "https://git.invalid/a/b"}} {
		if _, err := program.Git().Output(context.Background(), root, args...); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(tree, "new"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	const told = "`local/T1001/repo`：コミットしていない変更が1件"
	for _, step := range []struct {
		status string
		want   bool
	}{{"review", false}, {"closing", true}, {"doing", false}} {
		out, _, err := captureMirrorTask(t, "set", "--root", root, "T1001", step.status)
		if err != nil || strings.Contains(out, told) != step.want {
			t.Errorf("%s: %q, %v, want the list = %v", step.status, out, err, step.want)
		}
	}
	if err := os.RemoveAll(tree); err != nil {
		t.Fatal(err)
	}
	if out, _, err := captureMirrorTask(t, "set", "--root", root, "T1001", "closing"); err != nil || strings.Contains(out, "取り込まれていないもの") {
		t.Errorf("without a checkout: %q, %v", out, err)
	}
}
