package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/imos/lacia-system/internal/schedule"
	"github.com/imos/lacia-system/internal/task"
	"github.com/imos/lacia-system/internal/unmerged"
)

func (c *taskCommand) createTask() error {
	if c.api != "" {
		var t task.Task
		if err := c.api.call("POST", "/api/tasks", map[string]string{"area": *c.area, "title": *c.title, "status": *c.status, "parent": *c.parent, "slug": *c.slug, "actor": c.actor}, &t); err != nil {
			return err
		}
		fmt.Printf("%sを作りました: %s/task.md\n", t.ID, t.Dir)
		printTitleAdvice(t.ID, *c.title)
		return nil
	}
	t, err := c.store.Create(task.NewTask{Area: *c.area, Title: *c.title, Status: task.Status(*c.status), Parent: *c.parent, Slug: *c.slug, Actor: c.actor})
	if err != nil {
		return err
	}
	fmt.Printf("%sを作りました: %s/task.md\n", t.ID, t.Dir)
	printTitleAdvice(t.ID, t.Title)
	return nil
}

// printTitleAdvice warns, right after a task is made, when its title names a
// stage of the work. The title is easiest to change while nothing links to it.
func printTitleAdvice(id, title string) {
	if advice := task.TitleAdvice(title); advice != "" {
		fmt.Printf("%s: %s\n", id, advice)
	}
}

func (c *taskCommand) setStatus() error {
	if err := c.need(2, "IDと状態"); err != nil {
		return err
	}
	var t task.Task
	var changed bool
	var waitingWarning string
	var turn task.RoundTurn
	if c.api != "" {
		var out updateReply
		if err := c.api.call("POST", "/api/tasks/"+c.positional[0], map[string]string{"status": c.positional[1], "note": *c.note, "actor": c.actor}, &out); err != nil {
			var refused *apiStatusError
			if errors.As(err, &refused) && refused.code == http.StatusConflict {
				printBodyRules()
			}
			return err
		}
		t, changed, turn = out.Task, out.Changed, out.Round
		out.warn()
		waitingWarning = out.WaitingWarning
	} else {
		var err error
		before, _ := c.store.Get(c.positional[0])
		if c.positional[1] != string(task.Doing) || c.owner.Session == "" {
			t, changed, err = c.store.FinishRound(c.positional[0], task.Status(c.positional[1]), c.actor, *c.note)
		} else if notice := before.TakenNotice(c.owner.Session); notice != "" {
			t = before
			updateReply{Warning: notice}.warn()
		} else {
			t, changed, err = c.store.Claim(c.positional[0], c.owner, c.actor, *c.note)
		}
		if errors.Is(err, task.ErrRoundUnrevised) {
			printBodyRules()
		}
		if err != nil {
			return err
		}
		if changed {
			turn = c.store.RoundTurn(before, t)
		}
		if t.MissingWaitingCondition(false) {
			live, err := localWaitConditions(*c.state, true)
			if err != nil {
				fmt.Fprintln(os.Stderr, "再開条件の登録状況を確かめられませんでした。", err)
			} else if !live[t.ID] {
				waitingWarning = task.WaitingConditionWarning
			}
		}
	}
	if waitingWarning != "" {
		printWaitingGuidance(t.ID, waitingWarning)
	}
	if advice := copyEditWarnings(c.dir, t)[t.ID]; advice != "" {
		fmt.Fprintln(os.Stderr, "注意: "+t.ID+": "+advice)
	}
	if !changed {
		fmt.Printf("%sはすでに「%s」です。\n", t.ID, t.Status.Label())
		return nil
	}
	fmt.Printf("%sを「%s」にしました。\n", t.ID, t.Status.Label())
	if t.Status == task.Closing && !t.Routine {
		printUnmerged(unmergedChanges(c.dir, t.ID))
	}
	for _, line := range []string{reviewStatusReminder(t), noticeReminder(t)} {
		if line != "" {
			fmt.Println(line)
		}
	}
	printRoundTurn(t.ID, turn)
	return nil
}

// unmergedWait bounds looking through the checkouts, some of which are large.
const unmergedWait = 20 * time.Second

func unmergedChanges(root, id string) []string {
	ctx, cancel := context.WithTimeout(context.Background(), unmergedWait)
	defer cancel()
	return unmerged.Find(ctx, root, id)
}

// printUnmerged does not hold the status back: work that ends without a merge,
// such as an experiment, is ordinary. What matters is that the owner is told.
func printUnmerged(found []string) {
	if len(found) == 0 {
		return
	}
	fmt.Println("取り込まれていないものがあります。完了を決める方に伝わるよう、「次にすること」の最初の段落に、何が残り、なぜ取り込んでいないのかを書いてください。進められるものは`doing`に、お許しが要るものは`review`に変えてください。範囲に含まれないと考えたときは、その限りがお言葉にあるかを確かめてください。要らなくなったものは片づけてください。")
	for _, line := range found {
		fmt.Println("- " + line)
	}
}

func (c *taskCommand) claimTask() error {
	if err := c.need(1, "ID"); err != nil {
		return err
	}
	var t task.Task
	var changed bool
	var turn task.RoundTurn
	if c.api != "" {
		var out updateReply
		if err := c.api.call("POST", "/api/tasks/"+c.positional[0], map[string]any{"claim": true, "note": *c.note, "actor": c.actor}, &out); err != nil {
			return err
		}
		t, changed, turn = out.Task, out.Changed, out.Round
	} else {
		var err error
		if c.owner.Session == "" {
			return errors.New("担当にする会話が分かりません。CodexかClaudeの中から実行してください")
		}
		before, _ := c.store.Get(c.positional[0])
		if t, changed, err = c.store.Claim(c.positional[0], c.owner, c.actor, *c.note); err != nil {
			return err
		}
		turn = c.store.RoundTurn(before, t)
	}
	if !changed {
		fmt.Printf("%sは、すでにこの会話（%s）が進めています。\n", t.ID, t.Owner)
		return nil
	}
	fmt.Printf("%sの担当を、この会話（%s）にしました。\n", t.ID, t.Owner)
	printRoundTurn(t.ID, turn)
	return nil
}

// keepTask records, or ends, that this conversation stays in charge of the
// task whatever its status becomes.
func (c *taskCommand) keepTask(keep bool) error {
	if err := c.need(1, "ID"); err != nil {
		return err
	}
	var t task.Task
	var changed bool
	var err error
	switch {
	case c.api != "":
		var out updateReply
		err = c.api.call("POST", "/api/tasks/"+c.positional[0], map[string]any{c.name: true, "actor": c.actor}, &out)
		t, changed = out.Task, out.Changed
	case keep:
		t, changed, err = c.store.Keep(c.positional[0], c.owner, c.actor)
	default:
		t, changed, err = c.store.Unkeep(c.positional[0], c.owner.Session, c.actor)
	}
	switch {
	case err != nil:
		return err
	case keep && changed:
		fmt.Printf("%sを、この会話（%s）が受け持つと記録しました。状態が変わっても残ります。受け持ちを終えるときは、lacia task unkeep %sを実行してください。\n", t.ID, t.Keeper, t.ID)
	case keep:
		fmt.Printf("%sは、すでにこの会話（%s）が受け持っています。\n", t.ID, t.Keeper)
	case changed:
		fmt.Printf("%sの受け持ちを外しました。\n", t.ID)
	default:
		fmt.Printf("%sには、受け持ちの会話がありません。\n", t.ID)
	}
	return nil
}

func (c *taskCommand) setField() error {
	if err := c.need(2, "IDと項目"); err != nil {
		return err
	}
	value := strings.Join(c.positional[2:], " ")
	if c.api != "" {
		var out updateReply
		if err := c.api.call("POST", "/api/tasks/"+c.positional[0], map[string]string{"field": c.positional[1], "value": value, "actor": c.actor}, &out); err != nil {
			return err
		}
		out.warn()
	} else {
		if c.positional[1] == "after_run" {
			var err error
			value, err = schedule.ResolveWait(c.dir, value)
			if err != nil {
				return err
			}
		}
		if _, _, err := c.store.SetField(c.positional[0], c.positional[1], value, c.actor); err != nil {
			return err
		}
	}
	fmt.Printf("%sの%sを更新しました。\n", strings.ToUpper(c.positional[0]), c.positional[1])
	return nil
}

func (c *taskCommand) setRecheck() error {
	// Registers how often and until when a waiting task is looked at.
	// The server keeps the time of the next look.
	if err := c.need(1, "ID"); err != nil {
		return err
	}
	var t task.Task
	var changed bool
	if c.api != "" {
		var out updateReply
		if err := c.api.call("POST", "/api/tasks/"+c.positional[0], map[string]any{"recheck": map[string]string{"every": *c.every, "until": *c.until, "next": *c.next}, "actor": c.actor}, &out); err != nil {
			return err
		}
		t, changed = out.Task, out.Changed
		out.warn()
	} else {
		var err error
		if t, changed, err = c.store.SetRecheck(c.positional[0], *c.every, *c.until, *c.next, c.actor); err != nil {
			return err
		}
	}
	if !changed {
		fmt.Printf("%sには、同じ確認がすでに登録されています。\n", t.ID)
		return nil
	}
	fmt.Printf("%sを外部待ちにしました。確認の予定は「%s」です。最初の確認は%sです。\n", t.ID, t.RecheckLabel(), t.ResumeOn)
	fmt.Println("「次にすること」に、何を確かめるのかと、何が起きたらお知らせするのかを書いてください。確認を担当する会話は、その記述をもとに確かめます。")
	return nil
}

func (c *taskCommand) recordRecheck() error {
	// Records what one look at a waiting task found.
	if err := c.need(3, "ID、結果（same、changed、unknownのどれか）、何を確かめてどうだったのか"); err != nil {
		return err
	}
	text := strings.Join(c.positional[2:], " ")
	var t task.Task
	if c.api != "" {
		var out updateReply
		if err := c.api.call("POST", "/api/tasks/"+c.positional[0], map[string]string{"rechecked": c.positional[1], "text": text, "actor": c.actor}, &out); err != nil {
			return err
		}
		t = out.Task
		out.warn()
	} else {
		var err error
		if t, _, err = c.store.Rechecked(c.positional[0], c.positional[1], text, c.actor); err != nil {
			return err
		}
	}
	switch c.positional[1] {
	case task.RecheckChanged:
		fmt.Printf("%sの結果を「変化あり」と記録して、確認待ちにしました。繰り返しの確認は止まりました。\n", t.ID)
	case task.RecheckUnknown:
		fmt.Printf("%sの結果を「確かめられなかった」と記録しました。外部待ちを続けます。\n%s\n", t.ID, t.RecheckState())
	default:
		fmt.Printf("%sの結果を「変化なし」と記録しました。外部待ちを続けます。\n%s\n", t.ID, t.RecheckState())
	}
	return nil
}

func (c *taskCommand) attachFiles() error {
	if err := c.need(2, "IDと、置くファイルかディレクトリー"); err != nil {
		return err
	}
	// A directory is sent with its files under its own name, so that an
	// HTML page keeps working with the images and scripts next to it.
	type item struct{ path, name string }
	var items []item
	for _, src := range c.positional[1:] {
		info, err := os.Stat(src)
		if err != nil {
			return err
		}
		if !info.IsDir() {
			name := filepath.Base(src)
			if *c.as != "" && len(c.positional) == 2 {
				name = *c.as
			}
			items = append(items, item{src, name})
			continue
		}
		prefix := filepath.Base(filepath.Clean(src))
		if *c.as != "" && len(c.positional) == 2 {
			prefix = *c.as
		}
		err = filepath.WalkDir(src, func(p string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() || strings.HasPrefix(d.Name(), ".") {
				return err
			}
			rel, _ := filepath.Rel(src, p)
			items = append(items, item{p, filepath.ToSlash(filepath.Join(prefix, rel))})
			return nil
		})
		if err != nil {
			return err
		}
	}
	for _, it := range items {
		f, err := os.Open(it.path)
		if err != nil {
			return err
		}
		if c.api != "" {
			err = c.api.put("/api/tasks/"+c.positional[0]+"/files?"+url.Values{"to": {*c.to}, "name": {it.name}, "actor": {c.actor}}.Encode(), f)
		} else {
			_, err = c.store.PutFile(c.positional[0], *c.to, it.name, f, c.actor)
		}
		f.Close()
		if err != nil {
			return err
		}
		fmt.Printf("%s/%sを置きました。\n", *c.to, it.name)
		if strings.HasSuffix(it.name, ".md") {
			if text, err := os.ReadFile(it.path); err == nil {
				adviseWords(c.dir, it.name, string(text), true)
			}
		}
	}
	remindToResume(c.api, c.store, c.positional[0], c.owner.Session)
	return nil
}

func (c *taskCommand) addNote() error {
	if err := c.need(2, "タスクのIDと履歴に書く文章"); err != nil {
		return err
	}
	entry := strings.Join(c.positional[1:], " ")
	if c.api != "" {
		var out updateReply
		if err := c.api.call("POST", "/api/tasks/"+c.positional[0], map[string]string{"log": entry, "actor": c.actor}, &out); err != nil {
			return err
		}
		out.warn()
	} else if err := c.store.Log(c.positional[0], task.Event{Type: task.EventNote, By: noteActor(c.actor), Text: strings.TrimSpace(entry)}); err != nil {
		return err
	}
	fmt.Println("履歴に書きました。")
	remindToResume(c.api, c.store, c.positional[0], c.owner.Session)
	return nil
}

func (c *taskCommand) checkItem() error {
	if err := c.need(2, "タスクのIDと、印を付ける項目の先頭の文字"); err != nil {
		return err
	}
	prefix := strings.Join(c.positional[1:], " ")
	var t task.Task
	var marked string
	if c.api != "" {
		var out updateReply
		if err := c.api.call("POST", "/api/tasks/"+c.positional[0], map[string]string{"check": prefix, "actor": c.actor}, &out); err != nil {
			return err
		}
		t, marked = out.Task, out.Marked
		out.warn()
	} else {
		before, _ := c.store.Get(c.positional[0])
		err := refuseOrWarn(before, c.owner)
		if err != nil {
			return err
		}
		if t, marked, err = c.store.CheckItem(c.positional[0], prefix, c.actor); err != nil {
			return err
		}
	}
	fmt.Printf("「%s」に印を付けました。\n", marked)
	if line := resumeReminder(t); line != "" {
		fmt.Println(line)
	}
	return nil
}

func (c *taskCommand) writeDoc() error {
	// Replaces the body of task.md, or notes.md, with a file or with the
	// standard input. On a read-only copy this is how text is saved: the
	// server writes it, and no conversation has to type it in.
	if err := c.need(2, "タスクのIDと保存先のファイル名（task.mdかnotes.md）"); err != nil {
		return err
	}
	var content []byte
	var err error
	if len(c.positional) > 2 && c.positional[2] != "-" {
		content, err = os.ReadFile(c.positional[2])
	} else {
		content, err = io.ReadAll(os.Stdin)
	}
	if err != nil {
		return err
	}
	var t task.Task
	var advice []string
	if c.api != "" {
		var out struct {
			updateReply
			Advice []string
		}
		if err := c.api.putOut("/api/tasks/"+url.PathEscape(c.positional[0])+"/doc?"+url.Values{"name": {c.positional[1]}, "actor": {c.actor}}.Encode(), bytes.NewReader(content), &out); err != nil {
			return err
		}
		t, advice = out.Task, out.Advice
		out.warn()
	} else {
		before, _ := c.store.Get(c.positional[0])
		if err := refuseOrWarn(before, c.owner); err != nil {
			return err
		}
		if t, err = c.store.WriteDoc(c.positional[0], c.positional[1], string(content), c.actor); err != nil {
			return err
		}
		if c.positional[1] == task.TaskFile {
			advice = task.SaveAdvice(before.Body, t, c.store.Files(t))
		}
	}
	if c.api == "" && c.positional[1] == task.NotesFile {
		for _, w := range task.LintDocument("notes", string(content)) {
			advice = append(advice, w.String())
		}
	}
	fmt.Printf("%sの%sを保存しました。\n", t.ID, c.positional[1])
	for _, line := range advice {
		fmt.Printf("%s: %s\n", t.ID, line)
	}
	// The checks above have told the words to replace.
	adviseWords(c.dir, c.positional[1], string(content), false)
	if line := resumeReminder(t); line != "" {
		fmt.Println(line)
	}
	return nil
}
