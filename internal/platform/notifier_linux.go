package platform

import (
	"bytes"
	"context"
	"log/slog"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/imos/lacia-system/internal/effect/program"
)

// notifySend shows notifications with notify-send, which hands them to the
// desktop's notification server. A click on one with a page opens the page
// with opener.
type notifySend struct{ opener Opener }

// clickWait is how long a click on a notification still opens its page:
// as long as a notice of a task stays valid.
const clickWait = 24 * time.Hour

// notifyActions tells whether notify-send can wait for a click. --action
// and --wait came with libnotify 0.7.10; older ones refuse them.
var notifyActions = sync.OnceValue(func() bool {
	help, err := program.NotifySend().Output(context.Background(), "", "--help")
	return err == nil && bytes.Contains(help, []byte("--wait"))
})

func (s notifySend) Show(ctx context.Context, n Notification) error {
	if os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" {
		return &Unsupported{OS: "Linux", Feature: "画面がないので、通知", Instead: notifyInstead}
	}
	send := program.NotifySend()
	if _, err := send.Find(); err != nil {
		return &Unsupported{OS: "Linux", Feature: "notify-sendが見つからないので、通知", Instead: "libnotify-binを入れるか、" + notifyInstead}
	}
	args := []string{"--app-name=レイシア", "--", n.Title, n.Body}
	if n.Page == "" {
		_, err := send.Output(ctx, "", args...)
		return err
	}
	if err := webPage(n.Page); err != nil {
		return err
	}
	if !notifyActions() {
		// The owner opens the page from the text instead.
		args[len(args)-1] += "\n" + n.Page
		_, err := send.Output(ctx, "", args...)
		return err
	}
	wait, cancel := context.WithTimeout(ctx, clickWait)
	cmd := send.Command(wait, append([]string{"--wait", "--action=default=開く"}, args...)...)
	var clicked bytes.Buffer
	cmd.Stdout = &clicked
	if err := cmd.Start(); err != nil {
		cancel()
		return err
	}
	// notify-send prints the action once the owner clicks, and ends when
	// the notification is closed.
	go func() {
		defer cancel()
		if cmd.Wait() != nil || strings.TrimSpace(clicked.String()) != "default" {
			return
		}
		if err := s.opener.Open(ctx, n.Page); err != nil {
			slog.Error("open the page of a notification", "detail", "通知のページを開けませんでした。", "page", n.Page, "error", err)
		}
	}()
	return nil
}
