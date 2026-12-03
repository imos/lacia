package platform

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"

	"github.com/imos/lacia-system/internal/effect/disk"
	"github.com/imos/lacia-system/internal/effect/program"
)

// launchd starts the server at login, and again whenever it ends
// (KeepAlive).
type launchd struct{}

func launchAgentPath(label string) string {
	return filepath.Join(os.Getenv("HOME"), "Library", "LaunchAgents", label+".plist")
}

func launchTarget() string { return "gui/" + strconv.Itoa(os.Getuid()) }

func (launchd) Status(ctx context.Context, label string) (ServiceStatus, error) {
	path := launchAgentPath(label)
	st := ServiceStatus{Where: path}
	data, err := os.ReadFile(path)
	switch {
	case errors.Is(err, os.ErrNotExist):
	case err != nil || !bytes.Contains(data, []byte("<string>"+label+"</string>")):
		st.Defined, st.Foreign = true, true
	default:
		st.Defined, st.Enabled, st.Path = true, true, launchdPath(data)
	}
	_, err = program.Launchctl().Output(ctx, "", "print", launchTarget()+"/"+label)
	st.Running = err == nil
	return st, nil
}

// Register writes the definition. A server launchd runs keeps the one it
// was started with until the next login.
func (launchd) Register(_ context.Context, def ServiceDef) (bool, error) {
	plist := launchdPlist(def)
	if existing, err := os.ReadFile(launchAgentPath(def.Label)); err == nil && bytes.Equal(existing, plist) {
		return false, nil
	}
	return true, disk.InstallLaunchAgent(def.Label, plist)
}

func (launchd) Start(ctx context.Context, label string, ready func() error) error {
	if _, err := program.Launchctl().Output(ctx, "", "bootstrap", launchTarget(), launchAgentPath(label)); err != nil {
		return err
	}
	return ready()
}

// Stop takes the definition out of launchd, which ends the server at once.
func (launchd) Stop(ctx context.Context, label string, _ func() (func() error, error)) error {
	// A definition that is not loaded has nothing to stop.
	program.Launchctl().Output(ctx, "", "bootout", launchTarget()+"/"+label)
	return nil
}

func (launchd) Unregister(_ context.Context, label string) error {
	return disk.RemoveLaunchAgent(label)
}

func (launchd) RestartAfterExit(context.Context, string) error { return nil }
