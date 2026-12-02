package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/imos/lacia-system/internal/gcal"
	"github.com/imos/lacia-system/internal/request"
	"github.com/imos/lacia-system/internal/schedule"
)

type routineCalendarSequence struct {
	events [][]gcal.RoutineEvent
	reads  int
}

func (s *routineCalendarSequence) ReadRoutineCalendar(_ context.Context, calendar gcal.RoutineCalendar, from, until time.Time) (gcal.RoutineEvents, error) {
	index := s.reads
	s.reads++
	if index >= len(s.events) || s.events[index] == nil {
		return gcal.RoutineEvents{}, errors.New("fixture: calendar read failed")
	}
	return gcal.RoutineEvents{CalendarID: calendar.ID, From: from, Until: until, Events: s.events[index]}, nil
}

func TestRoutineCommandDeliveryUsesFreshCalendarAndSettlesOneReceipt(t *testing.T) {
	for _, tt := range []struct {
		name         string
		fresh        []gcal.RoutineEvent
		wantDelivery string
		wantSend     bool
		wantReceipt  bool
		restart      bool
		retryReceipt bool
	}{
		{name: "success", fresh: []gcal.RoutineEvent{{ID: "event", Revision: "v1"}}, wantDelivery: "sent", wantSend: true, wantReceipt: true, restart: true, retryReceipt: true},
		{name: "cancelled", fresh: []gcal.RoutineEvent{}, wantDelivery: "silent"},
		{name: "changed", fresh: []gcal.RoutineEvent{{ID: "event", Revision: "v2"}}, wantDelivery: "silent"},
		{name: "calendar unavailable", wantDelivery: "failed", wantReceipt: true},
		{name: "transport outcome unknown", fresh: []gcal.RoutineEvent{{ID: "event", Revision: "v1"}}, wantDelivery: "unknown", wantSend: true, wantReceipt: true, restart: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			state := testDir(t, t.TempDir())
			q, err := request.Open(state)
			if err != nil {
				t.Fatal(err)
			}
			q.Location = time.UTC
			dir := t.TempDir()
			path := filepath.Join(dir, "fixture")
			const script = `#!/bin/sh
IFS= read -r input
case "$input" in
  *'"phase":"check"'*)
    case "$input" in *'"revision":"v1"'*) printf 'candidate signal';; esac
    ;;
  *'"phase":"prepare"'*)
    case "$input" in
      *'"revision":"v1"'*'"request_id":"sched-S1003-fixture"'*) printf 'prepared notice';;
    esac
    ;;
  *'"phase":"receipt"'*)
    test ! -f defer-receipt || exit 1
    case "$input" in *'"calendar":'*) exit 1;; esac
    printf '%s\n' "$input" >> receipts
    ;;
  *) exit 1;;
esac
`
			if err := os.WriteFile(path, []byte(script), 0o700); err != nil {
				t.Fatal(err)
			}
			binding := routineCommand{Path: path, Reply: "discord:123", DeliveryReceipts: true, Calendar: &gcal.RoutineCalendar{Account: "reader@example.invalid", ID: "fixture@group.calendar.google.com"}}
			commands := routineCommands{"S1003": binding}
			job := schedule.Job{ID: "S1003", Command: true, Slot: time.Now(), Every: 10 * time.Minute, ReplyTo: binding.Reply}
			e := schedule.Execution{ID: "sched-S1003-fixture", Device: schedule.LocalDevice, Job: job}
			calendar := &routineCalendarSequence{events: [][]gcal.RoutineEvent{{{ID: "event", Revision: "v1"}}, tt.fresh}}
			records := t.TempDir()
			reply, err := commands.run(ctx, e, q.Location, calendar, records)
			if err != nil || reply != "candidate signal" {
				t.Fatalf("check = %q, %v", reply, err)
			}
			r := scheduledRequest(e.ID, job, "", "fixture")
			r.Status, r.Reply, r.Finished = request.Done, reply, time.Now()
			if err := q.RecordExternal(r); err != nil {
				t.Fatal(err)
			}
			var sent []string
			send := discordSendFunc(func(_ context.Context, channel, key, body string) error {
				if channel != "123" || key != e.ID {
					t.Errorf("unexpected destination: %q, key %q", channel, key)
				}
				sent = append(sent, body)
				if tt.wantDelivery == "unknown" {
					return context.DeadlineExceeded
				}
				return nil
			})
			active := func(schedule.Job) bool { return true }
			for range 2 {
				deliverRoutineCommand(ctx, send, q, r, calendar, records, e, binding, active)
			}
			var want []string
			if tt.wantSend {
				want = []string{"prepared notice"}
			}
			if !reflect.DeepEqual(sent, want) || calendar.reads != 2 {
				t.Fatalf("posts = %v, want %v; calendar reads = %d", sent, want, calendar.reads)
			}
			if tt.restart {
				q, err = request.Open(state)
				if err != nil {
					t.Fatal(err)
				}
				q.Location = time.UTC
				if len(q.Undelivered(time.Now().Add(-time.Hour))) != 0 {
					t.Fatal("finished send became eligible for another POST")
				}
			}
			done, _ := q.Get(r.ID)
			if done.Delivery != tt.wantDelivery || done.PendingDeliveryReceipt != tt.wantReceipt {
				t.Fatalf("delivery = %q, pending = %v", done.Delivery, done.PendingDeliveryReceipt)
			}
			if tt.retryReceipt {
				gate := filepath.Join(dir, "defer-receipt")
				if err := os.WriteFile(gate, nil, 0o600); err != nil {
					t.Fatal(err)
				}
				if err := recordRoutineCommandReceipt(ctx, q, commands, records, e, done); err == nil {
					t.Fatal("temporarily failed receipt was accepted")
				}
				pending, _ := q.Get(r.ID)
				if !pending.PendingDeliveryReceipt {
					t.Fatal("receipt was lost after temporary failure")
				}
				if err := os.Remove(gate); err != nil {
					t.Fatal(err)
				}
			}
			for range 2 {
				done, _ = q.Get(r.ID)
				if err := recordRoutineCommandReceipt(ctx, q, commands, records, e, done); err != nil {
					t.Fatal(err)
				}
			}
			deliverRoutineCommand(ctx, send, q, r, calendar, records, e, binding, active)
			if !reflect.DeepEqual(sent, want) || calendar.reads != 2 {
				t.Fatalf("repeated delivery changed posts or calendar reads: %v, %d", sent, calendar.reads)
			}
			done, _ = q.Get(r.ID)
			if done.PendingDeliveryReceipt {
				t.Fatal("receipt is still pending")
			}
			data, err := os.ReadFile(filepath.Join(dir, "receipts"))
			if !tt.wantReceipt {
				if !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("receipt for suppressed post: %s, %v", data, err)
				}
				return
			}
			if err != nil || strings.Count(string(data), "\n") != 1 || !strings.Contains(string(data), `"delivery":"`+tt.wantDelivery+`"`) || !strings.Contains(string(data), `"request_id":"`+e.ID+`"`) {
				t.Fatalf("unexpected receipt: %s, %v", data, err)
			}
		})
	}
}

func TestInterruptedRoutineDeliveryIsNeverRetried(t *testing.T) {
	state := testDir(t, t.TempDir())
	q, err := request.Open(state)
	if err != nil {
		t.Fatal(err)
	}
	r := request.Request{ID: "sched-S1003-fixture", Kind: request.System, ReplyTo: "discord:123", Status: request.Done, Finished: time.Now()}
	if err := q.RecordExternal(r); err != nil {
		t.Fatal(err)
	}
	ok, err := q.ClaimReceiptDelivery(r.ID)
	if err != nil || !ok {
		t.Fatalf("claim = %v, %v", ok, err)
	}
	q, err = request.Open(state)
	if err != nil {
		t.Fatal(err)
	}
	saved, _ := q.Get(r.ID)
	if saved.Delivery != "unknown" || !saved.PendingDeliveryReceipt {
		t.Fatalf("interrupted send = %+v", saved)
	}
	if pending := q.Undelivered(time.Now().Add(-time.Hour)); len(pending) != 0 {
		t.Fatalf("interrupted send recycled: %+v", pending)
	}
}

func TestReceiptRequiredCommandCannotFallBackToOrdinaryPosting(t *testing.T) {
	ctx := context.Background()
	state := testDir(t, t.TempDir())
	q, err := request.Open(state)
	if err != nil {
		t.Fatal(err)
	}
	r := request.Request{ID: "sched-S1003-fixture", Kind: request.System, Source: "予約「例」", ReplyTo: "discord:123", Status: request.Done, Reply: "candidate signal", Finished: time.Now(), DeliveryBefore: time.Now().Add(time.Minute)}
	if err := q.RecordExternal(r); err != nil {
		t.Fatal(err)
	}
	if err := q.RequireDeliveryReceipt(r.ID); err != nil {
		t.Fatal(err)
	}
	q, err = request.Open(state)
	if err != nil {
		t.Fatal(err)
	}
	saved, _ := q.Get(r.ID)
	bot := &recordingScheduledDiscord{}
	changed := func(context.Context, discordSender, request.Request) bool { return false }
	deliverDiscordResult(ctx, bot, q, saved, changed)
	saved, _ = q.Get(r.ID)
	if saved.Delivery != "missing_route" || len(bot.scheduled)+len(bot.ordinary) != 0 {
		t.Fatalf("candidate escaped after configuration changed: %q; scheduled %v, ordinary %v", saved.Delivery, bot.scheduled, bot.ordinary)
	}
}

func TestRoutineReceiptCannotPublishUndurableOutcome(t *testing.T) {
	state := testDir(t, t.TempDir())
	q, err := request.Open(state)
	if err != nil {
		t.Fatal(err)
	}
	r := request.Request{ID: "sched-S1003-fixture", Kind: request.System, ReplyTo: "discord:123", Status: request.Done, Finished: time.Now()}
	if err := q.RecordExternal(r); err != nil {
		t.Fatal(err)
	}
	ok, err := q.ClaimReceiptDelivery(r.ID)
	if err != nil || !ok {
		t.Fatalf("claim = %v, %v", ok, err)
	}
	saved, _ := q.Get(r.ID)
	path := filepath.Join(state.Path(), saved.Created.UTC().Format("2006-01"), r.ID+".json")
	if err := os.Rename(path, path+".original"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := q.SetReceiptDelivery(r.ID, "sent"); err == nil {
		t.Fatal("undurable outcome was accepted")
	}
	saved, _ = q.Get(r.ID)
	if saved.Delivery != "sending" || !saved.PendingDeliveryReceipt {
		t.Fatalf("receipt can observe an undurable result: %+v", saved)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(path+".original", path); err != nil {
		t.Fatal(err)
	}
	q, err = request.Open(state)
	if err != nil {
		t.Fatal(err)
	}
	saved, _ = q.Get(r.ID)
	if saved.Delivery != "unknown" || !saved.PendingDeliveryReceipt {
		t.Fatalf("restart did not recover an unknown result: %+v", saved)
	}
}
