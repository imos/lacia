package main

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"time"

	"github.com/imos/lacia-system/internal/request"
	"github.com/imos/lacia-system/internal/schedule"
)

func (s *serveRun) commandDiscordDelivery(commands routineCommands, dispatch *schedule.Dispatch) commandDiscordDelivery {
	return func(ctx context.Context, sender discordSender, r request.Request) bool {
		if r.ParentID != "" || r.DeliveryBefore.IsZero() {
			return false
		}
		execution, ok := dispatch.Get(r.ID)
		if !ok || execution.Device != schedule.LocalDevice || !execution.Job.Command {
			return false
		}
		binding, configured := commands[execution.Job.ID]
		if !configured || !binding.DeliveryReceipts {
			return false
		}
		if binding.Reply != r.ReplyTo || binding.Reply != execution.Job.ReplyTo {
			return false
		}
		deliverRoutineCommand(ctx, sender, s.queue, r, s.routineCalendarReader(), s.dir, execution, binding, dispatch.Active)
		return true
	}
}

func deliverRoutineCommand(ctx context.Context, sender discordSender, queue *request.Queue, r request.Request, fetcher routineCalendarReader, records string, execution schedule.Execution, binding routineCommand, active func(schedule.Job) bool) {
	if r.Posted() == "" {
		queue.SetDelivery(r.ID, "silent")
		return
	}
	claimed, err := queue.ClaimReceiptDelivery(r.ID)
	if err != nil {
		slog.Error("routine delivery claim", "detail", "定期タスクの投稿を始めるための記録を保存できませんでした。", "request", r.ID, "error", err)
		return
	}
	if !claimed {
		return
	}
	finish := func(delivery string) {
		if err := queue.SetReceiptDelivery(r.ID, delivery); err != nil {
			slog.Error("routine delivery outcome", "detail", "定期タスクの送信結果を保存できませんでした。投稿は送り直されません。", "request", r.ID, "error", err)
		}
	}
	ctx, cancel := context.WithDeadline(ctx, r.DeliveryBefore)
	defer cancel()
	if ctx.Err() != nil || !active(execution.Job) {
		finish("failed")
		return
	}
	reply, err := binding.execute(ctx, execution, queue.Location, fetcher, records, "prepare", "", r.DeliveryBefore)
	if err != nil {
		slog.Error("routine delivery prepare", "detail", "定期タスクの投稿前の確認を終えられませんでした。", "request", r.ID, "error", err)
		finish("failed")
		return
	}
	r.Reply = reply
	text := r.Posted()
	if text == "" {
		finish("silent")
		return
	}
	if ctx.Err() != nil || !active(execution.Job) {
		finish("failed")
		return
	}
	channel := strings.TrimPrefix(r.ReplyTo, "discord:")
	if err := sender.Send(ctx, channel, r.ID, text); err != nil {
		slog.Error("routine delivery", "detail", "定期タスクの本文がDiscordに届いたか確かめられませんでした。", "request", r.ID, "error", err)
		finish("unknown")
		return
	}
	finish("sent")
}

func (sc *serveSchedules) recordCommandReceipt(ctx context.Context, execution schedule.Execution, r request.Request) {
	if err := recordRoutineCommandReceipt(ctx, sc.queue, sc.commands, sc.dir, execution, r); err != nil {
		slog.Error("routine command receipt", "detail", "定期タスクの送信結果を実行ファイルへ渡せませんでした。", "request", r.ID, "error", err)
	}
}

func recordRoutineCommandReceipt(ctx context.Context, queue *request.Queue, commands routineCommands, records string, execution schedule.Execution, r request.Request) error {
	if !r.PendingDeliveryReceipt {
		return nil
	}
	switch r.Delivery {
	case "sent", "failed", "unknown":
	default:
		return nil
	}
	binding, err := commands.binding(execution.Job)
	if err != nil {
		return err
	}
	if !execution.Job.Command || execution.Device != schedule.LocalDevice || !binding.DeliveryReceipts || binding.Reply != r.ReplyTo || execution.ID != r.ID {
		return errors.New("定期タスクの送信結果の渡し先を確かめられませんでした")
	}
	// A receipt expires separately from the POST. A temporary failure must
	// preserve the outcome so the scheduler can retry the handoff.
	_, err = binding.execute(ctx, execution, queue.Location, nil, records, "receipt", r.Delivery, time.Now().Add(5*time.Second))
	if err != nil {
		return err
	}
	return queue.AcknowledgeDeliveryReceipt(r.ID)
}
