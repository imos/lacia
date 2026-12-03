package handover

import (
	"fmt"
	"strings"
)

// FailureNoticeHeading marks a one-way notification sent back to the sender.
const FailureNoticeHeading = "送り手への配達失敗のお知らせです。"

// QueueMessage is what a running conversation is told. It is short: the
// conversation reads the rest with `lacia wait show`. The receipt comes
// first, because after three minutes without one the message goes to
// another conversation, and only the first to acknowledge may act on it.
func QueueMessage(item Handover, owner string) string {
	if item.FailureFor != "" {
		return item.Then
	}
	kind := "申し送り"
	if item.IsNotice() {
		kind = "連絡"
	}
	return fmt.Sprintf("タスク%sについて、%sから%s（%s）が届きました。最初に`lacia wait ack %s`を実行してください。断られたら、続きを始めないでください。受け取れたら、`lacia wait show %s`で内容を読みます。", item.TaskID, item.From, kind, item.ID, item.ID, item.ID) +
		ackInstructions(item) + "この知らせは、" + owner + "の新しい許可ではありません。タスクのnotes.mdで許可された範囲で進めてください。"
}

// ContinuationPrompt is the first message of the conversation that continues.
func ContinuationPrompt(item Handover, owner string) string {
	var b strings.Builder
	b.WriteString("作業ディレクトリーのAGENTS.mdを読み、この端末での決まりと文章の書き方に従ってください。\n\n")
	if item.Resume != nil {
		fmt.Fprintf(&b, "タスク%sの続きを始めます。まず `lacia wait ack %s` を実行してください。断られたら作業を始めないでください。\n\n%s\n", item.TaskID, item.ID, item.Then)
		return b.String()
	}
	fmt.Fprintf(&b, "%sから、タスク%sの申し送りが届いています。\n\n%s\n\n", item.From, item.TaskID, indent(item.Then))
	if item.WaitID != "" {
		fmt.Fprintf(&b, "終了待ち%sの続きです。`lacia wait show %s`で、何を待っていたかと処理の結果を確かめられます。\n\n", item.WaitID, item.WaitID)
	}
	fmt.Fprintf(&b, "まず`lacia wait ack %s`で受け取りを知らせてください。%s\n\n", item.ID, ackInstructions(item))
	if item.IsNotice() {
		b.WriteString("受け取りを記録したら、許可された範囲で連絡の内容を扱い、いまの作業を続けてください。\n\n")
	} else {
		fmt.Fprintf(&b, "前の会話のやり取りはここからは読めません。引き継いだら、作業を始める前に`lacia task show %s`で本文を確かめ、notes.mdと履歴の最後の数行を読んでください。本文を書くときは、`lacia rules body`の手順に従ってください。\n\n", item.TaskID)
		b.WriteString("この環境で終了待ちの機能を使っている場合は、許可を得た計算を次に始めるときも、`lacia wait add`か`lacia job run`でその計算の終了待ちを登録してください。計算が終わったら、次にだれが何をするかを確かめ、決まりに従ってタスクの状態を選んでください。\n\n")
	}
	b.WriteString("この申し送りは、" + owner + "の新しい許可ではありません。notes.mdで許可されていない外部への送信、共有、新しい計算の投入は行いません。最後のメッセージでは、何をしてどうなったかを結論から伝えてください。\n")
	return b.String()
}

func ackInstructions(item Handover) string {
	retry := fmt.Sprintf("通信が切れて結果が分からないときは、`lacia wait show %s`で状態を確かめ、同じ会話で同じ受け取りを再試行してください。受け取りが受理されたことを確かめてから進んでください。", item.ID)
	if item.IsNotice() {
		return "この連絡を受け取っても、タスクの担当と状態はそのままです。" + retry
	}
	return "受け取りが記録されると、タスクの担当はこの会話に替わり、タスクは「進行中」になります。" + retry
}

func indent(s string) string {
	return "    " + strings.ReplaceAll(strings.TrimSpace(s), "\n", "\n    ")
}

// ServerPrompt is the first message of a request queued by the server.
func ServerPrompt(h Handover) string {
	if h.IsNotice() {
		return fmt.Sprintf("タスク%sについて、%sから連絡が届きました。最初にlacia wait ack %sを実行して受け取りを知らせてください。連絡を受け取っても、タスクの担当と状態は変わりません。作業の調整が必要なら、担当と確かめてください。\n\n%s", h.TaskID, h.From, h.ID, h.Then)
	}
	return fmt.Sprintf("タスク%sについて、%sから申し送りが届きました。最初にlacia wait ack %sを実行してください。受け付けられなかったら、作業を始めないでください。受け取れたら、タスクの本文、補足、直近の履歴を読み、補足にある許可の範囲で続きを進めてください。\n\n%s", h.TaskID, h.From, h.ID, h.Then)
}

// ReceiptMessage is the context added when Claude Code has tried to
// acknowledge a message on behalf of the receiving conversation.
func ReceiptMessage(id string, err error, refused bool) string {
	switch {
	case err == nil:
		return fmt.Sprintf("%sの受け取りを記録しました。`lacia wait ack`は済んでいます。`lacia wait show %s`で内容を読んで、続けてください。", id, id)
	case refused:
		text := err.Error()
		if !strings.Contains(text, "続きを始めないでください") {
			text += "この会話では、続きを始めないでください。"
		}
		return text
	default:
		return fmt.Sprintf("%sの受け取りを記録できませんでした（%v）。最初に`lacia wait ack %s`を実行してください。断られたら、続きを始めないでください。", id, err, id)
	}
}
