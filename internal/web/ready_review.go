package web

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"github.com/imos/lacia-system/internal/request"
	"github.com/imos/lacia-system/internal/task"
)

const readyReviewSource = "着手条件の見直し"

func readyReviewPrefix(id string) string { return "wake-" + id + "-" }

// ReviewReady queues a single record-only request for the consumed conditions.
func (s *Server) ReviewReady(t task.Task) {
	wake := t.ReadyWake
	switch {
	case wake == nil:
	case wake.Err != nil:
		slog.Error("ready review not queued", "task", t.ID, "error", wake.Err)
	case wake.Version != "" && s.Requests != nil:
		_, _, err := s.Requests.Add(request.Request{ID: readyReviewPrefix(t.ID) + wake.Version, TaskID: t.ID, Kind: request.System,
			Source: readyReviewSource, Side: true, StatusPolicy: request.KeepStatus, Text: readyReviewPrompt(t)})
		if err != nil {
			slog.Error("ready review not queued", "task", t.ID, "error", err)
		}
	}
}

func (s *Server) readyReviewPending(t task.Task) bool {
	if t.Status != task.Review || s.Requests == nil || !s.Requests.Busy(readyReviewPrefix(t.ID)) {
		return false
	}
	r, ok := s.Requests.Get(readyReviewPrefix(t.ID) + s.Store.ReadyReviewVersion(t))
	return ok && (r.Status == request.Queued || r.Status == request.Running)
}

func readyReviewPrompt(t task.Task) string {
	note, _ := json.Marshal("待っていたタスクが取りやめになったことを確かめました。続け方を" + task.OwnerName + "にうかがいます。")
	return fmt.Sprintf(`タスク%[1]sで、待っていた条件がそろいました。要対応に出ているので、案内を見直してください。
条件がそろった記録: %[2]s
該当する定期タスクの実行への参照（ある場合）: %[3]s

1. lacia task show %[1]sで本文を読み、補足（notes.md）とlacia task log %[1]s --tail 10で直近の履歴も読んでください。待っていたタスクの本文と履歴、または該当する定期タスクの実行結果を確かめます。完了、取りやめ、失敗、一部未確認のどの場合も、結果を読んで判断します。
2. %[4]sやほかの会話がすでに動かしていれば、見直しを終えてください。続きを進めたり、完了にしたり、外部へ書き込んだりしません。タスクやほかの記録も直接は変更せず、下の返事だけを返してください。サーバーが、起床後の変更がないことを確かめてから保存します。
3. 返事にはJSONのオブジェクトを1つだけ書いてください。noteには、何を確かめてどう分かったかを1〜2文で書きます。案内を変えるなら、bodyにtask.mdの本文全体を、冒頭の項目を除いて入れます。「次にすること」は、結果といま必要な対応から書きます。新しく案内する成果物は、実際に読めることを確かめてからリンクします。確かめられないときは、その理由も書きます。本文を変えなくてよいときはbodyを省けます。
4. 新しい条件が分かり、待ち直すのが適切なら、待つことを本文にも書き、after（まだ閉じていないタスクのID）、after_run（次の回を待つ定期タスクのID）、resume_on（これから来る日時）のうち1つを入れます。次の条件が分からないときは要対応のままにして、%[4]sに何を確かめていただくかを書きます。
例: {"note":%[5]s,"body":"## ひとことで\n\n…"}`, t.ID, t.ReadyWake.Text, t.ReadyRunRef, task.OwnerName, note)
}

// FinishReadyReview handles saved replies before normal reply delivery. The
// side conversation only proposes changes; the store decides whether to apply.
func (s *Server) FinishReadyReview(r request.Request) bool {
	version, ok := strings.CutPrefix(r.ID, readyReviewPrefix(r.TaskID))
	if !ok || r.Kind != request.System || r.Source != readyReviewSource || len(version) != 64 {
		return false
	}
	if r.Status != request.Done {
		return true
	}
	outcome, err := s.applyReadyReview(r, version)
	if err != nil {
		slog.Warn("ready review failed", "task", r.TaskID, "request", r.ID, "error", err)
		s.Requests.Resolve(r.ID, request.Failed, "", err.Error(), false)
		return true
	}
	slog.Info("ready review finished", "task", r.TaskID, "request", r.ID, "outcome", outcome)
	if outcome != "stale" {
		s.changed()
	}
	message := map[string]string{
		"updated": "見直しの結果を本文と履歴に書きました。",
		"kept":    "いまの案内を確認し、結果を履歴に書きました。",
		"stale":   "タスクが変わっていたので、見直しの結果は書きませんでした。",
	}[outcome]
	s.Requests.Resolve(r.ID, request.Done, message, "", false)
	return true
}

func (s *Server) applyReadyReview(r request.Request, version string) (string, error) {
	reply := strings.TrimSpace(r.Reply)
	if content, ok := strings.CutPrefix(reply, "\x60\x60\x60json\n"); ok {
		if unwrapped, ok := strings.CutSuffix(content, "\n\x60\x60\x60"); ok {
			reply = unwrapped
		}
	}
	var result task.ReadyReview
	decoder := json.NewDecoder(strings.NewReader(reply))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&result); err != nil || !json.Valid([]byte(reply)) {
		return "", errors.New("見直しの結果を読み取れませんでした")
	}
	if name := strings.TrimSpace(result.Run); name != "" {
		definition, ok := s.routineDefinition(name)
		if !ok || !definition.Enabled || definition.Err != "" {
			return "", errors.New("次に実行される定期タスクを指定してください")
		}
		result.Run = definition.Name
	}
	return s.Store.ApplyReadyReview(r.TaskID, version, r.ID, result)
}
