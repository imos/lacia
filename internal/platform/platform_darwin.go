package platform

import (
	"context"
	"os"
	"path/filepath"
	"strconv"

	"github.com/imos/lacia-system/internal/effect/program"
)

func Current() Platform {
	return Platform{OS: "macOS", Service: launchd{}, Opener: macOpener{}, Notifier: appNotifier{}, Awake: caffeinate{}}
}

// caffeinate holds off idle sleep, not the sleep of a closed lid. It ends
// by itself when this process does.
type caffeinate struct{}

func (caffeinate) Hold(ctx context.Context, _ string) (func(), error) {
	cmd := program.Caffeinate().Command(ctx, "-i", "-w", strconv.Itoa(os.Getpid()))
	return holdWhile(cmd, func(cmd *program.Cmd) { cmd.Process.Kill() })
}

// appNotifier leaves the notifications to the menu-bar app, which holds
// the permission to notify.
type appNotifier struct{}

func (appNotifier) Show(context.Context, Notification) error {
	return &Unsupported{OS: "macOS", Feature: "lacia agentが自分で出す通知", Instead: "通知は、メニューバーの通知アプリが出します。lacia setup --notifierで入れてください。"}
}

type macOpener struct{}

func (macOpener) Open(ctx context.Context, page string) error {
	if err := webPage(page); err != nil {
		return err
	}
	_, err := program.Open().Output(ctx, "", page)
	return err
}

// GuardedFolders are the folders macOS asks for permission to read again
// after each update of a binary signed ad hoc, and the one iCloud syncs.
func GuardedFolders(home string) []Guarded {
	const why = "macOSが許可を求め直す場所か、iCloudが同期する場所"
	var guarded []Guarded
	for _, name := range []string{"Documents", "Desktop", "Downloads", "Library/Mobile Documents"} {
		guarded = append(guarded, Guarded{Dir: filepath.Join(home, name), Why: why})
	}
	return guarded
}
