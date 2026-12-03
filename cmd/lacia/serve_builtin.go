package main

import (
	"cmp"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/imos/lacia-system/internal/builtin"
	"github.com/imos/lacia-system/internal/request"
	"github.com/imos/lacia-system/internal/schedule"
	"github.com/imos/lacia-system/internal/task"
)

// routineChanges is what the owner has been told of the routines that come
// with lacia. It is kept outside Git, next to the rest of the server's state.
type routineChanges struct {
	Told        []string          `json:"told,omitempty"` // keys of schedule.Note
	NightLocal  string            `json:"night_local,omitempty"`
	Definitions map[string]string `json:"definitions,omitempty"` // as they were at the last start
}

const (
	routineChangesFile   = "builtin-routines.json"
	routineChangesSource = "付属の定期タスク"
)

// tellRoutineChanges hands the conversation, in one request, what changed
// about the routines that come with lacia: each note once, and each new text
// of a definition the records follow.
func (s *serveRun) tellRoutineChanges(now time.Time) error {
	var state routineChanges
	if data, err := s.state.ReadFile(routineChangesFile); err == nil {
		if err := json.Unmarshal(data, &state); err != nil {
			return err
		}
	}
	var found []string
	for _, note := range schedule.Notes(s.dir) {
		if key := note.Key(); !slices.Contains(state.Told, key) {
			state.Told = append(state.Told, key)
			found = append(found, "- "+note.Text+noteAdvice[note.Kind])
		}
	}
	var changed []string
	for _, id := range builtin.IDsForRecords(s.dir) {
		text := builtin.Text(id)
		if before := state.Definitions[id]; before != "" && before != text {
			if d, ok := schedule.Define(s.dir, id, s.store.Location()); ok && d.Local != "" && d.Layered() {
				changed = append(changed, id)
				found = append(found, fmt.Sprintf("- 付属の定期タスク%s（%s）の、本体の定義が変わりました。消す範囲、時刻、届け先のように、動きが変わる変化だけを伝えます。言い回しだけの直しは、伝えません。変わった行は、次のとおりです。\n\n%s\n", id, d.Title, changedLines(before, text)))
			}
		}
		if state.Definitions == nil {
			state.Definitions = map[string]string{}
		}
		state.Definitions[id] = text
	}
	if def := s.server.NightDefinition; def != nil {
		if text := def.NightLocalText(); text != state.NightLocal {
			changed = append(changed, task.NightRoutineID)
			found = append(found, "- 夜の処理（S0001）のroutine.local.mdが変わりました。実際の設定は`lacia schedules S0001`で確かめられます。変更した箇所は、次のとおりです。\n\n"+changedLines(state.NightLocal, text))
			state.NightLocal = text
		}
	}
	if len(found) > 0 {
		r := request.Request{ID: "builtin-" + now.UTC().Format("20060102-150405"), Kind: request.System, Source: routineChangesSource, Text: s.routineChangesText(found)}
		if !s.store.KeepsTasks() && s.peerURL == "" && !s.server.DoorOnly {
			r.ReplyTo = request.Chat
		}
		if _, _, err := s.queue.Add(r); err != nil {
			return err
		}
	}
	data, _ := json.MarshalIndent(state, "", "  ")
	if err := s.state.WriteFile(routineChangesFile, append(data, '\n'), 0o600); err != nil {
		return err
	}
	for _, id := range changed {
		text := "本体の定義が変わりました（サーバーのバージョン：" + cmp.Or(s.server.Version, "不明") + "）。"
		if id == task.NightRoutineID {
			text = "夜の処理のroutine.local.mdが変わりました。"
		}
		if err := s.store.LogRoutine(id, task.Event{Type: task.EventNote, By: "サーバー", Text: text}); err != nil {
			return err
		}
	}
	return nil
}

// noteAdvice says what the conversation does about each kind of note.
var noteAdvice = map[string]string{
	schedule.NoteArea:     "名前を変えるまでも、その領域のタスクは、これまでどおり読めます。別の名前に変えていただくよう伝えます。",
	schedule.NoteNew:      "`lacia schedules <番号>`で定義を読み、何をする定期タスクなのかを伝えて、入れるかどうかをうかがいます。",
	schedule.NoteOwn:      "`lacia schedules <番号>`で、記録の定義と本体の定義を見比べます。違うところだけを`areas/system/routines/<番号>/routine.local.md`に残す案を出し、切り替えるかどうかをうかがいます。丸ごと変えたまま使うと決まったら、その定期タスクの補足に書いて、繰り返しません。",
	schedule.NoteShadowed: "要らないものか、番号を付け替えて残すものかをうかがいます。",
}

func (s *serveRun) routineChangesText(found []string) string {
	tell := "うかがうことは、その定期タスクの`task.md`に書いて確認待ちにするか、うかがうためのタスクを作って確認待ちにします。"
	if !s.store.KeepsTasks() {
		tell = "この記録はタスクを持たないので、相手のプロファイルがあれば、`lacia handoff`で引き継ぎます。なければ、この依頼への返事で伝えます。"
	}
	return "付属の定期タスクについて、" + task.OwnerName + "に伝えることがないかを確かめてください。サーバーが更新されたときと、記録の定期タスクが変わったときに、サーバーが1度だけ知らせます。\n\n## 見つかったこと\n\n" +
		strings.Join(found, "\n") + "\n\n## 伝え方\n\n" + tell +
		"先に、同じ用件のタスクや、お返事がすでにないかを確かめ、あれば重ねてうかがいません。お返事をいただくまで、定期タスクは変えません。伝えることがなければ、「報告はありません。」と答えてください。\n"
}

// changedLines lists the lines that are only in one of the texts.
func changedLines(before, after string) string {
	var b strings.Builder
	only := func(mark, a, other string) {
		lines := strings.Split(other, "\n")
		for _, line := range strings.Split(a, "\n") {
			if strings.TrimSpace(line) != "" && !slices.Contains(lines, line) {
				b.WriteString("    " + mark + " " + line + "\n")
			}
		}
	}
	only("-", before, after)
	only("+", after, before)
	return b.String()
}
