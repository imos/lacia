package main

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/imos/lacia-system/internal/effect/disk"
	"github.com/imos/lacia-system/internal/notify"
	"github.com/imos/lacia-system/internal/platform"
)

type notifierFake struct {
	shown []platform.Notification
	err   error
}

func (n *notifierFake) Show(_ context.Context, shown platform.Notification) error {
	n.shown = append(n.shown, shown)
	return n.err
}

// The agent shows a notice once, with the page a click may open. A notice
// the OS could not show is tried again at the next poll.
func TestNoticeDelivery(t *testing.T) {
	files, err := disk.OpenTools(filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	defer files.Close()
	now := time.Now()
	at := float64(now.Unix())
	m := notify.Manifest{Version: notify.Version, Health: notify.Health{CheckedAt: at, Transport: notify.HealthOK}, Notices: []notify.Notice{
		{ID: "task-T1000-1", Kind: notify.KindTask, Title: "確認をお願いします", Body: "T1000 調べもの", URL: "http://127.0.0.1:10148/tasks/T1000", Fire: at, Expires: at + 86400},
		{ID: "routine-action-R1-3", Kind: notify.KindTask, Title: "定期タスク", URL: "http://127.0.0.1:10148/routines/R1#task", Fire: at, Expires: at + 86400},
	}}
	fake := &notifierFake{err: &platform.Unsupported{OS: "Linux", Feature: "通知", Instead: "ホームの画面で確かめてください。"}}
	d := &noticeDelivery{files: files, notifier: fake, site: "http://127.0.0.1:10148"}
	if d.state, err = notify.LoadDelivery(files, deliveryName); err != nil {
		t.Fatal(err)
	}
	d.deliver(context.Background(), m, notify.DefaultConfig(), now)
	if len(fake.shown) != 1 || len(d.state.Shown) != 0 {
		t.Fatalf("an unsupported OS: shown %v, remembered %v", fake.shown, d.state.Shown)
	}
	fake.shown, fake.err = nil, nil
	d.deliver(context.Background(), m, notify.DefaultConfig(), now)
	want := []platform.Notification{
		{Title: "確認をお願いします", Body: "T1000 調べもの", Page: "http://127.0.0.1:10148/tasks/T1000"},
		{Title: "定期タスク"},
	}
	if !slices.Equal(fake.shown, want) {
		t.Errorf("shown %+v, want %+v", fake.shown, want)
	}
	again, err := notify.LoadDelivery(files, deliveryName)
	if err != nil || len(again.Shown) != 2 {
		t.Errorf("remembered %v, %v", again, err)
	}
	fake.shown, fake.err = nil, errors.New("exit status 1")
	d.deliver(context.Background(), m, notify.DefaultConfig(), now)
	if len(fake.shown) != 0 {
		t.Errorf("shown again: %+v", fake.shown)
	}
}
