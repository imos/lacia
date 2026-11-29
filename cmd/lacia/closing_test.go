package main

import (
	"strings"
	"testing"

	"github.com/imos/lacia/internal/task"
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
