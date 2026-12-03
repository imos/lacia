package platform

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestTaskSchedulerRegistration(t *testing.T) {
	if os.Getenv("LACIA_WINDOWS_TASK_TEST") != "1" {
		t.Skip("set LACIA_WINDOWS_TASK_TEST=1 to test with the local Task Scheduler")
	}
	trial := t.TempDir()
	t.Setenv("LACIA_HOME", trial)
	const label = "jp.imoz.lacia.serve"
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	def := ServiceDef{
		Label:  label,
		Binary: binary,
		Args:   []string{"serve", "--windows-task-home", trial, "--config", filepath.Join(trial, "lacia.conf"), "--state", trial},
		Dir:    trial,
	}
	service := taskScheduler{}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if err := service.Unregister(ctx, label); err != nil {
			t.Error(err)
		}
	})
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	assertStatus := func(defined bool) {
		t.Helper()
		st, err := service.Status(ctx, label)
		if err != nil || st.Defined != defined || st.Enabled != defined || st.Running {
			t.Fatalf("status = %+v, %v; want defined and enabled = %v, not running", st, err, defined)
		}
	}
	assertStatus(false)
	if changed, err := service.Register(ctx, def); err != nil || !changed {
		t.Fatalf("register: %v, %v", changed, err)
	}
	assertStatus(true)
	if err := service.Unregister(ctx, label); err != nil {
		t.Fatal(err)
	}
	assertStatus(false)
}
