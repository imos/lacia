package main

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/imos/lacia-system/internal/request"
)

// runAsk sends a request to the server. The id is made here, before the
// first attempt, so that sending again after a lost reply cannot create a
// second request.
func runAsk(args []string) error {
	fs := commandFlags("ask")
	resume := fs.String("resume", "", "再開する依頼のID。窓口が持ち主から直接受け付けたタスクの依頼で、状態が「結果不明」か「失敗」のときに使えます")
	taskID := fs.String("task", "", "対象のタスクのID")
	area := fs.String("area", "", "この依頼でタスクを作るときの領域")
	source := fs.String("source", "コマンド", "どこからの依頼か")
	id := fs.String("id", "", "依頼のID（送り直すときに同じものを指定します）")
	wait := fs.Bool("wait", false, "返事が届くまで待ちます")
	limit := fs.Duration("timeout", 0, "--waitで待つ長さの上限（30mなど）。過ぎると、依頼はそのまま残して待つのをやめます。省くと上限なしです")
	keepStatus := fs.Bool("keep-status", false, "記録だけを直すときに、指定したタスクの状態を保ちます")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *resume != "" && (*taskID != "" || *area != "" || *keepStatus || len(fs.Args()) > 0) {
		return errors.New("--resumeと一緒に、依頼の文章、--task、--area、--keep-statusは指定できません")
	}
	if *keepStatus && *taskID == "" {
		return errors.New("--keep-statusには--taskで既存のタスクを指定してください")
	}
	text := strings.Join(fs.Args(), " ")
	if *resume == "" && (text == "-" || text == "") {
		data, err := os.ReadFile("/dev/stdin")
		if err != nil {
			return err
		}
		text = string(data)
	}
	if apiBase() == "" {
		return errors.New(apiAddressHelp)
	}
	if *id == "" {
		buf := make([]byte, 8)
		rand.Read(buf)
		*id = "ask-" + hex.EncodeToString(buf)
	}
	policy := ""
	if *keepStatus {
		policy = request.KeepStatus
	}
	var saved request.Request
	if err := apiCall("POST", "/api/requests", map[string]string{"id": *id, "text": text, "task": *taskID, "area": *area, "source": *source, "status_policy": policy, "resume": *resume}, &saved); err != nil {
		var status *apiStatusError
		if errors.As(err, &status) && status.code == http.StatusBadRequest {
			return err
		}
		return fmt.Errorf("%w\n届いたかどうか分からないときは、--id %sを付けて同じ内容を送り直してください。同じIDの依頼は1件として受け付けます", err, *id)
	}
	receipt := fmt.Sprintf("依頼%sを受け付けました。", saved.ID)
	if saved.TaskID != "" {
		receipt += fmt.Sprintf("タスクは%sです。", saved.TaskID)
	}
	fmt.Fprintln(os.Stderr, receipt)
	if !*wait {
		return nil
	}
	if err := waitForReply(&saved, *limit, os.Stderr); err != nil {
		return err
	}
	if saved.Reply != "" {
		fmt.Println(saved.Reply)
	}
	if saved.Status != request.Done {
		return fmt.Errorf("依頼は「%s」で終わりました。%s", saved.StatusLabel(), saved.Error)
	}
	return nil
}

// waitForReply polls until the request leaves the queue. It reports each
// change of status and, every few minutes, that it is still waiting, so a
// caller watching the output can tell waiting from being stuck.
func waitForReply(saved *request.Request, limit time.Duration, progress io.Writer) error {
	const poll, every = 2 * time.Second, 5 * time.Minute
	// Wall-clock time, so a Mac that slept counts the sleep toward the limit.
	start := time.Now().Round(0)
	last, told := saved.Status, start
	for saved.Status == request.Queued || saved.Status == request.Running {
		waited := time.Since(start)
		if limit > 0 && waited >= limit {
			return fmt.Errorf("依頼%sは、%s待っても「%s」のままなので、待つのをやめました。依頼は取り消していません。続けて待つときは、同じ文章と--id %s --waitを付けて、もう1度実行します", saved.ID, limit, saved.StatusLabel(), saved.ID)
		}
		step := poll
		if limit > 0 && limit-waited < step {
			step = limit - waited
		}
		time.Sleep(step)
		if err := apiCall("GET", "/api/requests/"+saved.ID, nil, saved); err != nil {
			return fmt.Errorf("依頼%sの状態を読めませんでした。%w", saved.ID, err)
		}
		if saved.Status != last || time.Since(told) >= every {
			fmt.Fprintf(progress, "依頼%sは「%s」です（%d分たちました）。\n", saved.ID, saved.StatusLabel(), int(time.Since(start).Minutes()))
			last, told = saved.Status, time.Now().Round(0)
		}
	}
	return nil
}
