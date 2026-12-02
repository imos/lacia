package main

import (
	"fmt"
	"log/slog"
	"os"
	"time"

	"github.com/imos/lacia-system/internal/request"
	"github.com/imos/lacia-system/internal/schedule"
	"github.com/imos/lacia-system/internal/self"
	"github.com/imos/lacia-system/internal/task"
)

func nightDefinition(c *serveConfig, loc *time.Location) (schedule.Definition, error) {
	opts := schedule.NightOptions{At: *c.str("self-at"), OffReason: nightUnavailable(c)}
	for _, name := range []string{"self", "self-agent", "self-model", "self-claude", "self-tidy-prompt"} {
		if value := *c.str(name); value != "" {
			opts.Fields = append(opts.Fields, schedule.Field{Key: name, Value: value, From: "設定"})
		}
	}
	for _, name := range []string{"self-exchanges", "self-tidy", "self-improve"} {
		opts.Fields = append(opts.Fields, schedule.Field{Key: name, Value: fmt.Sprint(*c.on(name)), From: "設定"})
	}
	if file := *c.str("self-tidy-prompt"); file != "" && *c.str("self") != off && opts.OffReason == "" {
		text, err := os.ReadFile(file)
		if err != nil {
			return schedule.Definition{}, fmt.Errorf("--self-tidy-promptの文書を読めませんでした: %w", err)
		}
		template := string(text)
		opts.TidyTemplate = &template
	}
	return schedule.NightDefinition(c.root, loc, opts), nil
}

func (s *serveRun) recordNight(at time.Time, night self.Night, err error) {
	run := schedule.Run{
		At: at, Started: night.At, Finished: time.Now(),
		ID:      "night-" + at.Format(time.DateOnly),
		Outcome: schedule.RunDone, Summary: "「わたしのこと」の書き直しを採用しました。",
	}
	switch {
	case err != nil:
		run.Outcome, run.Summary = schedule.RunFailed, "夜の処理の結果を保存できませんでした。「レイシアのこと」のページまたはサーバーのログで理由を確かめられます。"
	case night.Failure != "":
		run.Outcome, run.Summary = schedule.RunFailed, night.Failure
	case night.Skipped:
		run.Outcome, run.Summary = schedule.RunNothing, "書き直す材料がなかったので見送りました。"
	}
	if night.TidyFailed {
		if run.Outcome != schedule.RunFailed {
			run.Outcome = schedule.RunPartial
		}
		run.Summary = "夜の整理を終えられませんでした。" + run.Summary
	}
	if night.Sharing != "" {
		if run.Outcome != schedule.RunFailed {
			run.Outcome = schedule.RunPartial
		}
		run.Summary += "共有する節を相手のプロファイルとやり取りできませんでした。"
	}
	if run.HasProblem() {
		run.FailureKind = "nightly"
	}
	if err := s.server.Runs.RecordNight(run, s.store.KeepsTasks()); err != nil {
		slog.Error("self routine history", "detail", "S0001の実行を記録できませんでした。", "error", err)
		return
	}
	if run.HasProblem() && !s.store.KeepsTasks() {
		if err := s.tellConsecutiveNightFailures(run); err != nil {
			slog.Error("self routine notice", "detail", "夜の処理の失敗を窓口に知らせられませんでした。", "error", err)
		}
	}
}

func nightFailedOn(root string, day time.Time) bool {
	for _, before := range schedule.ReadRuns(root, task.NightRoutineID, day.Format("2006-01")) {
		if before.At.In(day.Location()).Format(time.DateOnly) == day.Format(time.DateOnly) {
			return before.HasProblem()
		}
	}
	return false
}

func (s *serveRun) tellConsecutiveNightFailures(run schedule.Run) error {
	day := run.At.In(s.store.Location())
	if !nightFailedOn(s.dir, day.AddDate(0, 0, -1)) || nightFailedOn(s.dir, day.AddDate(0, 0, -2)) {
		return nil
	}
	text := "夜の処理（S0001）が2晩続けて終わりませんでした。" + run.Summary + "「レイシアのこと」のページで夜ごとの理由を確かめ、必要な対応を持ち主に伝えてください。"
	r := request.Request{ID: "night-failed-" + day.Format(time.DateOnly), Kind: request.System, Source: "夜の処理", Text: text}
	if s.peerURL != "" {
		r.Text += "相手のプロファイルへは、`lacia handoff`で、失敗した段階と対応だけを引き継いでください。やり取りや個人の情報は含めません。"
	} else if !s.server.DoorOnly {
		r.ReplyTo = request.Chat
	}
	_, _, err := s.queue.Add(r)
	return err
}
