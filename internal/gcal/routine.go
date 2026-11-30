package gcal

import (
	"context"
	"errors"
	"strings"
	"time"
)

// RoutineCalendar pins one shared calendar to a specific connected account.
type RoutineCalendar struct {
	Account string `json:"account"`
	ID      string `json:"id"`
}

func (c RoutineCalendar) Valid() bool {
	const sharedDomain = "@group.calendar.google.com"
	id := strings.ToLower(c.ID)
	return strings.TrimSpace(c.Account) != "" && !strings.EqualFold(c.Account, c.ID) &&
		strings.HasSuffix(id, sharedDomain) && len(id) > len(sharedDomain)
}

// RoutineEvents comes from one complete reading, never from a snapshot.
type RoutineEvents struct {
	CalendarID string         `json:"calendar_id"`
	FetchedAt  time.Time      `json:"fetched_at"`
	From       time.Time      `json:"from"`
	Until      time.Time      `json:"until"`
	Events     []RoutineEvent `json:"events"`
}

type RoutineEvent struct {
	ID               string         `json:"id"`
	Revision         string         `json:"revision,omitempty"`
	Title            string         `json:"title"`
	Location         string         `json:"location,omitempty"`
	Start            map[string]any `json:"start"`
	End              map[string]any `json:"end"`
	RecurringEventID string         `json:"recurring_event_id,omitempty"`
	OriginalStart    *apiTime       `json:"original_start,omitempty"`
	HasConference    bool           `json:"has_conference,omitempty"`
}

// ReadRoutineCalendar supplies only the fields a local routine needs to
// classify trips and identify an occurrence after it moves.
func (f *Fetcher) ReadRoutineCalendar(ctx context.Context, source RoutineCalendar, from, until time.Time) (RoutineEvents, error) {
	if !source.Valid() {
		return RoutineEvents{}, errors.New("定期タスクには共有GoogleカレンダーのIDを指定してください")
	}
	cred, ok := f.Store.Get(source.Account)
	if !ok {
		return RoutineEvents{}, errors.New("定期タスク用に指定したカレンダーを読むGoogleアカウントが連携されていません")
	}
	events, _, _, err := f.Client.listEvents(ctx, cred, source.Account, source.ID, from, until)
	if err != nil {
		// The service error can contain account information or a calendar ID.
		return RoutineEvents{}, errors.New("定期タスク用に指定したGoogleカレンダーの全ページを確認できませんでした。接続と読み取り権限を確かめてください")
	}
	out := RoutineEvents{CalendarID: source.ID, FetchedAt: time.Now(), From: from, Until: until, Events: []RoutineEvent{}}
	for _, event := range events {
		if event.Status == "cancelled" || event.Visibility == "private" || event.Visibility == "confidential" || event.EventType == "workingLocation" {
			continue
		}
		start, end, _, valid := times(event, from.Location())
		if !valid || event.ID == "" {
			return RoutineEvents{}, errors.New("定期タスク用のカレンダーで、予定のIDか日時を確認できませんでした")
		}
		e := RoutineEvent{ID: event.ID, Revision: event.ETag, Title: event.Summary, Location: event.Location, Start: start, End: end,
			RecurringEventID: event.RecurringEventID, HasConference: conference(event)}
		if event.OriginalStart.Date != "" || event.OriginalStart.DateTime != "" {
			e.OriginalStart = &event.OriginalStart
		}
		out.Events = append(out.Events, e)
	}
	return out, nil
}
