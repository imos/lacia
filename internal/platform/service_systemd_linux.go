package platform

import (
	"bytes"
	"context"
	"errors"
	"os"

	"github.com/imos/lacia-system/internal/effect/disk"
	"github.com/imos/lacia-system/internal/effect/program"
)

// systemd keeps the server running with a unit of the user. The unit
// starts with the owner's first session and ends with the last one; to
// keep it running while the owner is signed out, the owner enables
// lingering (loginctl enable-linger), which some machines leave to an
// administrator.
type systemd struct{}

func systemctl(ctx context.Context, args ...string) (string, error) {
	out, err := program.Systemctl().Output(ctx, "", append([]string{"--user"}, args...)...)
	return string(bytes.TrimSpace(out)), err
}

// reachable tells whether there is a systemd of the user to register with:
// containers, and WSL without systemd, have none.
func reachable(ctx context.Context) error {
	if _, err := program.Systemctl().Find(); err != nil {
		return &Unsupported{OS: "Linux", Feature: "systemdがないので、ログインのときにサーバーを起動する登録", Instead: "lacia serveでサーバーを起動してください。"}
	}
	if _, err := systemctl(ctx, "show-environment"); err != nil {
		return &Unsupported{OS: "Linux", Feature: "ユーザーのsystemdにつながらないので、ログインのときにサーバーを起動する登録", Instead: "lacia serveでサーバーを起動してください。"}
	}
	return nil
}

func (systemd) Status(ctx context.Context, label string) (ServiceStatus, error) {
	if err := reachable(ctx); err != nil {
		return ServiceStatus{}, err
	}
	path, err := disk.SystemdUnitPath(label)
	if err != nil {
		return ServiceStatus{}, err
	}
	st := ServiceStatus{Where: path}
	unit, err := os.ReadFile(path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return st, nil
	case err != nil || !ownUnit(unit, label):
		st.Defined, st.Foreign = true, true
		return st, nil
	}
	st.Defined, st.Path = true, systemdPath(unit)
	name := label + ".service"
	enabled, _ := systemctl(ctx, "is-enabled", name)
	st.Enabled = enabled == "enabled"
	_, err = systemctl(ctx, "is-active", "--quiet", name)
	st.Running = err == nil
	return st, nil
}

// Register writes the unit and enables it. A running server keeps the
// definition it was started with until it starts again.
func (systemd) Register(ctx context.Context, def ServiceDef) (bool, error) {
	unit, err := systemdUnit(def)
	if err != nil {
		return false, err
	}
	path, err := disk.SystemdUnitPath(def.Label)
	if err != nil {
		return false, err
	}
	changed := true
	if existing, err := os.ReadFile(path); err == nil && bytes.Equal(existing, unit) {
		changed = false
	} else if err := disk.InstallSystemdUnit(def.Label, unit); err != nil {
		return false, err
	}
	if _, err := systemctl(ctx, "daemon-reload"); err != nil {
		return false, err
	}
	_, err = systemctl(ctx, "enable", def.Label+".service")
	return changed, err
}

func (systemd) Start(ctx context.Context, label string, ready func() error) error {
	if _, err := systemctl(ctx, "start", label+".service"); err != nil {
		return err
	}
	return ready()
}

// Stop ends the server at once, as launchd's bootout does.
func (systemd) Stop(ctx context.Context, label string, _ func() (func() error, error)) error {
	_, err := systemctl(ctx, "stop", label+".service")
	return err
}

func (systemd) Unregister(ctx context.Context, label string) error {
	if _, err := systemctl(ctx, "disable", label+".service"); err != nil {
		return err
	}
	if err := disk.RemoveSystemdUnit(label); err != nil {
		return err
	}
	_, err := systemctl(ctx, "daemon-reload")
	return err
}

// RestartAfterExit lets the restart through: systemd starts the server
// again (Restart=always), and a server lacia did not register may run
// under another supervisor, such as Kubernetes.
func (systemd) RestartAfterExit(context.Context, string) error { return nil }
