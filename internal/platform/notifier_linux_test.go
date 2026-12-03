package platform

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Without a screen, or without notify-send, nothing is shown, and the
// owner is told where to look instead.
func TestNotifySendWithoutADesktop(t *testing.T) {
	t.Setenv("DISPLAY", "")
	t.Setenv("WAYLAND_DISPLAY", "")
	err := notifySend{}.Show(context.Background(), Notification{Title: "確認をお願いします", Body: "T1000"})
	if !errors.Is(err, errors.ErrUnsupported) || !strings.Contains(err.Error(), "画面がない") || !strings.Contains(err.Error(), "ホームの画面") {
		t.Errorf("without a screen, Show returned %v", err)
	}
	t.Setenv("WAYLAND_DISPLAY", "wayland-0")
	t.Setenv("PATH", t.TempDir())
	err = notifySend{}.Show(context.Background(), Notification{Title: "確認をお願いします", Body: "T1000"})
	if !errors.Is(err, errors.ErrUnsupported) || !strings.Contains(err.Error(), "notify-send") {
		t.Errorf("without notify-send, Show returned %v", err)
	}
}

// A click on the notification opens its page, once notify-send reports
// the action.
func TestNotifySendOpensThePageOnClick(t *testing.T) {
	dir := t.TempDir()
	calls := filepath.Join(dir, "calls")
	fake := `#!/bin/sh
[ "$1" = --help ] && { echo '  -w, --wait'; exit 0; }
printf '%s\n' "$@" >> "` + calls + `"
[ "$1" = --wait ] && echo default
exit 0
`
	if err := os.WriteFile(filepath.Join(dir, "notify-send"), []byte(fake), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	t.Setenv("DISPLAY", ":0")
	opener := &pageOpener{opened: make(chan string, 1)}
	const page = "http://127.0.0.1:10148/tasks/T1000"
	if err := (notifySend{opener}).Show(context.Background(), Notification{Title: "確認をお願いします", Body: "-T1000", Page: page}); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-opener.opened:
		if got != page {
			t.Errorf("the click opened %q, want %q", got, page)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the click did not open the page")
	}
	got, _ := os.ReadFile(calls)
	if want := "--wait\n--action=default=開く\n--app-name=レイシア\n--\n確認をお願いします\n-T1000\n"; string(got) != want {
		t.Errorf("notify-send was run with\n%s\nwant\n%s", got, want)
	}
}

type pageOpener struct{ opened chan string }

func (o *pageOpener) Open(_ context.Context, page string) error {
	o.opened <- page
	return nil
}
