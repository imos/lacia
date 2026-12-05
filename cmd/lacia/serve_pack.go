package main

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/imos/lacia-system/internal/effect/disk"
	"github.com/imos/lacia-system/internal/orgpack"
	"github.com/imos/lacia-system/internal/routine"
	"github.com/imos/lacia-system/internal/schedule"
)

const orgPackCheckFile = "organization-pack-check.json"

type packCheckState struct {
	Failures int    `json:"failures"`
	Since    string `json:"since"`
}

func (sc *serveSchedules) checkOrganizationPack(ctx context.Context, e schedule.Execution) (routine.Result, error) {
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	records, err := disk.OpenRecords(sc.dir)
	if err != nil {
		return routine.Result{}, err
	}
	defer records.Close()
	store, closeStore, err := openPackStore(records)
	if err != nil {
		return routine.Result{}, err
	}
	defer closeStore()
	state, err := store.Load()
	if err != nil {
		return sc.packCheckFailed(e, "登録済みのパックの記録を読めませんでした。")
	}
	if state.Current == nil {
		return routine.Result{Nothing: true, Summary: "組織のパックは登録されていません。"}, nil
	}
	if err = requirePackArea(sc.dir, state.Area); err != nil {
		return sc.packCheckFailed(e, "登録した領域が見つかりません。")
	}
	fetch := orgpack.Fetcher{}
	candidate, err := fetch.Fetch(ctx, state.Current.Source, "", release)
	if err != nil {
		return sc.packCheckFailed(e, "配布元から更新候補を取得して確かめられませんでした。")
	}
	if err := samePackRepository(state.Current, candidate); err != nil {
		return sc.packCheckFailed(e, err.Error())
	}
	res, err := sc.applyDailyPack(ctx, store, state, candidate, fetch.FastForward)
	if err != nil {
		return sc.packCheckFailed(e, err.Error())
	}
	if err = sc.writePackCheck(packCheckState{}); err != nil {
		return res, err
	}
	if err = sc.closeResolvedReceipts(orgpack.RoutineID, e.ID, res.Resolved); err != nil {
		return res, err
	}
	return res, nil
}

func (sc *serveSchedules) applyDailyPack(ctx context.Context, store orgpack.Store, state orgpack.State, candidate *orgpack.Snapshot, fastForward func(context.Context, orgpack.Source, string, string) (bool, error)) (routine.Result, error) {
	resolved := []string{"check"}
	if candidate.Commit == state.Current.Commit {
		return routine.Result{Nothing: true, Summary: "組織のパックに取り込んでいない変更はありません。", Resolved: append(resolved, "update")}, nil
	}
	changes := orgpack.ChangedFiles(state.Current, candidate)
	if state.Auto && state.Current.Manifest == candidate.Manifest && len(changes) != 0 {
		forward, err := fastForward(ctx, candidate.Source, state.Current.Commit, candidate.Commit)
		if err != nil {
			return routine.Result{}, fmt.Errorf("配布元でコミットの履歴を確かめられませんでした")
		}
		if orgpack.CanAutoApply(state, candidate, forward) {
			destination, err := verifyPackDestination(ctx, sc.dir, candidate, state.DestinationID, false)
			if err != nil {
				return routine.Result{}, err
			}
			opts := orgpack.ApplyOptions{Area: state.Area, ExpectedBase: state.Current.Commit, Automatic: true, FastForward: true, DestinationID: destination}
			if _, err := store.Apply(candidate, opts); err != nil {
				return routine.Result{}, fmt.Errorf("組織のパックを取り込めませんでした。現在の内容を使います")
			}
			text := fmt.Sprintf("組織のパックの文書を%sへ更新しました。変更は%sです。", candidate.Commit, packChangesSummary(changes))
			return routine.Result{Summary: text, Resolved: append(resolved, "update")}, nil
		}
	}
	text := fmt.Sprintf("組織のパックに更新候補%sがあります。変更は%sです。手元の記録を書き込むサーバーでlacia pack update --checkを実行して確かめてください。", candidate.Commit, packChangesSummary(changes))
	if candidate.Manifest.Setup != state.Current.Manifest.Setup {
		text += "組織の設定も変わりました。Google Calendarを切り替えるときは予定の連携で確認してください。"
	}
	return routine.Result{Summary: text, Resolved: resolved, Matters: []routine.Matter{{Key: "update", Revision: candidate.Commit, Summary: text}}}, nil
}

func packChangesSummary(changes []string) string {
	if len(changes) == 0 {
		return "対象ファイルに変更なし"
	}
	if len(changes) > 5 {
		return fmt.Sprintf("%d件（%sなど）", len(changes), strings.Join(changes[:5], "、"))
	}
	return strings.Join(changes, "、")
}

func (sc *serveSchedules) packCheckFailed(e schedule.Execution, why string) (routine.Result, error) {
	var state packCheckState
	if b, err := sc.state.ReadFile(orgPackCheckFile); err == nil {
		_ = json.Unmarshal(b, &state)
	}
	if state.Failures++; state.Failures == 1 {
		state.Since = e.Job.Slot.In(sc.store.Location()).Format(time.DateOnly)
	}
	result := routine.Result{Nothing: true, Summary: why}
	if state.Failures >= updateFailures {
		result.Nothing = false
		result.Summary = "組織のパックの更新を3回続けて確かめられませんでした。現在の内容を使います。" + why
		result.Matters = []routine.Matter{{Key: "check", Revision: state.Since, Summary: result.Summary}}
	}
	return result, sc.writePackCheck(state)
}

func (sc *serveSchedules) writePackCheck(state packCheckState) error {
	data, _ := json.Marshal(state)
	return sc.state.WriteFile(orgPackCheckFile, append(data, '\n'), 0o600)
}
