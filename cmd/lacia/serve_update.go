package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/imos/lacia-system/internal/routine"
	"github.com/imos/lacia-system/internal/schedule"
	"github.com/imos/lacia-system/internal/update"
)

// builtinRuns are the routines whose work the server does itself, without a
// conversation (execution: builtin).
var builtinRuns = map[string]func(*serveSchedules, context.Context, schedule.Execution) (routine.Result, error){
	update.RoutineID: (*serveSchedules).checkUpdate,
}

// runBuiltin does the work of one occurrence and saves its result as a
// conversation would with lacia run report.
func (sc *serveSchedules) runBuiltin(ctx context.Context, e schedule.Execution) (string, string, error) {
	run := builtinRuns[e.Job.ID]
	if run == nil {
		return "", "", errors.New("この定期タスクには、本体に入っている処理がありません")
	}
	result, err := run(sc, ctx, e)
	if err != nil {
		return "", "", err
	}
	return "報告はありません。", "", sc.dispatch.Report(e.Job.ID, e.ID, result)
}

// updateFailures is how many checks in a row may fail before the owner
// hears of it: a laptop is often offline at the hour of one check.
const updateFailures = 3

const updateCheckFile = "update-check.json"

type updateCheckState struct {
	Failures int       `json:"failures,omitempty"`
	Since    time.Time `json:"since,omitzero"`
}

// installedAt is when the binary in use was put in place: the time of the
// owner's last word to update, or of the first setup. Tests put another in
// its place.
var installedAt = func() (time.Time, error) {
	path, err := os.Executable()
	if err == nil {
		path, err = filepath.EvalSymlinks(path)
	}
	if err != nil {
		return time.Time{}, err
	}
	info, err := os.Stat(path)
	if err != nil {
		return time.Time{}, fmt.Errorf("実行ファイルの更新日時を読めませんでした: %w", err)
	}
	return info.ModTime(), nil
}

// updateFacts reads the list that comes with the latest release, and when
// this binary was put in place.
func updateFacts(ctx context.Context) ([]update.Release, time.Time, error) {
	base, err := update.Base(os.Getenv)
	if err != nil {
		return nil, time.Time{}, err
	}
	releases, err := update.Fetch(ctx, base)
	if err != nil {
		return nil, time.Time{}, err
	}
	installed, err := installedAt()
	return releases, installed, err
}

// findUpdate compares this binary with the releases at the time due.
func findUpdate(ctx context.Context, due time.Time) (update.Notice, error) {
	releases, installed, err := updateFacts(ctx)
	if err != nil {
		return update.Notice{}, err
	}
	return update.Check(release, releases, installed, due), nil
}

// checkUpdate is the daily check of S0004. The owner hears of a newer
// release as a matter of the routine, and of a check that keeps failing as
// another; a single failure only goes into the history of the runs.
func (sc *serveSchedules) checkUpdate(ctx context.Context, e schedule.Execution) (routine.Result, error) {
	if !update.Comparable(release) {
		return routine.Result{Nothing: true, Summary: "リリースではないビルドなので、確かめませんでした。"}, nil
	}
	var state updateCheckState
	if data, err := sc.state.ReadFile(updateCheckFile); err == nil {
		json.Unmarshal(data, &state)
	}
	due := e.Job.Slot.In(sc.store.Location())
	notice, err := findUpdate(ctx, due)
	if err != nil {
		if state.Failures++; state.Failures == 1 {
			state.Since = due
		}
		result := routine.Result{Nothing: true, Summary: fmt.Sprintf("確かめられませんでした（続けて%d回目です）。%v", state.Failures, err)}
		if state.Failures >= updateFailures {
			text := fmt.Sprintf("本体の更新を、%sから確かめられていません。インターネットにつながっているかをご確認ください。つながっていても続くときは、「更新の確認を調べて」とお伝えください。", state.Since.Format("1月2日"))
			// The home page shows the beginning of the summary: what the
			// owner is asked comes before the reason.
			result.Nothing, result.Summary = false, fmt.Sprintf("%s理由は次のとおりです。%v", text, err)
			result.Matters = []routine.Matter{{Key: "check", Revision: state.Since.Format(time.DateOnly), Summary: text}}
		}
		return result, sc.saveUpdateCheck(state)
	}
	result := routine.Result{Summary: notice.Summary(), Nothing: !notice.Needed(), Resolved: []string{"check"}}
	if notice.Needed() {
		result.Matters = []routine.Matter{{Key: "update", Revision: notice.Revision(), Summary: notice.Text()}}
	} else {
		result.Resolved = append(result.Resolved, "update")
	}
	if err := sc.closeUpdateReceipts(e.ID, result.Resolved); err != nil {
		return result, err
	}
	return result, sc.saveUpdateCheck(updateCheckState{})
}

// closeUpdateReceipts marks as seen the receipts that told only of matters
// now resolved. Where the receipts are what the home page lists, a notice of
// a release would otherwise stay there after the owner has updated. Where
// the routine's task follows the matters, the task closes them.
func (sc *serveSchedules) closeUpdateReceipts(runID string, resolved []string) error {
	if sc.actions.enabled() {
		return nil
	}
	snapshot, err := sc.reviews.Snapshot(update.RoutineID)
	if err != nil {
		return err
	}
	var done []uint64
	for _, receipt := range snapshot.Pending {
		moot := len(receipt.Matters) > 0 && receipt.ProblemKey == ""
		for _, matter := range receipt.Matters {
			moot = moot && slices.Contains(resolved, matter.Key)
		}
		if moot {
			done = append(done, receipt.Sequence)
		}
	}
	if len(done) == 0 {
		return nil
	}
	_, err = sc.reviews.Complete(update.RoutineID, routine.Completion{OperationID: "resolved-" + runID, Actor: "サーバー", Sequences: done})
	return err
}

func (sc *serveSchedules) saveUpdateCheck(state updateCheckState) error {
	data, _ := json.Marshal(state)
	return sc.state.WriteFile(updateCheckFile, append(data, '\n'), 0o600)
}
