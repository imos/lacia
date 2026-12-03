package platform

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"
)

// The CI on Linux enables lingering for its user, so that a systemd of the
// user runs, and sets LACIA_SYSTEMD_TEST.
func TestSystemdRegistration(t *testing.T) {
	if os.Getenv("LACIA_SYSTEMD_TEST") != "1" {
		t.Skip("set LACIA_SYSTEMD_TEST=1 to test with the systemd of the user")
	}
	label := "jp.imoz.lacia.test-" + strings.ReplaceAll(t.Name(), "/", "-")
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	service := systemd{}
	t.Cleanup(func() {
		service.Stop(context.Background(), label, nil)
		service.Unregister(context.Background(), label)
	})
	st, err := service.Status(ctx, label)
	if err != nil || st.Defined {
		t.Fatalf("before: %+v, %v", st, err)
	}
	def := ServiceDef{Label: label, Binary: "/bin/sleep", Args: []string{"300"}, Env: []string{"PATH=/x/bin:/usr/bin"}}
	if changed, err := service.Register(ctx, def); err != nil || !changed {
		t.Fatalf("register: %v, %v", changed, err)
	}
	if changed, err := service.Register(ctx, def); err != nil || changed {
		t.Fatalf("the same definition again: %v, %v", changed, err)
	}
	running := func() error {
		st, err := service.Status(ctx, label)
		if err == nil && !st.Running {
			t.Errorf("not running after start: %+v", st)
		}
		return err
	}
	if err := service.Start(ctx, label, running); err != nil {
		t.Fatal(err)
	}
	st, err = service.Status(ctx, label)
	if err != nil || !st.Defined || !st.Enabled || !st.Running || st.Foreign || st.Path != "/x/bin:/usr/bin" {
		t.Fatalf("after start: %+v, %v", st, err)
	}
	if err := service.Stop(ctx, label, nil); err != nil {
		t.Fatal(err)
	}
	if err := service.Unregister(ctx, label); err != nil {
		t.Fatal(err)
	}
	if st, err := service.Status(ctx, label); err != nil || st.Defined || st.Running {
		t.Fatalf("after unregister: %+v, %v", st, err)
	}
}
