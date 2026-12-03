//go:build !darwin

package main

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/imos/lacia-system/internal/effect/disk"
	"github.com/imos/lacia-system/internal/platform"
)

// serviceFake records what is asked of the OS's registration.
type serviceFake struct {
	status platform.ServiceStatus
	calls  []string
	def    platform.ServiceDef
	// asked holds whether the drain left a request to stop, which Task
	// Scheduler waits on.
	asked func() bool
}

func (s *serviceFake) Status(context.Context, string) (platform.ServiceStatus, error) {
	return s.status, nil
}

func (s *serviceFake) Register(_ context.Context, def platform.ServiceDef) (bool, error) {
	s.calls, s.def = append(s.calls, "register"), def
	s.status.Defined = true
	return true, nil
}

func (s *serviceFake) Start(_ context.Context, label string, ready func() error) error {
	s.calls = append(s.calls, "start "+label)
	s.status.Running = true
	return ready()
}

func (s *serviceFake) Stop(_ context.Context, label string, drain func() (func() error, error)) error {
	s.calls = append(s.calls, "stop "+label)
	done, err := drain()
	if err != nil {
		return err
	}
	if s.asked != nil && !s.asked() {
		s.calls = append(s.calls, "not asked")
	}
	s.status.Running = false
	return done()
}

func (s *serviceFake) Unregister(_ context.Context, label string) error {
	s.calls = append(s.calls, "unregister "+label)
	s.status.Defined = false
	return nil
}

func (s *serviceFake) RestartAfterExit(context.Context, string) error { return nil }

// lacia setup --notifier registers lacia agent beside the server, for the
// server of this machine, and keeps settings the owner changed. An agent
// that runs is stopped first, so that the new binary takes its place.
func TestInstallNotifierRegistersTheAgent(t *testing.T) {
	t.Setenv("LACIA_LABEL", "")
	tools, err := disk.OpenTools(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer tools.Close()
	t.Setenv("LACIA_HOME", tools.Path())
	service := &serviceFake{}
	saved := osPlatform
	t.Cleanup(func() { osPlatform = saved })
	osPlatform.Service = service
	ctx := context.Background()
	if err := installNotifier(ctx, tools, "/opt/lacia/bin/lacia", "127.0.0.1:10148"); err != nil {
		t.Fatal(err)
	}
	if want := []string{"register", "start jp.imoz.lacia.agent"}; !slices.Equal(service.calls, want) {
		t.Errorf("calls = %q, want %q", service.calls, want)
	}
	dir := filepath.Join(tools.Path(), "agent")
	args := strings.Join(service.def.Args, " ")
	if !strings.HasPrefix(args, "agent ") || !strings.Contains(args, "--notify") ||
		!strings.Contains(args, "--config "+filepath.Join(dir, "config.json")) || !strings.Contains(args, "--state "+filepath.Join(dir, "state")) {
		t.Errorf("the agent is started with %q", args)
	}
	config, _ := os.ReadFile(filepath.Join(dir, "config.json"))
	if !strings.Contains(string(config), `"url": "http://127.0.0.1:10148"`) || !strings.Contains(string(config), `"site": "http://127.0.0.1:10148"`) {
		t.Errorf("config.json =\n%s", config)
	}
	if !notifierInstalled() {
		t.Error("the agent is not seen as installed")
	}

	os.WriteFile(filepath.Join(dir, "config.json"), []byte(`{"enabled":false}`), 0o600)
	service.calls = nil
	// Where the OS cannot end it at once, the agent is asked to end, and
	// the request is taken back after the wait.
	service.asked = func() bool {
		_, err := os.Stat(filepath.Join(dir, "state", agentStopName))
		return err == nil
	}
	if err := installNotifier(ctx, tools, "/opt/lacia/bin/lacia", "127.0.0.1:10148"); err != nil {
		t.Fatal(err)
	}
	if want := []string{"stop jp.imoz.lacia.agent", "register", "start jp.imoz.lacia.agent"}; !slices.Equal(service.calls, want) {
		t.Errorf("calls = %q, want %q", service.calls, want)
	}
	if config, _ := os.ReadFile(filepath.Join(dir, "config.json")); string(config) != `{"enabled":false}` {
		t.Errorf("the owner's settings were replaced: %s", config)
	}
	if _, err := os.Stat(filepath.Join(dir, "state", agentStopName)); !os.IsNotExist(err) {
		t.Errorf("the request to stop was left: %v", err)
	}

	service.calls = nil
	if err := uninstallNotifier(ctx, tools); err != nil {
		t.Fatal(err)
	}
	if want := []string{"stop jp.imoz.lacia.agent", "unregister jp.imoz.lacia.agent"}; !slices.Equal(service.calls, want) {
		t.Errorf("calls = %q, want %q", service.calls, want)
	}
}
