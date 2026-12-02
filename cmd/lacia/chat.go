package main

import (
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"github.com/imos/lacia-system/internal/request"
	"github.com/imos/lacia-system/internal/task"
)

// runChat prints what was said in the chat on the owner's pages. A
// conversation that was compacted reads back from here.
func runChat(args []string) error {
	fs := commandFlags("chat")
	before := fs.String("before", "", "この日時より前を読みます（例: 2026-11-29T18:00:00+09:00）")
	limit := fs.Int("limit", 20, "読む件数（200まで）")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return errors.New("lacia chatは読むだけです。話しかけるときは、Webのチャットを使ってください")
	}
	if apiBase() == "" {
		return errors.New(apiAddressHelp)
	}
	query := url.Values{"limit": {strconv.Itoa(*limit)}}
	if *before != "" {
		query.Set("before", *before)
	}
	var entries []request.Utterance
	if err := apiCall("GET", "/api/chat?"+query.Encode(), nil, &entries); err != nil {
		return err
	}
	if len(entries) == 0 {
		fmt.Println("チャットのやり取りはありません。")
	}
	for _, u := range entries {
		who := task.OwnerName
		if u.Lacia {
			who = "レイシア"
		}
		line := u.At.In(commandLocation()).Format("2006-01-02 15:04") + " " + who
		if u.TaskID != "" {
			line += "（" + u.TaskID + "）"
		}
		fmt.Printf("%s  %s\n  %s\n", line, u.RequestID, strings.ReplaceAll(u.Text, "\n", "\n  "))
	}
	return nil
}
