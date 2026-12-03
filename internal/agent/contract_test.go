package agent

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/imos/lacia-system/internal/agentcli"
	"github.com/imos/lacia-system/internal/fakecmd"
	"github.com/imos/lacia-system/internal/handover"
)

const queuedNoticeText = "タスクT1について、local-codexから連絡（H1）が届きました。最初に`lacia wait ack H1`を実行してください。断られたら、続きを始めないでください。受け取れたら、`lacia wait show H1`で内容を読みます。" +
	"この連絡を受け取っても、タスクの担当と状態はそのままです。通信が切れて結果が分からないときは、`lacia wait show H1`で状態を確かめ、同じ会話で同じ受け取りを再試行してください。受け取りが受理されたことを確かめてから進んでください。" +
	"この知らせは、持ち主さんの新しい許可ではありません。タスクのnotes.mdで許可された範囲で進めてください。"

const continuationText = `作業ディレクトリーのAGENTS.mdを読み、この端末での決まりと文章の書き方に従ってください。

local-codexから、タスクT1の申し送りが届いています。

    1行目
    2行目

終了待ちW1の続きです。` + "`lacia wait show W1`" + `で、何を待っていたかと処理の結果を確かめられます。

まず` + "`lacia wait ack H1`" + `で受け取りを知らせてください。受け取りが記録されると、タスクの担当はこの会話に替わり、タスクは「進行中」になります。通信が切れて結果が分からないときは、` + "`lacia wait show H1`" + `で状態を確かめ、同じ会話で同じ受け取りを再試行してください。受け取りが受理されたことを確かめてから進んでください。

前の会話のやり取りはここからは読めません。引き継いだら、作業を始める前に` + "`lacia task show T1`" + `で本文を確かめ、notes.mdと履歴の最後の数行を読んでください。本文を書くときは、` + "`lacia rules body`" + `の手順に従ってください。

この環境で終了待ちの機能を使っている場合は、許可を得た計算を次に始めるときも、` + "`lacia wait add`" + `か` + "`lacia job run`" + `でその計算の終了待ちを登録してください。計算が終わったら、次にだれが何をするかを確かめ、決まりに従ってタスクの状態を選んでください。

この申し送りは、持ち主さんの新しい許可ではありません。notes.mdで許可されていない外部への送信、共有、新しい計算の投入は行いません。最後のメッセージでは、何をしてどうなったかを結論から伝えてください。
`

func TestMain(m *testing.M) {
	if fakecmd.Name() == "fixture" {
		fixture()
		return
	}
	os.Exit(m.Run())
}

// fixture stands in for a conversation. It leaves, in its working
// directory, the variables a continuation is given with the first entry
// of PATH, its arguments, and the message on its standard input.
func fixture() {
	var env []string
	for _, name := range []string{"LACIA_TASKS", "LACIA_PROFILE", "LACIA_API", "LACIA_HANDOVER", "LACIA_WAIT"} {
		env = append(env, os.Getenv(name))
	}
	for _, name := range []string{"CLAUDE_CODE_DISABLE_AUTO_MEMORY", "CLAUDE_CODE_SESSION_ID", "CODEX_SESSION_ID", "CODEX_THREAD_ID"} {
		value, ok := os.LookupEnv(name)
		if !ok {
			value = "unset"
		}
		env = append(env, value)
	}
	env = append(env, filepath.SplitList(os.Getenv("PATH"))[0], "")
	os.WriteFile("actual-env", []byte(strings.Join(env, "\n")), 0o600)
	os.WriteFile("actual-args", []byte(strings.Join(append(os.Args[1:], ""), "\x00")), 0o600)
	message, _ := io.ReadAll(os.Stdin)
	os.WriteFile("actual-message", message, 0o600)
}

func TestContinuationContract(t *testing.T) {
	t.Setenv("LACIA_USER", "")
	t.Setenv("CLAUDE_CODE_DISABLE_AUTO_MEMORY", "")
	t.Setenv("CLAUDE_CODE_SESSION_ID", "old-claude")
	t.Setenv("CODEX_SESSION_ID", "old-codex")
	t.Setenv("CODEX_THREAD_ID", "old-thread")
	dir := t.TempDir()
	writeWatcherOwner(t, dir, "持ち主さん")
	fakecmd.Install(t, dir, "fixture")
	w := &Watcher{Dir: dir, Place: "fixture", Base: func() string { return "http://127.0.0.1:1" }, Path: []string{dir}}
	item := handover.Handover{ID: "H1", WaitID: "W1", TaskID: "T1", From: "local-codex", Then: "  1行目\n2行目\n"}
	for _, c := range []struct {
		kind, memory  string
		command, args []string
	}{
		{"claude", "", agentcli.ClaudeCode{}.Continue(agentcli.Login{Command: []string{"fixture", "--prefix"}}), []string{"--prefix", "-p"}},
		{"codex", "", agentcli.OpenAICodex{}.Continue(agentcli.Login{Command: []string{"fixture", "--prefix"}, Home: dir, Unattended: true}),
			[]string{"--prefix", "-c", "features.memories=false", "-c", "memories.generate_memories=false", "--dangerously-bypass-approvals-and-sandbox", "exec", "-C", dir, "-"}},
	} {
		t.Run(c.kind, func(t *testing.T) {
			started := false
			if code, tail := w.runContinuation(context.Background(), item, c.kind, c.command, func(int) { started = true }); code != 0 || !started {
				t.Fatalf("started = %v, exit = %d, output = %q", started, code, tail)
			}
			for filename, want := range map[string]string{
				"actual-env":     strings.Join([]string{dir, "fixture", "http://127.0.0.1:1", "H1", "W1", c.memory, "unset", "unset", "unset", dir, ""}, "\n"),
				"actual-args":    strings.Join(append(slices.Clone(c.args), ""), "\x00"),
				"actual-message": continuationText,
			} {
				got, err := os.ReadFile(filepath.Join(dir, filename))
				if err != nil || string(got) != want {
					t.Errorf("%s = %q, %v; want %q", filename, got, err, want)
				}
			}
		})
	}
}
