package main

import (
	"errors"
	"fmt"
	"net/url"
	"os"

	"github.com/imos/lacia/internal/task"
)

func (c *taskCommand) routineMatters() error {
	if err := c.need(1, "定期タスクのID"); err != nil {
		return err
	}
	id := c.positional[0]
	apiPath := "/api/tasks/" + url.PathEscape(id)
	if len(c.positional) == 1 {
		var detail task.Detail
		var err error
		if c.api != "" {
			err = c.api.readTask(apiPath+"?detail=1", &detail)
		} else if t, getErr := c.store.Get(id); getErr != nil {
			err = getErr
		} else {
			detail, err = c.store.Detail(t)
		}
		if err != nil {
			return err
		}
		if !detail.Routine {
			return errors.New("定期タスクのIDを指定してください")
		}
		for _, matter := range detail.RoutineMatters {
			fmt.Printf("%s  %s  %s\n", matter.Token, matter.Key, matter.Text)
		}
		if len(detail.RoutineMatters) == 0 {
			fmt.Println("実行から見つかった用件はありません。")
		}
		return nil
	}
	var changed bool
	if c.api != "" {
		var out updateReply
		in := map[string]any{"resolve_matters": c.positional[1:], "actor": os.Getenv("LACIA_ACTOR")}
		if err := c.api.call("POST", apiPath, in, &out); err != nil {
			return err
		}
		changed = out.Changed
	} else {
		var err error
		_, changed, err = c.store.ResolveRoutineMatters(id, c.positional[1:], c.actor)
		if err != nil {
			return err
		}
	}
	if changed {
		fmt.Println("指定した用件の解決を記録しました。")
	} else {
		fmt.Println("指定した用件の解決は、すでに記録されています。")
	}
	return nil
}
