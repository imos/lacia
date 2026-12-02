package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestWindowsTaskSchedulerRegistration(t *testing.T) {
	if os.Getenv("LACIA_WINDOWS_TASK_TEST") != "1" {
		t.Skip("set LACIA_WINDOWS_TASK_TEST=1 to test with the local Task Scheduler")
	}
	trial := t.TempDir()
	t.Setenv("LACIA_HOME", trial)
	task, err := windowsTask(serveLabel())
	if err != nil {
		t.Fatal(err)
	}
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	definition, err := windowsServeTaskXML(task.sid, binary, trial, filepath.Join(trial, "lacia.conf"), trial, trial)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if _, err := task.call(ctx, "remove", ""); err != nil {
			t.Error(err)
		}
	})
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	assertState := func(want string) {
		t.Helper()
		if got, err := task.call(ctx, "state", ""); err != nil || got != want {
			t.Fatalf("task state = %q, %v; want %q", got, err, want)
		}
	}
	assertState(windowsTaskMissing)
	if _, err := task.call(ctx, "register", definition); err != nil {
		t.Fatal(err)
	}
	assertState("3")
	if _, err := task.call(ctx, "remove", ""); err != nil {
		t.Fatal(err)
	}
	assertState(windowsTaskMissing)
}
