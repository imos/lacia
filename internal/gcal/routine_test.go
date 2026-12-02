package gcal

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/imos/lacia-system/internal/effect/disk"
	"github.com/imos/lacia-system/internal/task"
)

func TestRoutineCalendarReturnsOnlyCurrentSharedEvents(t *testing.T) {
	const reader = "reader@example.invalid"
	const shared = "fixture@group.calendar.google.com"
	mux := http.NewServeMux()
	var mode atomic.Value
	mode.Store("initial")
	mux.HandleFunc("POST /token", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"access_token":"fixture"}`)
	})
	mux.HandleFunc("GET /api/calendars/primary", func(w http.ResponseWriter, r *http.Request) {
		account := reader
		if mode.Load() == "wrong-account" {
			account = "wrong@example.invalid"
		}
		fmt.Fprintf(w, `{"id":%q}`, account)
	})
	mux.HandleFunc("GET /api/calendars/"+shared+"/events", func(w http.ResponseWriter, r *http.Request) {
		if mode.Load() == "wrong-account" {
			t.Error("attempted to read calendar with the wrong account")
		}
		q := r.URL.Query()
		if q.Get("timeMin") != "2026-11-30T00:00:00+09:00" || q.Get("timeMax") != "2026-12-01T05:00:00+09:00" || q.Get("showDeleted") != "false" {
			t.Errorf("unexpected range: %v", q)
		}
		if q.Get("pageToken") == "" {
			fmt.Fprint(w, `{"accessRole":"reader","nextPageToken":"two","items":[{"id":"private","visibility":"private","summary":"秘密です"},{"id":"cancelled","status":"cancelled"}]}`)
			return
		}
		if mode.Load() == "incomplete" {
			http.Error(w, "second page missing", http.StatusServiceUnavailable)
			return
		}
		if mode.Load() == "cancelled" {
			fmt.Fprint(w, `{"accessRole":"reader","items":[]}`)
			return
		}
		start := "14:00"
		if mode.Load() == "changed" {
			start = "14:20"
		}
		fmt.Fprintf(w, `{"accessRole":"reader","items":[{"id":"occurrence","etag":%q,"recurringEventId":"series","originalStartTime":{"dateTime":"2026-11-30T14:00:00+09:00"},"start":{"dateTime":"2026-11-30T%s:00+09:00"},"end":{"dateTime":"2026-11-30T15:00:00+09:00"},"summary":"授業参観","location":"架空の学校","description":"連携先へ渡さない本文"}]}`, "rev-"+start, start)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	dir, err := disk.OpenTools(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	store := &Store{Dir: dir, Name: "fixture.json"}
	if err := store.Put(reader, Credential{RefreshToken: "fixture"}); err != nil {
		t.Fatal(err)
	}
	fetch := Fetcher{Store: store, Client: &Client{Endpoints: Endpoints{Token: srv.URL + "/token", API: srv.URL + "/api"}}}
	from := time.Date(2026, 11, 30, 0, 0, 0, 0, task.JST)
	for _, id := range []string{"primary", reader, "other@example.invalid"} {
		if _, err := fetch.ReadRoutineCalendar(context.Background(), RoutineCalendar{Account: reader, ID: id}, from, from.AddDate(0, 0, 1)); err == nil {
			t.Errorf("accepted a primary calendar id %q", id)
		}
	}
	for _, step := range []struct {
		mode, start string
		fail        bool
	}{
		{mode: "initial", start: "2026-11-30T14:00:00+09:00"},
		{mode: "changed", start: "2026-11-30T14:20:00+09:00"},
		{mode: "cancelled"},
		{mode: "incomplete", fail: true},
		{mode: "wrong-account", fail: true},
	} {
		mode.Store(step.mode)
		got, err := fetch.ReadRoutineCalendar(context.Background(), RoutineCalendar{Account: reader, ID: shared}, from, from.Add(29*time.Hour))
		if (err != nil) != step.fail || (len(got.Events) == 0) != (step.start == "") {
			t.Fatalf("%s: got %+v, err = %v", step.mode, got, err)
		}
		if len(got.Events) == 0 {
			continue
		}
		event := got.Events[0]
		if len(got.Events) != 1 || event.Start["dateTime"] != step.start || event.Revision != "rev-"+step.start[11:16] || event.OriginalStart == nil || event.OriginalStart.DateTime != "2026-11-30T14:00:00+09:00" || event.RecurringEventID != "series" {
			t.Fatalf("%s: unexpected events: %+v", step.mode, got.Events)
		}
		data, err := json.Marshal(got)
		if err != nil || strings.Contains(string(data), "連携先へ渡さない本文") || strings.Contains(string(data), "秘密です") {
			t.Fatalf("shared private data: %s, %v", data, err)
		}
	}
}
