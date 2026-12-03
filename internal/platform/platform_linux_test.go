package platform

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// Without a screen, or without xdg-open, the page is not opened, and the
// owner is told to open it elsewhere.
func TestLinuxOpenerWithoutABrowser(t *testing.T) {
	const page = "http://127.0.0.1:10148/"
	t.Setenv("DISPLAY", "")
	t.Setenv("WAYLAND_DISPLAY", "")
	err := xdgOpener{}.Open(context.Background(), page)
	if !errors.Is(err, errors.ErrUnsupported) || !strings.Contains(err.Error(), "画面がない") || !strings.Contains(err.Error(), page) {
		t.Errorf("without a screen, Open returned %v", err)
	}

	t.Setenv("DISPLAY", ":0")
	t.Setenv("PATH", t.TempDir())
	err = xdgOpener{}.Open(context.Background(), page)
	if !errors.Is(err, errors.ErrUnsupported) || !strings.Contains(err.Error(), "xdg-open") || !strings.Contains(err.Error(), page) {
		t.Errorf("without xdg-open, Open returned %v", err)
	}
}

// Without systemd-inhibit, Hold says so at once, and the caller goes on.
func TestSystemdInhibitMissing(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	if release, err := (systemdInhibit{}).Hold(context.Background(), "test"); err == nil || release != nil {
		t.Errorf("Hold without systemd-inhibit returned %v", err)
	}
}
