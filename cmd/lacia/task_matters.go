package main

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"regexp"

	"github.com/imos/lacia-system/internal/task"
)

// routineReceipt is a receipt that waits for the owner, where the matters of
// a routine are followed in its receipts.
type routineReceipt struct {
	Token    string
	Sequence uint64
	Text     string
}

// receiptToken tells the token of a receipt from the one of a matter in a
// routine's task.
var receiptToken = regexp.MustCompile(`^r[0-9]+-[0-9a-f]+$`)

// routineMatters shows what a routine has waiting for the owner, and closes
// what the tokens name: a matter gathered into the routine's task, or a
// receipt. Either way a conversation can close it at the owner's word.
func (c *taskCommand) routineMatters() error {
	if err := c.need(1, "定期タスクのID"); err != nil {
		return err
	}
	id := c.positional[0]
	if len(c.positional) == 1 {
		return c.listRoutineMatters(id)
	}
	var receipts, matters []string
	for _, token := range c.positional[1:] {
		if receiptToken.MatchString(token) {
			receipts = append(receipts, token)
		} else {
			matters = append(matters, token)
		}
	}
	changed := false
	if len(receipts) > 0 {
		if c.api == "" {
			return errors.New("受付を確認済みにするには、サーバーが動いている必要があります")
		}
		var out updateReply
		in := map[string]any{"complete": receipts, "actor": os.Getenv("LACIA_ACTOR")}
		if err := c.api.call(http.MethodPost, "/api/routines/"+url.PathEscape(id)+"/receipts", in, &out); err != nil {
			return err
		}
		changed = out.Changed
	}
	if len(matters) > 0 {
		if c.api != "" {
			var out updateReply
			in := map[string]any{"resolve_matters": matters, "actor": os.Getenv("LACIA_ACTOR")}
			if err := c.api.call(http.MethodPost, "/api/tasks/"+url.PathEscape(id), in, &out); err != nil {
				return err
			}
			changed = changed || out.Changed
		} else {
			_, resolved, err := c.store.ResolveRoutineMatters(id, matters, c.actor)
			if err != nil {
				return err
			}
			changed = changed || resolved
		}
	}
	if changed {
		fmt.Println("指定した用件の解決を記録しました。")
	} else {
		fmt.Println("指定した用件の解決は、すでに記録されています。")
	}
	return nil
}

func (c *taskCommand) listRoutineMatters(id string) error {
	var detail task.Detail
	var err error
	if c.api != "" {
		err = c.api.readTask("/api/tasks/"+url.PathEscape(id)+"?detail=1", &detail)
	} else if t, getErr := c.store.Get(id); getErr != nil {
		err = getErr
	} else {
		detail, err = c.store.Detail(t)
	}
	// A routine whose matters are followed in its receipts need not have a
	// task of its own.
	noTask := errors.Is(err, task.ErrNotFound) || notFound(err)
	if err != nil && !(noTask && c.api != "") {
		return err
	}
	if !noTask && !detail.Routine {
		return errors.New("定期タスクのIDを指定してください")
	}
	var receipts []routineReceipt
	if c.api != "" {
		// A server older than this command has no list of receipts; then
		// the task alone is shown.
		if err := c.api.readTask("/api/routines/"+url.PathEscape(id)+"/receipts", &receipts); err != nil && !(notFound(err) && !noTask) {
			return err
		}
	}
	for _, matter := range detail.RoutineMatters {
		fmt.Printf("%s  %s  %s\n", matter.Token, matter.Key, matter.Text)
	}
	for _, receipt := range receipts {
		fmt.Printf("%s  受付%d  %s\n", receipt.Token, receipt.Sequence, receipt.Text)
	}
	if len(detail.RoutineMatters)+len(receipts) == 0 {
		fmt.Println("実行から見つかった用件はありません。")
	}
	return nil
}

func notFound(err error) bool {
	var status *apiStatusError
	return errors.As(err, &status) && status.code == http.StatusNotFound
}
