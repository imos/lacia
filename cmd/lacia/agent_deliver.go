package main

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/imos/lacia-system/internal/effect/disk"
	"github.com/imos/lacia-system/internal/notify"
	"github.com/imos/lacia-system/internal/platform"
)

const (
	// deliveryName is where lacia agent remembers the notices it showed.
	deliveryName = "delivery.json"
	// agentStopName asks lacia agent to end. Task Scheduler cannot end it
	// otherwise without cutting a write short (agentDrain).
	agentStopName = "stop-request"
)

// noticeDelivery shows the notices whose time has come, on Linux and
// Windows, where no app of lacia's does (lacia agent --notify). Which ones,
// and when, internal/notify decides as the menu-bar app of macOS does.
type noticeDelivery struct {
	files    *disk.Dir
	notifier platform.Notifier
	site     string
	state    *notify.Delivery
	failure  string // what was logged last, so that a lasting failure is logged once
}

// newNoticeDelivery is nil when the agent leaves the notices to the app.
func newNoticeDelivery(files *disk.Dir, show bool, site string) (*noticeDelivery, error) {
	if !show {
		return nil, nil
	}
	state, err := notify.LoadDelivery(files, deliveryName)
	if err != nil {
		return nil, err
	}
	return &noticeDelivery{files: files, notifier: osPlatform.Notifier, site: site, state: state}, nil
}

// deliver shows the notices of the manifest whose time has come.
func (d *noticeDelivery) deliver(ctx context.Context, m notify.Manifest, c notify.Config, now time.Time) {
	if d == nil {
		return
	}
	for _, n := range d.state.Due(m, c, now) {
		// Remembered before it is shown, as the app does: a crash in
		// between loses the notice rather than shows it twice.
		d.state.Shown[n.ID] = n.Fire
		if err := notify.SaveDelivery(d.files, deliveryName, d.state); err != nil {
			delete(d.state.Shown, n.ID)
			d.fail(err)
			return
		}
		err := d.notifier.Show(ctx, platform.Notification{Title: n.Title, Body: n.Body, Page: notify.Destination(n.URL, n.ID, d.site)})
		if err != nil {
			delete(d.state.Shown, n.ID)
			d.fail(err)
			if errors.Is(err, errors.ErrUnsupported) {
				// The others would fail alike.
				break
			}
			continue
		}
		d.failure = ""
		slog.Info("notice shown", "id", n.ID, "kind", n.Kind)
	}
	if err := notify.SaveDelivery(d.files, deliveryName, d.state); err != nil {
		d.fail(err)
	}
}

func (d *noticeDelivery) fail(err error) {
	if err.Error() == d.failure {
		return
	}
	d.failure = err.Error()
	slog.Error("show notices", "detail", "この端末で通知を出せませんでした。", "error", err)
}

// wait is how long the agent may sleep before the next notice is due.
func (d *noticeDelivery) wait(m notify.Manifest, c notify.Config, now time.Time, max time.Duration) time.Duration {
	if d == nil {
		return max
	}
	return d.state.Next(m, c, now, max)
}

// agentStopRequested tells whether lacia setup or lacia uninstall asked
// the agent to end.
func agentStopRequested(files *disk.Dir) bool {
	_, err := files.Lstat(agentStopName)
	return err == nil
}
