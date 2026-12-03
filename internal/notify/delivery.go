package notify

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/imos/lacia-system/internal/effect/disk"
)

// Delivery is what lacia agent remembers of the notices it shows itself,
// on Linux and Windows. It decides as the menu-bar app of macOS does
// (macos/notifier/LaciaNotifier.swift), which schedules the notices with
// the OS instead: Shown is the app's accepted.json, and Meetings its
// meeting-plan.json. The functions below keep the names of the app's.
type Delivery struct {
	Shown    map[string]float64 `json:"shown"`    // notice ID: its fire, in Unix seconds
	Meetings []Notice           `json:"meetings"` // the meeting notices last planned
}

// LoadDelivery reads what was shown. A missing file is a first run.
func LoadDelivery(dir *disk.Dir, name string) (*Delivery, error) {
	d := &Delivery{}
	raw, err := dir.ReadFile(name)
	if err == nil {
		err = json.Unmarshal(raw, d)
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("%s: %w", filepath.Join(dir.Path(), name), err)
	}
	if d.Shown == nil {
		d.Shown = map[string]float64{}
	}
	return d, nil
}

// SaveDelivery writes it, as the state is written: only the owner may read it.
func SaveDelivery(dir *disk.Dir, name string, d *Delivery) error {
	if d.Meetings == nil {
		d.Meetings = []Notice{}
	}
	return writeJSON(dir, name, d)
}

// Due returns the notices of m to show at now that were not shown before,
// in the order of their fire, and updates the meeting plan. A meeting
// notice whose time has passed by ten seconds says that the meeting starts
// soon, as the app's does.
func (d *Delivery) Due(m Manifest, c Config, at time.Time) []Notice {
	now := seconds(at)
	for id, fire := range d.Shown {
		if fire <= now-30*86400 {
			delete(d.Shown, id)
		}
	}
	fresh := manifestFresh(m, now)
	d.Meetings = meetingDeliveryPlan(m, c, fresh, d.Meetings, now)
	var due []Notice
	listed := map[string]bool{}
	add := func(n Notice) {
		if _, shown := d.Shown[n.ID]; shown || listed[n.ID] || n.Expires <= now {
			return
		}
		listed[n.ID] = true
		if n.Kind == KindMeeting && now-n.Fire >= 10 {
			n.Title = "会議がまもなく始まります"
		}
		due = append(due, n)
	}
	for _, n := range manifestNotices(m, c, fresh) {
		// The app hands a notice due within a second to the OS at once.
		if n.Kind != KindMeeting && n.Fire <= now+1 {
			add(n)
		}
	}
	for _, n := range dueMeetings(m, c, fresh, now, d.Meetings) {
		add(n)
	}
	slices.SortStableFunc(due, func(a, b Notice) int { return cmp.Compare(a.Fire, b.Fire) })
	return due
}

// Next is how long until a notice of m that has not been shown may become
// due, or max when none will sooner.
func (d *Delivery) Next(m Manifest, c Config, at time.Time, max time.Duration) time.Duration {
	now := seconds(at)
	next := now + max.Seconds()
	for _, n := range append(manifestNotices(m, c, manifestFresh(m, now)), d.Meetings...) {
		if _, shown := d.Shown[n.ID]; shown || n.Expires <= now {
			continue
		}
		// A meeting waits for its last check, or for 35 seconds after it.
		for _, when := range []float64{n.Fire, n.Fire + 35} {
			if when > now && when < next {
				next = when
			}
		}
	}
	return time.Duration((next - now) * float64(time.Second))
}

// manifestFresh is the app's test of manifest.json: one written less than
// 100 seconds ago, by a writer whose clock is at most two seconds ahead.
func manifestFresh(m Manifest, now float64) bool {
	return m.Version == Version && -2 <= now-m.Health.CheckedAt && now-m.Health.CheckedAt < 100
}

func manifestNotices(m Manifest, c Config, fresh bool) []Notice {
	if !c.Enabled || m.Version != Version {
		return nil
	}
	return keep(m.Notices, func(n Notice) bool {
		switch n.Kind {
		case KindTask:
			return true
		case "sync", "work-auth":
			return fresh
		}
		return c.MeetingNotifications && (c.MeetingSource == "snapshot" || c.MeetingSource == "linked")
	})
}

func canReconcileManifest(m Manifest, fresh bool) bool {
	return fresh && m.Health.Transport != HealthFailed
}

// meetingDeliveryPlan keeps the meetings planned before through a failed
// transport or a restart of the agent. Only a usable manifest replaces them.
func meetingDeliveryPlan(m Manifest, c Config, fresh bool, saved []Notice, now float64) []Notice {
	if !c.Enabled || !c.MeetingNotifications || c.MeetingSource != "snapshot" && c.MeetingSource != "linked" {
		return []Notice{}
	}
	future := func(n Notice) bool { return n.Expires > now }
	if canReconcileManifest(m, fresh) && (m.Health.Calendar == HealthOK || m.Health.Calendar == HealthPartial) {
		return keep(manifestNotices(m, c, fresh), func(n Notice) bool { return n.Kind == KindMeeting && future(n) })
	}
	return keep(saved, future)
}

// dueMeetings gives the check of the calendar one minute before a meeting
// time to finish. Without a usable manifest, nothing holds the plan back.
func dueMeetings(m Manifest, c Config, fresh bool, now float64, saved []Notice) []Notice {
	return keep(meetingDeliveryPlan(m, c, fresh, saved, now), func(n Notice) bool {
		if !meetingIsDue(n, now) {
			return false
		}
		return !canReconcileManifest(m, fresh) || m.MeetingChecks[n.ID] == 1 || now >= n.Fire+35
	})
}

func meetingIsDue(n Notice, now float64) bool {
	return n.Kind == KindMeeting && n.Fire <= now && now < n.Expires
}

// defaultSite is the server a notice opens when the configuration names none.
const defaultSite = "http://127.0.0.1:10148"

// Destination is the page a click on the notice opens, or "" when the
// notice may open none: only pages of the configured site, and for a
// meeting, an event page of Google Calendar. Plain http is accepted only
// for a server on this machine.
func Destination(value, id, site string) string {
	if siteAllows(value, site) || strings.HasPrefix(id, "meeting-") && calendarEventAllows(value) {
		return value
	}
	return ""
}

func siteAllows(value, site string) bool {
	if site == "" {
		site = defaultSite
	}
	base, err := url.Parse(strings.TrimRight(site, "/"))
	if err != nil {
		return false
	}
	u, err := url.Parse(value)
	if err != nil || strings.ContainsAny(value, "?#") || u.User != nil {
		return false
	}
	host := u.Hostname()
	return u.Scheme == base.Scheme && host != "" && host == base.Hostname() && u.Port() == base.Port() &&
		(u.Scheme == "https" || u.Scheme == "http" && (host == "127.0.0.1" || host == "localhost"))
}

// calendarEventAllows accepts what calendar.SafeLink keeps of an event link.
func calendarEventAllows(value string) bool {
	u, err := url.Parse(value)
	if err != nil || u.Scheme != "https" || u.User != nil || strings.Contains(value, "#") || u.EscapedPath() != "/calendar/event" {
		return false
	}
	if host := strings.ToLower(u.Hostname()); host != "calendar.google.com" && host != "www.google.com" || u.Port() != "" && u.Port() != "443" {
		return false
	}
	query, err := url.ParseQuery(u.RawQuery)
	if err != nil || len(query["eid"]) == 0 {
		return false
	}
	for name, values := range query {
		if name != "eid" && name != "ctz" || slices.Contains(values, "") {
			return false
		}
	}
	return true
}
