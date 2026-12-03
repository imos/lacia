package platform

import (
	"context"
	"os"

	"github.com/imos/lacia-system/internal/effect/program"
)

func Current() Platform {
	return Platform{OS: "Linux", Service: systemd{}, Opener: xdgOpener{}, Notifier: notifySend{xdgOpener{}}, Awake: systemdInhibit{}}
}

// systemdInhibit asks logind to hold off what idleness would do, as
// caffeinate -i does on macOS. The lock lasts while the command it runs,
// cat, reads a pipe from this process: closing the pipe ends it, and so
// does the end of this process.
type systemdInhibit struct{}

func (systemdInhibit) Hold(ctx context.Context, reason string) (func(), error) {
	cmd := program.SystemdInhibit().Command(ctx, "--what=idle", "--who=lacia", "--why="+reason, "--mode=block", "cat")
	input, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	return holdWhile(cmd, func(*program.Cmd) { input.Close() })
}

// xdgOpener opens pages with xdg-open, which hands them to the browser the
// desktop has chosen. A server without a screen has no browser to show.
type xdgOpener struct{}

func (xdgOpener) Open(ctx context.Context, page string) error {
	if err := webPage(page); err != nil {
		return err
	}
	if os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" {
		return &Unsupported{OS: "Linux", Feature: "画面がないので、ブラウザー", Instead: openInstead(page)}
	}
	xdgOpen := program.XdgOpen()
	if _, err := xdgOpen.Find(); err != nil {
		return &Unsupported{OS: "Linux", Feature: "xdg-openが見つからないので、ブラウザー", Instead: "xdg-utilsを入れるか、" + openInstead(page)}
	}
	_, err := xdgOpen.Output(ctx, "", page)
	return err
}

// GuardedFolders is empty: no folder here is known to break a repository.
func GuardedFolders(string) []Guarded { return nil }
