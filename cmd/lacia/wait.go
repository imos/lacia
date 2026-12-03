package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/imos/lacia-system/internal/agent"
	"github.com/imos/lacia-system/internal/effect/program"
	"github.com/imos/lacia-system/internal/handover"
	"github.com/imos/lacia-system/internal/request"
	"github.com/imos/lacia-system/internal/schedule"
	"github.com/imos/lacia-system/internal/task"
	"github.com/imos/lacia-system/internal/wait"
)

const waitUsage = `使い方:
  lacia wait add --task ID (--job <context>/<名前空間>/<Job名> | --file <context>/<名前空間>/<Pod>:<パス>)
                 [--progress <context>/<名前空間>/<Pod>:<ディレクトリー> [--wake-on <正規表現>] [--progress-after <名前>]]
                 --by <期限> [--next <宛先|owner|none>] <終わったらすること>
  lacia wait list [--task ID] [--all]
  lacia wait show <待ちか申し送りのID>
  lacia wait ack <待ちか申し送りのID>       受け取ったことを知らせます。仕事の引き継ぎでは、受け手の会話を特定できれば、その会話が担当になります。
  lacia wait cancel <待ちか申し送りのID>

期限は、いまから待つ時間（6h、90mなど）か、日時（2026-11-19 06:00など）で指定します。
--fileでは、処理が最後に書くファイルを終了の印にします。先頭の空白や改行を除いてfailで始まると、英字の大小を問わず失敗と判断します。
終了の印がもうあるときや、Jobがもう終わっているときは、登録を断ります。待たずに、いま続きを進めてください。

--progressでは、処理が途中の段階ごとに知らせのファイルを置くディレクトリーを、あわせて見守ります。
新しい知らせは、名前の順（文字コード順）に、1行目をタスクの履歴に1行ずつ残すだけで、会話は起こしません。
会話を起こすのは、--jobか--fileの対象が終わったときと、知らせの1行目がfailで始まるとき、
--wake-onの正規表現（Goの書き方）が知らせの1行目に当たったときです。
.で始まる名前と、.tmpや~で終わる名前のファイルは、書きかけとみなして読みません。
--progress-afterに、最後に読んだ知らせの名前を書くと、それより後の知らせを漏らさず履歴に残します。
省くと、登録したときにある知らせを、読んだものとして扱います。
1つのタスクで、待ちの続きとして会話を起こすのは、1時間に6回までです。超えると、続きは起こさずに、タスクを「確認待ち」にします。

--nextを省くと、登録した会話と同じ場所、同じ種類の会話に続きを届けます。登録した会話を特定できなければ、続きの会話は始めず、終了待ちの結果が出た時点で外部待ちのタスクを「確認待ち」にします。--next noneを指定したときも同じです。`

// waitFlags are shared by `wait add` and `job run`.
type waitFlags struct {
	task, by, next *string
}

func addWaitFlags(fs *flag.FlagSet) waitFlags {
	return waitFlags{
		task: fs.String("task", "", "終了待ちを登録するタスクのID"),
		by:   fs.String("by", "", "処理の終了を待つ期限（6h、2026-11-19 06:00など）"),
		next: fs.String("next", "", "続きを届ける宛先（例: local-codex）。ownerを指定すると、登録した会話と同じ場所、同じ種類の会話に届けます。続きの会話を始めないときはnoneを指定します"),
	}
}

// readThen is the text after the flags, or standard input for "-".
func readThen(args []string) (string, error) {
	text := strings.Join(args, " ")
	if text == "-" {
		data, err := os.ReadFile("/dev/stdin")
		if err != nil {
			return "", err
		}
		text = string(data)
	}
	return strings.TrimSpace(text), nil
}

func registerWait(in map[string]any) error {
	var out struct {
		Wait  wait.Wait `json:"wait"`
		Added bool      `json:"added"`
	}
	if err := apiCall("POST", "/api/waits", in, &out); err != nil {
		return err
	}
	w := out.Wait
	if !out.Added {
		fmt.Printf("同じ対象の終了待ち（%s）がすでにあります。\n", w.ID)
		return nil
	}
	fmt.Printf("%sの終了を待ちます。待ちのIDは%s、期限は%sです。\n", w.Target(), w.ID, task.FormatWhenIn(w.By, commandLocation()))
	fmt.Printf("タスク%sは「外部待ち」です。この会話で待ち続ける必要はありません。\n", w.TaskID)
	if p := w.Progress; p != nil {
		fmt.Printf("途中の知らせは、%sから読み、タスクの履歴に残します。", p.Target())
		if p.Last != "" {
			fmt.Printf("%sまでは読んだものとして扱います。", p.Last)
		}
		fmt.Print("知らせの1行目がfailで始まるとき")
		if p.WakeOn != "" {
			fmt.Printf("と、%sに当たるとき", p.WakeOn)
		}
		fmt.Println("だけ、終わる前でも続きを起こします。")
	}
	switch w.Next {
	case wait.NextNone:
		fmt.Printf("処理の終了を確かめたとき、対象が見つからなくなったとき、期限を過ぎたときは、外部待ちのタスク%sを「確認待ち」にします。続きの会話は始めません。\n", w.TaskID)
	default:
		fmt.Printf("処理の終了を確かめたら、%sの会話に続きを依頼します。対象が見つからなくなったとき、期限までに終了を確かめられなかったとき、宛先から受け取りの知らせがないときは、外部待ちのタスク%sを「確認待ち」にします。\n", w.Next, w.TaskID)
	}
	return nil
}

func runWait(args []string) error {
	if len(args) == 0 {
		return errors.New(waitUsage)
	}
	if apiBase() == "" {
		return errors.New(apiAddressHelp)
	}
	switch args[0] {
	case "add":
		return runWaitAdd(args[1:])
	case "list":
		fs := commandFlags("wait list")
		taskID := fs.String("task", "", "表示する待ちと申し送りを、このタスクに絞ります")
		all := fs.Bool("all", false, "終わった待ちと申し送りも表示します")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		path := "/api/waits?task=" + *taskID
		if *all {
			path += "&all=1"
		}
		var waits []wait.Wait
		if err := apiCall("GET", path, nil, &waits); err != nil {
			var status *apiStatusError
			if !errors.As(err, &status) || status.code != 404 {
				return err
			}
		}
		var handovers []handover.Handover
		if err := apiCall("GET", strings.Replace(path, "/api/waits", "/api/handovers", 1), nil, &handovers); err != nil {
			return err
		}
		fmt.Println("待ち:")
		if len(waits) == 0 {
			fmt.Println("待っているものはありません。")
		}
		for _, w := range waits {
			printWait(w, false)
		}
		fmt.Println("申し送り:")
		if len(handovers) == 0 {
			fmt.Println("申し送りはありません。")
		}
		for _, h := range handovers {
			printHandover(h, false)
		}
		return nil
	case "show", "ack", "cancel":
		if len(args) != 2 {
			return errors.New(waitUsage)
		}
		path := "/api/waits/" + args[1]
		if strings.HasPrefix(args[1], "H") {
			path = "/api/handovers/" + args[1]
		}
		if args[0] == "show" && !strings.HasPrefix(args[1], "H") {
			var raw json.RawMessage
			if err := apiCall("GET", path, nil, &raw); err != nil {
				return err
			}
			var w wait.Wait
			if err := json.Unmarshal(raw, &w); err != nil {
				return err
			}
			if strings.HasPrefix(w.ID, "H") {
				var h handover.Handover
				if err := json.Unmarshal(raw, &h); err != nil {
					return err
				}
				printHandover(h, true)
				return nil
			}
			printWait(w, true)
			if w.HandoverID != "" {
				var h handover.Handover
				if err := apiCall("GET", "/api/handovers/"+w.HandoverID, nil, &h); err != nil {
					return err
				}
				printHandover(h, true)
			}
			return nil
		}
		var h handover.Handover
		method := "GET"
		var in any
		if args[0] != "show" {
			method = "PATCH"
			body := map[string]any{args[0]: true}
			if args[0] == "ack" && args[1] == os.Getenv("LACIA_HANDOVER") {
				body["attempt"] = os.Getenv("LACIA_HANDOVER_ATTEMPT")
			}
			in = body
		}
		err := apiCall(method, path, in, &h)
		if args[0] == "ack" && err != nil {
			var status *apiStatusError
			if !errors.As(err, &status) || status.code >= 500 {
				// Only acknowledgement can safely be repeated by this caller.
				h = handover.Handover{}
				err = apiCall(method, path, in, &h)
			}
		}
		if err != nil {
			return err
		}
		switch args[0] {
		case "ack":
			if h.Acked.IsZero() {
				return fmt.Errorf("%sは、まだ受け取れないか、取り消されています", args[1])
			}
			fmt.Printf("申し送り%sの受け取りを記録しました。\n", h.ID)
		case "cancel":
			fmt.Printf("%sを取り消しました。タスクの状態は変えていません。\n", args[1])
		}
		if args[0] != "cancel" {
			printHandover(h, true)
		}
		return nil
	}
	return errors.New(waitUsage)
}

// runWaitAdd registers a wait after checking that its target has not
// ended, and reads where the progress notices stand.
func runWaitAdd(args []string) error {
	fs := commandFlags("wait add")
	common := addWaitFlags(fs)
	job := fs.String("job", "", "待つJob（<context>/<名前空間>/<Job名>）")
	file := fs.String("file", "", "処理の終了を知らせるファイル（<context>/<名前空間>/<Pod>:<パス>）")
	progress := fs.String("progress", "", "途中の知らせを置くディレクトリー（<context>/<名前空間>/<Pod>:<ディレクトリー>）。知らせは履歴に残すだけで、会話は起こしません")
	wakeOn := fs.String("wake-on", "", "途中の知らせのうち、1行目がこの正規表現に当たるものでは、続きの会話を起こします（--progressのとき）")
	after := fs.String("progress-after", "", "最後に読んだ途中の知らせの名前。これより後の知らせを履歴に残します（--progressのとき）")
	kubectl := fs.String("kubectl", "kubectl", "登録の前に対象を確かめるkubectlのコマンド")
	if err := fs.Parse(args); err != nil {
		return err
	}
	then, err := readThen(fs.Args())
	if err != nil {
		return err
	}
	in := map[string]any{"task": *common.task, "by": *common.by, "next": *common.next, "then": then}
	switch {
	case (*job == "") == (*file == ""):
		return errors.New("--jobと--fileのどちらか1つを指定してください")
	case *job != "":
		parts := strings.SplitN(*job, "/", 3)
		if len(parts) != 3 {
			return errors.New("--jobは、<context>/<名前空間>/<Job名> の形で書いてください")
		}
		in["kind"], in["context"], in["namespace"], in["name"] = wait.Job, parts[0], parts[1], parts[2]
	default:
		target, path, ok := strings.Cut(*file, ":")
		parts := strings.SplitN(target, "/", 3)
		if !ok || len(parts) != 3 {
			return errors.New("--fileは、<context>/<名前空間>/<Pod>:<パス> の形で書いてください。Podはdeploy/<名前> でも書けます")
		}
		in["kind"], in["context"], in["namespace"], in["name"], in["path"] = wait.File, parts[0], parts[1], parts[2], path
	}
	if *progress == "" && (*wakeOn != "" || *after != "") {
		return errors.New("--wake-onと--progress-afterは、--progressと一緒に使ってください")
	}
	watcher := &agent.Watcher{Kubectl: *kubectl, Exec: waitKubectl}
	target := wait.Wait{Kind: in["kind"].(string), Context: in["context"].(string), Namespace: in["namespace"].(string), Name: in["name"].(string)}
	if path, ok := in["path"].(string); ok {
		target.Path = path
	}
	if err := refuseEnded(watcher, target); err != nil {
		return err
	}
	if *progress != "" {
		where, dir, ok := strings.Cut(*progress, ":")
		parts := strings.SplitN(where, "/", 3)
		if !ok || len(parts) != 3 {
			return errors.New("--progressは、<context>/<名前空間>/<Pod>:<ディレクトリー> の形で書いてください。Podはdeploy/<名前> でも書けます")
		}
		p := wait.Progress{Context: parts[0], Namespace: parts[1], Name: parts[2], Dir: dir, WakeOn: *wakeOn, Last: *after}
		if p.Last == "" {
			// What is there already counts as read; the conversation
			// registering the wait has just looked at it.
			names, err := watcher.ListNotices(context.Background(), p)
			if err != nil {
				return fmt.Errorf("途中の知らせのディレクトリーを確かめられませんでした: %w\n最後に読んだ知らせの名前を--progress-afterで指定すれば、確かめずに登録できます", err)
			}
			for _, name := range p.New(names, 0) {
				p.Last = name
			}
		}
		in["progress"] = p
	}
	return registerWait(in)
}

func printWait(w wait.Wait, full bool) {
	line := fmt.Sprintf("%s  %s  %s  ", w.ID, w.TaskID, w.Target())
	if w.State == wait.Waiting {
		line += w.SeenLabel()
		if !w.SeenAt.IsZero() {
			line += "（" + w.SeenAt.In(commandLocation()).Format("01-02 15:04") + " 時点）"
		}
		line += "。期限は" + task.FormatWhenIn(w.By, commandLocation()) + "です。"
	} else {
		line += w.OutcomeIn(commandLocation())
	}
	fmt.Println(line)
	if full {
		if w.Detail != "" {
			fmt.Println("  見えたこと: " + w.Detail)
		}
		if p := w.Progress; p != nil {
			line := "  途中の知らせ: " + p.Target() + "。"
			if p.Count > 0 {
				line += fmt.Sprintf("この待ちで%d件を履歴に残しました。", p.Count)
			}
			if p.Last != "" {
				line += "最後に読んだのは" + p.Last + "です。"
			}
			if p.WakeOn != "" {
				line += "続きを起こす条件は" + p.WakeOn + "です。"
			}
			fmt.Println(line)
		}
		if !w.Limited.IsZero() {
			fmt.Println("  1時間に起こせる続きの数を超えたため、続きは起こさずに、タスクを確認待ちにしました。")
		}
		fmt.Printf("  登録した会話: %s（%s）　続きを届ける宛先: %s\n", w.From, w.Created.In(commandLocation()).Format("2006-01-02 15:04"), w.Next)
		if w.Then != "" {
			fmt.Println("  終わったらすること: " + strings.ReplaceAll(w.Then, "\n", "\n    "))
		}
	}
}

func printHandover(h handover.Handover, full bool) {
	fmt.Printf("%s  %s  %s  %s\n", h.ID, h.TaskID, h.Target(), h.StatusText())
	if !full {
		return
	}
	fmt.Printf("  登録した会話: %s（%s）　届ける宛先: %s\n", h.From, h.Created.In(commandLocation()).Format("2006-01-02 15:04"), h.DestinationLabel())
	if h.IsNotice() {
		fmt.Println("  調整の連絡です。")
	}
	if h.WaitID != "" {
		fmt.Println("  元の待ち: " + h.WaitID)
	}
	if h.Via != "" {
		fmt.Println("  届け方の記録: " + h.Via)
	}
	if len(h.Tried) > 0 {
		var tried []string
		for _, t := range h.Tried {
			tried = append(tried, t.Text())
		}
		fmt.Println("  先に届けた会話: " + strings.Join(tried, "、"))
	}
	if action := h.RequestedAction(); action != "" {
		fmt.Println("  お願いすること: " + action)
	}
	if h.Then != "" {
		fmt.Println("  依頼: " + strings.ReplaceAll(h.Then, "\n", "\n    "))
	}
}

const tellUsage = `使い方:
  lacia tell --task ID [--to <宛先>] [--notice | --owner-action <必要な操作>] <依頼の文章|->
  lacia tell --request <チャットの依頼ID> --to <宛先> [--profile <実行プロファイル>] <頼むこと|->
  lacia tell --request <チャットの依頼ID> --after-child <会話ID> --task <タスクID> --to <宛先> --profile <実行プロファイル> <頼むこと|->
  lacia tell --run-reserved --request <終了通知のID>
  lacia tell --cancel-reserved --request <取り消しを頼んだWeb発言のID> --task <タスクID> --id <予約ID>

--toにはlocal-claudeのように、宛先の場所と会話の種類を指定します。
登録済みの端末のCodexに仕事を引き継ぐときは、専用の会話を始めます。
この端末で動いている会話を指名するときは、--to "local-codex 22"や--to "local-claude 7"のように指定します。
--noticeを付けると、調整の連絡を届け、タスクの担当と状態を保ちます。
サーバーを宛先にすると、サーバーが指定した種類の会話を起動します。
--toを省くか、番号のない名前や種類だけを書くと、タスクを受け持つ会話か、進めている会話に届けます。
その会話がないときは、Claude CodeからはCodexに、CodexからはClaude Codeに送ります。
相手はlacia wait ackで受け取りを知らせます。サーバーがその会話を特定できれば、タスクの担当が替わります。
動いている会話へ届けて3分たっても知らせがなければ、受け持つ会話、担当、
最近そのタスクを扱った会話の順に届け直し、候補がなくなったら新しい会話を始めます。
20分たっても知らせがなければ、受け取りの遅れを記録します。
受け取りが遅れたときに確認待ちに出す操作があれば、--owner-actionにその操作を書いてください。

--requestは、Webのチャットの発言から、登録済みの端末に頼むときに使います。
サーバーが、発言の原文と直前のやり取りを添えて、端末で新しい会話を始めます。
返事は、窓口へのお知らせとして届きます。24時間たっても始まらなければ見送ります。
端末に登録した実行プロファイルを使うときは、--profileにその名前を指定します。`

// runTell hands a request to the named conversation.
// The task's record stays the only thing the two conversations share: the
// request is stored with the task, and the receiver acknowledges it there.
func runTell(args []string) error {
	if apiBase() == "" {
		return errors.New(apiAddressHelp)
	}
	fs := commandFlags("tell")
	taskID := fs.String("task", "", "依頼の対象のタスクのID")
	to := fs.String("to", "", "届ける宛先（例: local-claude）。省くと、タスクを受け持つ会話か進めている会話、それもなければ、Claude Codeの会話からはCodex、Codexの会話からはClaude Codeを選びます")
	requestID := fs.String("request", "", "Webのチャットの依頼ID。登録済みの端末に頼むときに指定します")
	profile := fs.String("profile", "", "端末に登録した実行プロファイル（--requestのとき）")
	id := fs.String("id", "", "送り直すときに、前と同じものを指定します（--requestのとき）")
	ownerAction := fs.String("owner-action", "", "受け取りが遅れたときに確認待ちに出す操作")
	notice := fs.Bool("notice", false, "担当を替えず、調整の連絡を届けます")
	child := fs.String("after-child", "", "このWebの発言から始めた調査担当の会話ID")
	runReserved := fs.Bool("run-reserved", false, "調査担当の終了通知から、予約した引き継ぎを届けます")
	cancelReserved := fs.Bool("cancel-reserved", false, "本人確認済みのWeb発言から、まだ始まっていない引き継ぎを取り消します")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *runReserved || *cancelReserved {
		if *requestID == "" || *to != "" || *profile != "" || *child != "" || *ownerAction != "" || *notice || fs.NArg() != 0 ||
			*runReserved && (*cancelReserved || *taskID != "" || *id != "") || *cancelReserved && (*taskID == "" || *id == "") {
			return errors.New(tellUsage)
		}
		if *cancelReserved {
			return tellReservation("cancel", map[string]string{"id": *id, "request": *requestID, "task": *taskID})
		}
		return tellReservation("release", map[string]string{"request": *requestID})
	}
	text := strings.Join(fs.Args(), " ")
	if text == "" {
		return errors.New(tellUsage)
	}
	text, err := readThen(fs.Args())
	if err != nil {
		return err
	}
	if *child != "" {
		if *requestID == "" || *taskID == "" || *to == "" || *profile == "" || *notice || *ownerAction != "" {
			return errors.New(tellUsage)
		}
		if *id == "" {
			*id = "tell-" + request.NewToken()
		}
		return tellReservation("reserve", map[string]string{"id": *id, "request": *requestID, "task": *taskID,
			"to": *to, "profile": *profile, "child": *child, "text": text})
	}
	if *requestID != "" {
		if *to == "" || *taskID != "" || *ownerAction != "" || *notice {
			return errors.New("--requestには--toで宛先を指定してください。--task、--owner-action、--noticeは一緒に使えません")
		}
		return tellDevice(*id, *requestID, *to, *profile, text)
	}
	if *profile != "" || *id != "" {
		return errors.New("--profileと--idは、--requestと一緒に使ってください")
	}
	var out struct {
		Handover handover.Handover `json:"handover"`
	}
	body := map[string]string{"task": *taskID, "next": *to, "then": text, "owner_action": *ownerAction}
	if *notice {
		if *ownerAction != "" {
			return errors.New("--noticeと--owner-actionは一緒に使えません")
		}
		body["kind"] = handover.KindNotice
	}
	if err := apiCall("POST", "/api/handovers", body, &out); err != nil {
		return err
	}
	w := out.Handover
	fmt.Printf("申し送り%sを預かりました。宛先は%sです。\n", w.ID, w.DestinationLabel())
	fmt.Printf("lacia wait show %sで、申し送りの状況と、だれが受け取りを知らせたかを確かめられます。\n", w.ID)
	fmt.Println("20分たっても受け取りの知らせがなければ、遅れを記録します。")
	return nil
}

func tellReservation(action string, body map[string]string) error {
	var out struct{ ID, To, Status, Label string }
	if err := apiCall("POST", "/api/chat/tells/"+action, body, &out); err != nil {
		if action == "reserve" {
			var status *apiStatusError
			if !errors.As(err, &status) {
				return fmt.Errorf("%w\n登録できたか分からないときは、--id %sを付けて同じ予約を確かめてください", err, body["id"])
			}
		}
		return err
	}
	fmt.Printf("引き継ぎ%s（%s）は「%s」です。\n", out.ID, out.To, out.Label)
	if out.Status == schedule.Reserved {
		fmt.Println("予約から30分以内に、調査担当の終了通知への対応中に引き継ぎを届けます。")
	}
	return nil
}

// tellDevice hands a request from the chat on to a registered device. The id
// is made before the first attempt, as for lacia ask.
func tellDevice(id, requestID, to, profile, text string) error {
	if id == "" {
		id = "tell-" + request.NewToken()
	}
	var out struct {
		ID, To    string
		Connected bool
	}
	if err := apiCall("POST", "/api/chat/tells", map[string]string{"id": id, "request": requestID, "to": to, "profile": profile, "text": text}, &out); err != nil {
		var status *apiStatusError
		if errors.As(err, &status) {
			return err
		}
		return fmt.Errorf("%w\n届いたかどうか分からないときは、--id %sを付けて同じ内容を送り直してください。同じIDの依頼は1件として受け付けます", err, id)
	}
	fmt.Printf("%sに頼みました（%s）。結果は、この依頼の続きのお知らせとして届きます。待たずに、頼んだことを伝えてください。\n", out.To, out.ID)
	if !out.Connected {
		fmt.Println("端末はいまつながっていないか、認証を待っています。つながりしだい始めます。24時間たっても始まらなければ見送って、お知らせします。")
	}
	return nil
}

const jobUsage = `使い方:
  lacia job run --task ID --context <context> [-n <名前空間>] -f <Job の YAML>
                --by <期限> [--next <宛先|owner|none>] <終わったらすること>

kubectl applyでJobを投入して、その終了待ちを登録します。YAMLには、Jobを1つだけ書きます。`

// runJob submits a Job and registers the wait for it in one step, so that
// a job is never running without anybody set to notice its end.
func runJob(args []string) error {
	if len(args) == 0 || args[0] != "run" {
		return errors.New(jobUsage)
	}
	if apiBase() == "" {
		return errors.New(apiAddressHelp)
	}
	fs := commandFlags("job run")
	common := addWaitFlags(fs)
	kubeContext := fs.String("context", "", "kubectlのコンテキスト")
	var namespace, file string
	fs.StringVar(&namespace, "n", "", "Jobの名前空間（省くとYAMLの指定、それもなければコンテキストのデフォルトの値を使います）")
	fs.StringVar(&namespace, "namespace", "", "名前空間")
	fs.StringVar(&file, "f", "", "JobのYAML")
	kubectl := fs.String("kubectl", "kubectl", "kubectlのコマンド")
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	then, err := readThen(fs.Args())
	if err != nil {
		return err
	}
	switch {
	case *common.task == "" || *kubeContext == "" || file == "" || *common.by == "":
		return errors.New(jobUsage)
	case *common.next != wait.NextNone && then == "":
		return errors.New("終わったら何をするのかを、最後に文章で書いてください")
	}
	// Refuse before submitting what could not be registered afterwards.
	var t task.Task
	if err := apiCall("GET", "/api/tasks/"+*common.task, nil, &t); err != nil {
		return err
	}
	if t.Status.Closed() {
		return fmt.Errorf("タスク%sはすでに完了したか、取りやめになっています", t.ID)
	}
	var destination struct{ Next string }
	if err := apiCall("GET", "/api/wait-destination?next="+url.QueryEscape(*common.next), nil, &destination); err != nil {
		return err
	}
	base := []string{"--context", *kubeContext}
	if namespace != "" {
		base = append(base, "-n", namespace)
	}
	// A client-side dry run shows what the file holds without submitting.
	jobs, err := kubectlJobs(*kubectl, append(base, "apply", "--dry-run=client", "-f", file, "-o", "json"))
	if err != nil {
		return err
	}
	if len(jobs) != 1 {
		return fmt.Errorf("%sには、Jobが%d個あります。Jobを1つだけ書いたYAMLを指定するか、kubectlで投入してからlacia wait addで登録してください", file, len(jobs))
	}
	jobs, err = kubectlJobs(*kubectl, append(base, "apply", "-f", file, "-o", "json"))
	if err != nil {
		return err
	}
	if len(jobs) != 1 || jobs[0].Namespace == "" {
		return fmt.Errorf("投入はしましたが、Jobの名前を読み取れませんでした。lacia wait add --task %s --job ...で、終了待ちを登録してください", t.ID)
	}
	job := jobs[0]
	fmt.Printf("%sの%sに、Job %sを投入しました。\n", *kubeContext, job.Namespace, job.Name)
	err = registerWait(map[string]any{"task": t.ID, "kind": wait.Job, "context": *kubeContext, "namespace": job.Namespace, "name": job.Name, "by": *common.by, "next": destination.Next, "then": then})
	if err != nil {
		return fmt.Errorf("Jobは投入しましたが、終了待ちを登録できませんでした: %w\nlacia wait add --task %s --job %s/%s/%s ...で登録し直してください", err, t.ID, *kubeContext, job.Namespace, job.Name)
	}
	return nil
}

// waitKubectl runs kubectl for wait add. Replaced in tests.
var waitKubectl = func(ctx context.Context, p program.Program, args ...string) (string, string, int, error) {
	cmd := p.Command(ctx, args...)
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	err := cmd.Run()
	if code, ok := program.ExitCode(err); ok {
		return out.String(), errOut.String(), code, nil
	}
	return out.String(), errOut.String(), 0, err
}

// refuseEnded refuses a wait whose target has already ended: the wait
// would only start a conversation for what can be done now. When the
// target cannot be seen, as without kubectl, the wait is registered.
func refuseEnded(watcher *agent.Watcher, target wait.Wait) error {
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	seen, detail := watcher.Look(ctx, target)
	if seen != wait.Succeeded && seen != wait.Failed {
		return nil
	}
	what := "Jobは、もう終わっています"
	if target.Kind == wait.File {
		what = "終了の印のファイルが、もうあります"
	}
	if detail != "" {
		what += "（" + detail + "）"
	}
	return errors.New(what + "。待ちは登録しませんでした。待たずに、いま続きを進めてください。次の段を待つときは、次の終了の印を指定してください")
}

type jobRef struct{ Name, Namespace string }

func kubectlJobs(kubectl string, args []string) ([]jobRef, error) {
	cmd := program.Kubectl(kubectl).Command(context.Background(), args...)
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("kubectl %sが失敗しました: %s", strings.Join(args, " "), strings.TrimSpace(errOut.String()))
	}
	type object struct {
		Kind     string `json:"kind"`
		Metadata struct {
			Name      string `json:"name"`
			Namespace string `json:"namespace"`
		} `json:"metadata"`
		Items []json.RawMessage `json:"items"`
	}
	var refs []jobRef
	var visit func(raw []byte) error
	visit = func(raw []byte) error {
		var o object
		if err := json.Unmarshal(raw, &o); err != nil {
			return errors.New("kubectlの出力を読めませんでした")
		}
		if o.Kind == "Job" {
			refs = append(refs, jobRef{o.Metadata.Name, o.Metadata.Namespace})
		}
		for _, item := range o.Items {
			if err := visit(item); err != nil {
				return err
			}
		}
		return nil
	}
	// Several documents in one file come back as several JSON values.
	dec := json.NewDecoder(&out)
	for dec.More() {
		var raw json.RawMessage
		if err := dec.Decode(&raw); err != nil {
			return nil, errors.New("kubectlの出力を読めませんでした")
		}
		if err := visit(raw); err != nil {
			return nil, err
		}
	}
	return refs, nil
}
