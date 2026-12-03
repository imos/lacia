package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/imos/lacia-system/internal/gcal"
	"github.com/imos/lacia-system/internal/request"
	"github.com/imos/lacia-system/internal/schedule"
	"github.com/imos/lacia-system/internal/task"
	"github.com/imos/lacia-system/internal/testrecords"
	"github.com/imos/lacia-system/internal/web"
)

func TestRoutineCommandOnlyRunsWhenTheMachineBindsItsIDAndDestination(t *testing.T) {
	routing, err := schedule.LoadRouting("", "", "fixture", "codex", "codex")
	if err != nil {
		t.Fatal(err)
	}
	sc := &serveSchedules{serveRun: &serveRun{routing: routing}}
	command := schedule.Job{ID: "S1003", Enabled: true, Command: true}
	ordinary := schedule.Job{ID: "S1002", Enabled: true}
	got := sc.checkJobs([]schedule.Job{command, ordinary})
	if got[0].Enabled || !got[1].Enabled {
		t.Fatalf("unexpected enablement: %+v", got)
	}
	// An absolute path on this OS: C:\ on Windows.
	check := strconv.Quote(filepath.Join(t.TempDir(), "check"))
	sc.commands, err = parseRoutineCommands(`{"S1003":{"path":` + check + `}}`)
	if err != nil {
		t.Fatal(err)
	}
	got = sc.checkJobs([]schedule.Job{command})
	if !got[0].Enabled {
		t.Fatalf("configured routine unavailable: %+v", got[0])
	}
	command.ReplyTo = "discord:123"
	got = sc.checkJobs([]schedule.Job{command, {ID: command.ID, Enabled: true, ReplyTo: command.ReplyTo}})
	if got[0].Enabled || got[1].Enabled {
		t.Fatalf("unconfigured delivery enabled: %+v", got)
	}
	for _, raw := range []string{
		`{"S1003":{"path":"./check"}}`,
		`{"S1003":{"path":` + check + `,"arguments":["untrusted"]}}`,
		`{"S1003":{"path":` + check + `,"calendar":{"id":"primary","account":"reader@example.invalid"}}}`,
		`{"S1003":{"path":` + check + `,"calendar":{"id":"reader@example.invalid","account":"reader@example.invalid"}}}`,
		`{"S1003":{"path":` + check + `,"calendar":{"id":"other@example.invalid","account":"reader@example.invalid"}}}`,
		`{"S1003":{"path":` + check + `,"reply":"chat"}}`,
		`{"S1003":{"path":` + check + `,"delivery_receipts":true}}`,
	} {
		if _, err := parseRoutineCommands(raw); err == nil {
			t.Errorf("accepted unsafe configuration: %s", raw)
		}
	}
}

func TestRoutineCommandReceivesOnlyStructuredInput(t *testing.T) {
	records := t.TempDir()
	base := filepath.Join(t.TempDir(), "check")
	var path string
	write := func(script string) {
		t.Helper()
		path = fakeScript(t, base, "#!/bin/sh\n"+script+"\n")
	}
	t.Setenv("LACIA_FIXTURE_PRIVATE_ENV", "secret fixture")
	write(`test -z "${LACIA_FIXTURE_PRIVATE_ENV:-}" && test "$#" = 0 && /bin/cat`)
	execution := schedule.Execution{ID: "sched-S1003-fixture", Job: schedule.Job{ID: "S1003", Every: 10 * time.Minute, Slot: time.Now()}}
	bindings := routineCommands{"S1003": {Path: path}}
	reply, err := bindings.run(context.Background(), execution, task.JST, nil, records)
	if err != nil {
		t.Fatal(err)
	}
	var input struct {
		ID       string    `json:"run_id"`
		Slot     time.Time `json:"scheduled_at"`
		Timezone string    `json:"timezone"`
	}
	if err := json.Unmarshal([]byte(reply), &input); err != nil || input.ID != execution.ID || !input.Slot.Equal(execution.Job.Slot) || input.Timezone != task.JST.String() {
		t.Fatalf("unexpected command input: %s, %v", reply, err)
	}
	bindings["S1003"] = routineCommand{Path: path, Calendar: &gcal.RoutineCalendar{Account: "reader@example.invalid", ID: "fixture@group.calendar.google.com"}}
	if reply, err := bindings.run(context.Background(), execution, task.JST, nil, records); err == nil || reply != "" {
		t.Fatalf("ran without a verified calendar: %q, %v", reply, err)
	}
	bindings["S1003"] = routineCommand{Path: path}
	write("printf '古い予定の出力です。'; exit 1")
	if reply, err := bindings.run(context.Background(), execution, task.JST, nil, records); err == nil || reply != "" {
		t.Fatalf("accepted a failed check: %q, %v", reply, err)
	}
	write("exit 0")
	if reply, err := bindings.run(context.Background(), execution, task.JST, nil, records); err != nil || (request.Request{Kind: request.System, Status: request.Done, Reply: reply}).Posted() != "" {
		t.Fatalf("posted a silent check: %q, %v", reply, err)
	}
	write("printf '交通の候補です。'")
	execution.Job.Slot = time.Now().Add(-10 * time.Minute)
	if reply, err := bindings.run(context.Background(), execution, task.JST, nil, records); err != nil || (request.Request{Kind: request.System, Status: request.Done, Reply: reply}).Posted() != "" {
		t.Fatalf("posted an expired check: %q, %v", reply, err)
	}
	execution.Job.Slot = time.Now()
	write("printf '" + strings.Repeat("x", 8193) + "'")
	if reply, err := bindings.run(context.Background(), execution, task.JST, nil, records); err == nil || reply != "" {
		t.Fatalf("accepted oversized stdout: %d bytes, %v", len(reply), err)
	}
}

func TestRoutineCommandCannotRunAFileFromRecords(t *testing.T) {
	records := t.TempDir()
	script := filepath.Join(records, "untrusted")
	script = fakeScript(t, script, "#!/bin/sh\nexit 0\n")
	link := filepath.Join(t.TempDir(), "check")
	if err := os.Symlink(script, link); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{script, link} {
		if _, err := routineCommandPath(name, records); err == nil {
			t.Fatalf("accepted code inside the records: %s", name)
		}
	}
}

func TestRoutineCommandTicksEveryTenMinutesOncePerSlot(t *testing.T) {
	const id = "S1003"
	root := routineRecords(t, id)
	path := filepath.Join(root, "areas", "work", "routines", id, "routine.md")
	definition := "---\nid: S1003\ntitle: 架空の確認\nexecution: command\nevery: 10m\nconversation: side\noutput: none\n---\n予定を確認します。"
	if err := os.WriteFile(path, []byte(definition), 0o600); err != nil {
		t.Fatal(err)
	}
	routing, err := schedule.LoadRouting("", "", "home", "", "codex")
	if err != nil {
		t.Fatal(err)
	}
	sc := &serveSchedules{serveRun: &serveRun{routing: routing}}
	runner := schedule.Runner{Root: root, Location: task.JST, State: stateFile(t, filepath.Join(root, "runtime.json")), Check: sc.checkJobs}
	var got []string
	runner.Submit = func(id string, job schedule.Job) error {
		got = append(got, job.Slot.Format("15:04"))
		return nil
	}
	noon := time.Date(2026, 11, 30, 12, 0, 0, 0, task.JST)
	if err := runner.Tick(noon); err != nil || len(got) != 0 {
		t.Fatalf("an unregistered command was scheduled: %v, %v", got, err)
	}
	sc.commands = routineCommands{id: {Path: "/opt/lacia/check"}}
	for _, min := range []int{0, 4, 10, 11, 20} {
		var group sync.WaitGroup
		for range 2 {
			group.Go(func() {
				if err := runner.Tick(noon.Add(time.Duration(min) * time.Minute)); err != nil {
					t.Error(err)
				}
			})
		}
		group.Wait()
	}
	if strings.Join(got, ",") != "12:00,12:10,12:20" {
		t.Fatalf("unexpected schedule slots: %v", got)
	}
}

func TestRoutineCommandBindingIsRecheckedBeforeAQueuedRunStarts(t *testing.T) {
	const id = "S1003"
	root := routineRecords(t, id)
	routing, err := schedule.LoadRouting("", "", "home", "", "codex")
	if err != nil {
		t.Fatal(err)
	}
	store, err := task.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	testrecords.CloseLater(t, store)
	state := testDir(t, filepath.Join(root, "test-state"))
	s := serveRun{dir: root, routing: routing, store: store, state: state, restart: &idleRestart{}, server: &web.Server{}}
	dispatch, err := s.openDispatch(routineCommands{id: {Path: "/opt/lacia/check"}})
	if err != nil {
		t.Fatal(err)
	}
	ordinary := schedule.Job{ID: id, Name: id, Enabled: true, ReplyTo: "discord:123"}
	now := time.Now()
	if err := dispatch.Enqueue("sched-S1003-fixture", ordinary, "queued as a conversation", now); err != nil {
		t.Fatal(err)
	}
	if skipped, err := dispatch.SkipLocalIfStopped("sched-S1003-fixture", now); err != nil || !skipped {
		t.Fatalf("queued conversation could evade the binding: %v, %v", skipped, err)
	}
}
