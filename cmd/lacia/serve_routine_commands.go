package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/imos/lacia-system/internal/effect/program"
	"github.com/imos/lacia-system/internal/gcal"
	"github.com/imos/lacia-system/internal/schedule"
	"github.com/imos/lacia-system/internal/task"
)

type routineCommand struct {
	Path             string                `json:"path"`
	Reply            string                `json:"reply,omitempty"`
	Calendar         *gcal.RoutineCalendar `json:"calendar,omitempty"`
	DeliveryReceipts bool                  `json:"delivery_receipts,omitempty"`
}

type routineCommands map[string]routineCommand

func parseRoutineCommands(value string) (routineCommands, error) {
	if value == "" {
		return nil, nil
	}
	var commands routineCommands
	d := json.NewDecoder(strings.NewReader(value))
	d.DisallowUnknownFields()
	if !json.Valid([]byte(value)) || d.Decode(&commands) != nil || commands == nil {
		return nil, errors.New("routine-commandsには、定期タスクのIDごとのpathとreplyをJSONで指定してください")
	}
	for id, command := range commands {
		if !task.ValidRoutineID(id) || task.SystemRoutineID(id) || !filepath.IsAbs(command.Path) {
			return nil, errors.New("routine-commandsには、定期タスクのIDと実行ファイルの絶対パスを指定してください")
		}
		if command.Reply != "" && !strings.HasPrefix(command.Reply, "discord:") {
			return nil, errors.New("routine-commandsのreplyにはdiscord:<チャンネルのID>を指定してください")
		}
		if command.DeliveryReceipts && command.Calendar == nil {
			return nil, errors.New("定期タスクのdelivery_receiptsには、共有カレンダーの指定が必要です")
		}
		if command.Calendar != nil && !command.Calendar.Valid() {
			return nil, errors.New("routine-commandsのcalendarには、予定を読むアカウントと共有カレンダーのIDを指定してください")
		}
	}
	return commands, nil
}

func (commands routineCommands) binding(job schedule.Job) (routineCommand, error) {
	command, ok := commands[job.ID]
	if !ok {
		return command, errors.New("この定期タスクの実行ファイルを端末のroutine-commandsに登録してください")
	}
	if command.Reply != job.ReplyTo {
		return command, errors.New("この定期タスクのreplyを端末のroutine-commandsに指定した送り先とそろえてください")
	}
	return command, nil
}

func (commands routineCommands) check(job schedule.Job) error {
	if job.Builtin && builtinRuns[job.ID] == nil {
		return errors.New("この定期タスクには、本体に入っている処理がありません。executionを省くか、conversationにしてください")
	}
	if job.Command {
		_, err := commands.binding(job)
		return err
	}
	if _, registered := commands[job.ID]; registered {
		return errors.New("端末で実行ファイルを登録した定期タスクには、execution: commandを指定してください")
	}
	return nil
}

func (sc *serveSchedules) checkJobs(jobs []schedule.Job) []schedule.Job {
	for i, job := range jobs {
		if job.Enabled && job.Err == "" {
			if err := sc.commands.check(job); err != nil {
				jobs[i].Err, jobs[i].Enabled = err.Error(), false
			}
		}
	}
	return sc.routing.Check(jobs)
}

func (commands routineCommands) run(ctx context.Context, execution schedule.Execution, loc *time.Location, fetcher routineCalendarReader, records string) (string, error) {
	binding, err := commands.binding(execution.Job)
	if err != nil {
		return "", err
	}
	slot := execution.Job.Slot.In(loc)
	expiry := slot.Add(execution.Job.Every)
	now := time.Now()
	// A busy worker may only get to the check after the next interval.
	if !now.Before(expiry) {
		return "報告はありません。", nil
	}
	phase := ""
	if binding.DeliveryReceipts {
		phase = "check"
	}
	return binding.execute(ctx, execution, loc, fetcher, records, phase, "", expiry)
}

func (binding routineCommand) execute(ctx context.Context, execution schedule.Execution, loc *time.Location, fetcher routineCalendarReader, records, phase, delivery string, deadline time.Time) (string, error) {
	if limit := time.Now().Add(time.Minute); deadline.IsZero() || limit.Before(deadline) {
		deadline = limit
	}
	ctx, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	path, err := routineCommandPath(binding.Path, records)
	if err != nil {
		return "", err
	}
	input, err := commandInput(ctx, fetcher, binding.Calendar, execution.ID, execution.Job.Slot.In(loc), loc, phase, delivery)
	if err != nil {
		return "", err
	}
	cmd := program.Routine(path).Command(ctx)
	cmd.Env = []string{"PATH=/usr/local/bin:/usr/bin:/bin"}
	cmd.Dir = filepath.Dir(path)
	cmd.Stdin = bytes.NewReader(append(input, '\n'))
	var output routineCommandOutput
	cmd.Stdout = &output
	cmd.WaitDelay = 2 * time.Second
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("定期タスクの実行ファイルが正常に終わりませんでした。%w", err)
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	reply := strings.TrimSpace(output.buffer.String())
	if reply == "" {
		return "報告はありません。", nil
	}
	return reply, nil
}

func routineCommandPath(path, records string) (string, error) {
	target, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", fmt.Errorf("定期タスクの実行ファイルを開けませんでした。%w", err)
	}
	root, err := filepath.EvalSymlinks(records)
	if err != nil {
		return "", fmt.Errorf("記録の置き場所を確かめられませんでした。%w", err)
	}
	if rel, err := filepath.Rel(root, target); err == nil && filepath.IsLocal(rel) {
		return "", errors.New("定期タスクの実行ファイルは記録の外に置いてください")
	}
	return target, nil
}

type routineCalendarReader interface {
	ReadRoutineCalendar(context.Context, gcal.RoutineCalendar, time.Time, time.Time) (gcal.RoutineEvents, error)
}

func (s *serveRun) routineCalendarReader() routineCalendarReader {
	if s.fetcher == nil {
		return nil
	}
	return s.fetcher
}

func commandInput(ctx context.Context, fetcher routineCalendarReader, source *gcal.RoutineCalendar, id string, slot time.Time, loc *time.Location, phase, delivery string) ([]byte, error) {
	input := struct {
		ID        string              `json:"run_id"`
		Slot      time.Time           `json:"scheduled_at"`
		Timezone  string              `json:"timezone"`
		Calendar  *gcal.RoutineEvents `json:"calendar,omitempty"`
		Phase     string              `json:"phase,omitempty"`
		RequestID string              `json:"request_id,omitempty"`
		Delivery  string              `json:"delivery,omitempty"`
	}{ID: id, Slot: slot, Timezone: loc.String(), Phase: phase, Delivery: delivery}
	if phase == "prepare" || phase == "receipt" {
		input.RequestID = id
	}
	if source != nil && phase != "receipt" {
		if fetcher == nil {
			return nil, errors.New("定期タスク用に、サーバーのGoogleカレンダーとの直接連携を設定してください")
		}
		now := time.Now().In(loc)
		today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
		until := today.AddDate(0, 0, 1)
		if next := now.Add(6 * time.Hour); next.After(until) {
			until = next
		}
		calendar, err := fetcher.ReadRoutineCalendar(ctx, *source, today, until)
		if err != nil {
			return nil, err
		}
		if phase == "" {
			for i := range calendar.Events {
				calendar.Events[i].Revision = ""
			}
		}
		input.Calendar = &calendar
	}
	return json.Marshal(input)
}

type routineCommandOutput struct{ buffer bytes.Buffer }

func (b *routineCommandOutput) Write(p []byte) (int, error) {
	if b.buffer.Len()+len(p) > 8<<10 {
		return 0, errors.New("定期タスクの結果が8 KiBを超えました")
	}
	return b.buffer.Write(p)
}
