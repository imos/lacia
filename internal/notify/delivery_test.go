package notify

import (
	"path/filepath"
	"slices"
	"testing"
	"time"
)

// deliveryAt is a manifest written at now, as lacia agent writes it right
// before it shows the notices.
func deliveryAt(now time.Time, notices ...Notice) Manifest {
	return Manifest{Version: Version, Notices: notices, MeetingChecks: map[string]int{},
		Health: Health{CheckedAt: seconds(now), Tasks: HealthOK, Calendar: HealthOK, Transport: HealthOK}}
}

func ids(notices []Notice) []string {
	var out []string
	for _, n := range notices {
		out = append(out, n.ID)
	}
	return out
}

// A notice is shown once its time has come, and only once, as the app
// hands each notice to the OS once (accepted.json).
func TestDeliveryShowsEachNoticeOnce(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	at := seconds(now)
	task := Notice{ID: "task-T1000-1", Kind: KindTask, Title: "確認をお願いします", Fire: at, Expires: at + 86400}
	later := Notice{ID: "sync-1", Kind: "sync", Title: "同期", Fire: at + 2, Expires: at + 600}
	gone := Notice{ID: "task-T0999-1", Kind: KindTask, Fire: at - 86400, Expires: at}
	m := deliveryAt(now, task, later, gone)
	d := &Delivery{Shown: map[string]float64{}}
	if got := ids(d.Due(m, DefaultConfig(), now)); !slices.Equal(got, []string{task.ID}) {
		t.Errorf("due at first: %v", got)
	}
	if got := d.Next(m, DefaultConfig(), now, 30*time.Second); got != 2*time.Second {
		t.Errorf("Next = %v, want the fire of the sync notice", got)
	}
	d.Shown[task.ID] = task.Fire
	if got := ids(d.Due(deliveryAt(now.Add(2*time.Second), task, later), DefaultConfig(), now.Add(2*time.Second))); !slices.Equal(got, []string{later.ID}) {
		t.Errorf("due two seconds later: %v", got)
	}
	// A notice shown more than 30 days ago is forgotten.
	d.Shown["task-T0001-1"] = at - 31*86400
	d.Due(m, DefaultConfig(), now)
	if _, ok := d.Shown["task-T0001-1"]; ok {
		t.Error("an entry of 31 days ago was kept")
	}
	// Notices of the sync and of the work connection need a fresh manifest.
	stale := deliveryAt(now.Add(-100*time.Second), later)
	if got := d.Due(stale, DefaultConfig(), now.Add(2*time.Second)); len(got) != 0 {
		t.Errorf("a stale manifest showed %v", ids(got))
	}
	off := DefaultConfig()
	off.Enabled = false
	if got := (&Delivery{Shown: map[string]float64{}}).Due(m, off, now); len(got) != 0 {
		t.Errorf("disabled notifications showed %v", ids(got))
	}
}

// A meeting notice waits for the check of the calendar one minute before
// the meeting, or for 35 seconds after its fire, as the app's does.
func TestDeliveryWaitsForTheMeetingCheck(t *testing.T) {
	start := time.Unix(1_800_000_000, 0)
	meeting := Notice{ID: "meeting-a", Kind: KindMeeting, Title: "会議が1分後に始まります", Body: "10:00 定例", Fire: seconds(start) - 60, Expires: seconds(start)}
	fire := start.Add(-time.Minute)
	d := &Delivery{Shown: map[string]float64{}}
	if got := d.Due(deliveryAt(fire.Add(-time.Minute), meeting), DefaultConfig(), fire.Add(-time.Minute)); len(got) != 0 {
		t.Errorf("a meeting was shown early: %v", ids(got))
	}
	if !slices.Equal(ids(d.Meetings), []string{meeting.ID}) {
		t.Fatalf("the plan is %v", ids(d.Meetings))
	}
	if got := d.Due(deliveryAt(fire, meeting), DefaultConfig(), fire); len(got) != 0 {
		t.Errorf("a meeting was shown before its check: %v", ids(got))
	}
	if got := d.Next(deliveryAt(fire, meeting), DefaultConfig(), fire, 30*time.Second); got != 30*time.Second {
		t.Errorf("Next before the check = %v", got)
	}
	checked := deliveryAt(fire, meeting)
	checked.MeetingChecks[meeting.ID] = 1
	if got := d.Due(checked, DefaultConfig(), fire); !slices.Equal(ids(got), []string{meeting.ID}) || got[0].Title != meeting.Title {
		t.Errorf("after the check: %+v", got)
	}
	// Without the check, it is shown 35 seconds late, saying that the
	// meeting starts soon.
	got := (&Delivery{Shown: map[string]float64{}, Meetings: []Notice{meeting}}).Due(deliveryAt(fire.Add(35*time.Second), meeting), DefaultConfig(), fire.Add(35*time.Second))
	if !slices.Equal(ids(got), []string{meeting.ID}) || got[0].Title != "会議がまもなく始まります" {
		t.Errorf("35 seconds after the fire: %+v", got)
	}
}

// The meetings planned before stay planned while the server cannot be
// reached or the calendar cannot be read, and are shown without waiting
// for a check that cannot happen.
func TestDeliveryKeepsThePlanThroughFailures(t *testing.T) {
	start := time.Unix(1_800_000_000, 0)
	meeting := Notice{ID: "meeting-a", Kind: KindMeeting, Fire: seconds(start) - 60, Expires: seconds(start)}
	fire := start.Add(-time.Minute)
	failed := deliveryAt(fire)
	failed.Health.Transport = HealthFailed
	d := &Delivery{Shown: map[string]float64{}, Meetings: []Notice{meeting}}
	if got := d.Due(failed, DefaultConfig(), fire); !slices.Equal(ids(got), []string{meeting.ID}) {
		t.Errorf("with a failed transport: %v", ids(got))
	}
	unreadable := deliveryAt(fire)
	unreadable.Health.Calendar = HealthUnavailable
	d = &Delivery{Shown: map[string]float64{}, Meetings: []Notice{meeting}}
	d.Due(unreadable, DefaultConfig(), fire.Add(-time.Minute))
	if !slices.Equal(ids(d.Meetings), []string{meeting.ID}) {
		t.Errorf("an unreadable calendar dropped the plan: %v", ids(d.Meetings))
	}
	// A calendar read in full replaces the plan: the meeting was cancelled.
	d.Due(deliveryAt(fire.Add(-time.Minute)), DefaultConfig(), fire.Add(-time.Minute))
	if len(d.Meetings) != 0 {
		t.Errorf("a cancelled meeting stayed planned: %v", ids(d.Meetings))
	}
}

// A click opens only pages of the configured site, and for a meeting, an
// event of Google Calendar, as the app's notificationDestination does.
func TestDestination(t *testing.T) {
	const event = "https://calendar.google.com/calendar/event?eid=abc&ctz=Asia/Tokyo"
	for _, c := range []struct {
		value, id, site string
		ok              bool
	}{
		{"http://127.0.0.1:10148/tasks/T1000", "task-T1000-1", "", true},
		{"http://127.0.0.1:10148/tasks/T1000", "task-T1000-1", "http://127.0.0.1:10148/", true},
		{"https://lacia.example/tasks/T1000", "task-T1000-1", "https://lacia.example", true},
		{"http://127.0.0.1:10149/tasks/T1000", "task-T1000-1", "", false},
		{"http://lacia.example/tasks/T1000", "task-T1000-1", "http://lacia.example", false},
		{"https://other.example/tasks/T1000", "task-T1000-1", "https://lacia.example", false},
		{"https://user@lacia.example/", "task-T1000-1", "https://lacia.example", false},
		{"http://127.0.0.1:10148/routines/R1/receipts/3#task", "routine-action-R1-3", "", false},
		{"http://127.0.0.1:10148/?a=1", "task-T1000-1", "", false},
		{event, "meeting-a", "", true},
		{event, "task-T1000-1", "", false},
		{"https://calendar.google.com/calendar/event?eid=abc&x=1", "meeting-a", "", false},
		{"https://calendar.google.com/calendar/event?eid=", "meeting-a", "", false},
		{"https://calendar.google.com/calendar/event?eid=abc#x", "meeting-a", "", false},
		{"http://calendar.google.com/calendar/event?eid=abc", "meeting-a", "", false},
		{"https://evil.example/calendar/event?eid=abc", "meeting-a", "", false},
	} {
		want := ""
		if c.ok {
			want = c.value
		}
		if got := Destination(c.value, c.id, c.site); got != want {
			t.Errorf("Destination(%q, %q, %q) = %q, want %q", c.value, c.id, c.site, got, want)
		}
	}
}

func TestDeliveryIsKept(t *testing.T) {
	dir := testDir(t, filepath.Join(t.TempDir(), "private"))
	d, err := LoadDelivery(dir, "delivery.json")
	if err != nil || len(d.Shown) != 0 {
		t.Fatalf("a first run: %+v, %v", d, err)
	}
	d.Shown["task-T1000-1"] = 1_800_000_000
	d.Meetings = []Notice{{ID: "meeting-a", Kind: KindMeeting, Fire: 1, Expires: 2}}
	if err := SaveDelivery(dir, "delivery.json", d); err != nil {
		t.Fatal(err)
	}
	got, err := LoadDelivery(dir, "delivery.json")
	if err != nil || got.Shown["task-T1000-1"] != 1_800_000_000 || !slices.Equal(ids(got.Meetings), []string{"meeting-a"}) {
		t.Errorf("read back %+v, %v", got, err)
	}
}
