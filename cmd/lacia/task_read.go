package main

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/imos/lacia-system/internal/task"
)

func (c *taskCommand) showTask() error {
	if err := c.need(1, "ID"); err != nil {
		return err
	}
	t, err := c.store.Get(c.positional[0])
	if err != nil {
		return err
	}
	detail, err := c.store.Detail(t)
	if err != nil {
		return err
	}
	if *c.asJSON {
		return json.NewEncoder(os.Stdout).Encode(detail)
	}
	printTaskDetail(detail)
	return nil
}

func (c *taskCommand) printReleaseReviews() error {
	if err := c.need(1, "ID"); err != nil {
		return err
	}
	if c.api == "" || !*c.asJSON || *c.rounds || *c.round != 0 {
		return fmt.Errorf("公開候補の判定を読むには、接続先を設定して task log --release-reviews --json を使ってください")
	}
	var lines []string
	if err := c.api.call("GET", "/api/tasks/"+url.PathEscape(c.positional[0])+"/release-reviews", nil, &lines); err != nil {
		return err
	}
	if *c.tail > 0 && len(lines) > *c.tail {
		lines = lines[len(lines)-*c.tail:]
	}
	for _, line := range lines {
		fmt.Println(line)
	}
	return nil
}

func (c *taskCommand) printHistory() error {
	if err := c.need(1, "ID"); err != nil {
		return err
	}
	t, err := c.store.Get(c.positional[0])
	if err != nil {
		return err
	}
	if *c.rounds || *c.round != 0 {
		return c.printRounds(t)
	}
	// A task that came with the first content of the records, such as
	// T1000, has no history until someone writes to it.
	if !fileExists(filepath.Join(c.dir, t.Dir, task.HistoryFile)) {
		if !*c.asJSON {
			fmt.Println("まだ履歴はありません。")
		}
		return nil
	}
	if *c.asJSON {
		events, err := task.ReadEvents(filepath.Join(c.dir, t.Dir, task.HistoryFile))
		if err != nil {
			return err
		}
		if *c.tail > 0 && len(events) > *c.tail {
			events = events[len(events)-*c.tail:]
		}
		for _, e := range events {
			fmt.Println(e.Raw)
		}
		return nil
	}
	lines, err := c.store.HistoryLines(t, *c.tail)
	if err != nil {
		return err
	}
	fmt.Println(strings.Join(lines, "\n"))
	return nil
}

// printRounds tells how the task came to be, or shows task.md as it stood at
// the end of one round.
func (c *taskCommand) printRounds(t task.Task) error {
	rounds, err := c.store.Rounds(t)
	if err != nil {
		return err
	}
	if n := *c.round; n != 0 {
		if n < 1 || n > len(rounds) {
			return fmt.Errorf("%sの回は%d件です。1から%dまでの番号を指定してください", t.ID, len(rounds), len(rounds))
		}
		fmt.Println(strings.TrimSpace(rounds[n-1].Body))
		for _, e := range rounds[n-1].Dropped {
			fmt.Printf("\n%s\n%s\n", e.Text, e.Body)
		}
		return nil
	}
	if len(rounds) == 0 {
		fmt.Println("まだ、終わった回はありません。")
	}
	for _, r := range rounds {
		at := r.At
		if when, err := time.Parse(time.RFC3339, at); err == nil {
			at = when.In(c.store.Location()).Format("2006-01-02 15:04")
		}
		fmt.Printf("%d  %s  %s\n", r.Number, at, r.Summary())
	}
	return nil
}

func (c *taskCommand) lint() error {
	context, err := stateLintContext(*c.state)
	if err != nil {
		return err
	}
	byID := map[string]task.Task{}
	for _, t := range c.store.List() {
		byID[t.ID] = t
	}
	var targets []task.Task
	if len(c.positional) == 0 {
		for _, t := range c.store.List() {
			if !t.Status.Closed() {
				targets = append(targets, t)
			}
		}
	}
	for _, ref := range c.positional {
		t, err := c.store.Get(ref)
		if err != nil {
			return err
		}
		targets = append(targets, t)
	}
	waitingWarnings, waitingErr := lintWaitingConditions(c.api, *c.state, targets)
	count := 0
	if waitingErr != nil {
		fmt.Println("再開条件の登録状況を確かめられませんでした。", waitingErr)
		count++
	}
	edits := copyEditWarnings(c.dir, targets...)
	for _, t := range targets {
		if advice := waitingWarnings[t.ID]; advice != "" {
			fmt.Printf("%s: %s\n", t.ID, advice)
			count++
		}
		if advice := edits[t.ID]; advice != "" {
			fmt.Printf("%s: %s\n", t.ID, advice)
			count++
		}
		for _, w := range task.StateWarnings(t, byID, context) {
			fmt.Printf("%s: %s\n", t.ID, w)
			count++
		}
		for _, w := range append(task.Check(t, c.store.Files(t)), task.Lint(t.Body)...) {
			fmt.Printf("%s: %s\n", t.ID, w)
			count++
		}
		for _, w := range task.LintNotesFile(filepath.Join(c.dir, t.Dir, "notes.md")) {
			fmt.Printf("%s notes.md: %s\n", t.ID, w)
			count++
		}
		for _, key := range t.Unknown {
			if strings.HasPrefix(key, "x_") {
				continue
			}
			fmt.Printf("%s: 冒頭の%sは定義されていない項目です。独自に加える項目の名前はx_で始めてください。\n", t.ID, key)
			count++
		}
	}
	if len(c.positional) == 0 {
		for _, problem := range c.store.DependencyProblems() {
			fmt.Println(problem)
			count++
		}
	}
	for _, t := range targets {
		for _, id := range t.After {
			if _, err := c.store.Get(id); err != nil {
				fmt.Printf("%s: afterにある%sというタスクはありません。このままでは着手できません。\n", t.ID, id)
				count++
			}
		}
	}
	if count == 0 {
		fmt.Println("気になる箇所はありませんでした。")
	}
	return nil
}

func (c *taskCommand) printPath() error {
	if err := c.need(1, "ID"); err != nil {
		return err
	}
	t, err := c.store.Get(c.positional[0])
	if err != nil {
		return err
	}
	fmt.Println(filepath.Join(c.dir, t.Dir))
	return nil
}
