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

	"github.com/imos/lacia-system/internal/effect/disk"
	"github.com/imos/lacia-system/internal/orgpack"
	"github.com/imos/lacia-system/internal/routine"
	"github.com/imos/lacia-system/internal/schedule"
	"github.com/imos/lacia-system/internal/task"
	"github.com/imos/lacia-system/internal/update"
)

// builtinRuns are the routines whose work the server does itself, without a
// conversation (execution: builtin).
var builtinRuns = map[string]func(*serveSchedules, context.Context, schedule.Execution) (routine.Result, error){
	update.RoutineID:  (*serveSchedules).checkUpdate,
	orgpack.RoutineID: (*serveSchedules).checkOrganizationPack,
}

// deviceBuiltin does on a device the work of the routines sent to it with
// execution: builtin. Only the check for updates may run away from the
// server: the check of an organization's pack belongs to its records.
func deviceBuiltin(state *disk.Dir, root string) func(context.Context, schedule.Execution) (routine.Result, error) {
	return func(ctx context.Context, e schedule.Execution) (routine.Result, error) {
		if e.Job.ID != update.RoutineID {
			return routine.Result{}, fmt.Errorf("%sの本体の処理は、端末では実行できません。toを外してください", e.Job.ID)
		}
		location := time.Local
		if records, err := task.LoadConfig(root); err == nil {
			location = records.Location()
		}
		return runUpdateCheck(ctx, state, e.Job.Slot.In(location))
	}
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

// findUpdate compares this binary with the releases at the time due; a
// build from a clone, with what it has not of its upstream and the releases.
func findUpdate(ctx context.Context, due time.Time) (update.Notice, error) {
	if !update.Comparable(release) {
		return findDevelopment(ctx, due)
	}
	releases, installed, err := updateFacts(ctx)
	if err != nil {
		return update.Notice{}, err
	}
	return update.Check(release, releases, installed, due), nil
}

// checkUpdate is the daily check of S0004 on this server. The receipts of
// the notices the check found resolved are closed here.
func (sc *serveSchedules) checkUpdate(ctx context.Context, e schedule.Execution) (routine.Result, error) {
	result, err := runUpdateCheck(ctx, sc.state, e.Job.Slot.In(sc.store.Location()))
	if err != nil || len(result.Resolved) == 0 {
		return result, err
	}
	return result, sc.closeResolvedReceipts(update.RoutineID, e.ID, result.Resolved)
}

// runUpdateCheck is the work of S0004 wherever it runs: on the server, or on
// the device the routine is sent to (to). The owner hears of a newer release
// as a matter of the routine, and of a check that keeps failing as another;
// a single failure only goes into the history of the runs. state keeps the
// count of the failures.
func runUpdateCheck(ctx context.Context, state *disk.Dir, due time.Time) (routine.Result, error) {
	if !update.Comparable(release) && cloneSource() == "" {
		return routine.Result{Nothing: true, Summary: "リリースではないビルドで、比べるクローンもないので、確かめませんでした。"}, nil
	}
	var failures updateCheckState
	if data, err := state.ReadFile(updateCheckFile); err == nil {
		json.Unmarshal(data, &failures)
	}
	notice, err := findUpdate(ctx, due)
	if err != nil {
		if failures.Failures++; failures.Failures == 1 {
			failures.Since = due
		}
		result := routine.Result{Nothing: true, Summary: fmt.Sprintf("確かめられませんでした（続けて%d回目です）。%v", failures.Failures, err)}
		if failures.Failures >= updateFailures {
			text := fmt.Sprintf("本体の更新を、%sから確かめられていません。インターネットにつながっているかをご確認ください。つながっていても続くときは、「更新の確認を調べて」とお伝えください。", failures.Since.Format("1月2日"))
			// The home page shows the beginning of the summary: what the
			// owner is asked comes before the reason.
			result.Nothing, result.Summary = false, fmt.Sprintf("%s理由は次のとおりです。%v", text, err)
			result.Matters = []routine.Matter{{Key: "check", Revision: failures.Since.Format(time.DateOnly), Summary: text}}
		}
		return result, saveUpdateCheck(state, failures)
	}
	result := routine.Result{Summary: notice.Summary(), Nothing: !notice.Needed(), Resolved: []string{"check"}}
	if notice.Needed() {
		result.Matters = []routine.Matter{{Key: notice.Key(), Revision: notice.Revision(), Summary: notice.Text()}}
	} else {
		result.Resolved = append(result.Resolved, notice.Key())
	}
	return result, saveUpdateCheck(state, updateCheckState{})
}

// closeResolvedReceipts marks as seen the receipts that told only of matters
// now resolved. Where the receipts are what the home page lists, a notice of
// a release would otherwise stay there after the owner has updated. Where
// the routine's task follows the matters, the task closes them.
func (sc *serveSchedules) closeResolvedReceipts(routineID, runID string, resolved []string) error {
	if sc.actions.enabled() {
		return nil
	}
	snapshot, err := sc.reviews.Snapshot(routineID)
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
	_, err = sc.reviews.Complete(routineID, routine.Completion{OperationID: "resolved-" + runID, Actor: "サーバー", Sequences: done})
	return err
}

func saveUpdateCheck(state *disk.Dir, failures updateCheckState) error {
	data, _ := json.Marshal(failures)
	return state.WriteFile(updateCheckFile, append(data, '\n'), 0o600)
}
