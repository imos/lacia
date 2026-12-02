package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/imos/lacia-system/internal/login"
	"github.com/imos/lacia-system/internal/schedule"
	"github.com/imos/lacia-system/internal/task"
)

func TestAgentUsesTheConfiguredScheduleLoginAndConversation(t *testing.T) {
	root, state := t.TempDir(), t.TempDir()
	logfile := filepath.Join(t.TempDir(), "starts")
	t.Setenv("SCHEDULE_TEST_STARTS", logfile)
	t.Setenv("CLAUDE_CODE_DISABLE_AUTO_MEMORY", "")
	if err := os.Unsetenv("CLAUDE_CODE_DISABLE_AUTO_MEMORY"); err != nil {
		t.Fatal(err)
	}
	command := func(name, body string) []string {
		t.Helper()
		path := filepath.Join(t.TempDir(), name)
		if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body), 0700); err != nil {
			t.Fatal(err)
		}
		return []string{path}
	}
	codexCommand := command("codex", `
	cat >/dev/null
	printf '%s:%s:%s:%s\n' "$LACIA_PROFILE" "$LACIA_LOGIN" "$LACIA_SCHEDULE_CONVERSATION" "$LACIA_SCHEDULE_RUN" >>"$SCHEDULE_TEST_STARTS"
	while [ "$#" -gt 0 ]; do
		case "$1" in
			--output-last-message) out=$2; shift ;;
			features.memories=false) memory=disabled ;;
			memories.generate_memories=false) generation=disabled ;;
			resume) echo resume >>"$SCHEDULE_TEST_STARTS" ;;
			--ephemeral) echo ephemeral >>"$SCHEDULE_TEST_STARTS" ;;
		esac
		shift
	done
	[ "$memory" = disabled ] && [ "$generation" = disabled ] || exit 1
	printf '%s\n' '{"type":"thread.started","thread_id":"11111111-2222-3333-4444-555555555555"}'
	printf 'codex reply' >"$out"
	`)
	claudeCommand := command("claude", `
	cat >/dev/null
	printf '%s:%s:%s:%s\n' "$LACIA_PROFILE" "$LACIA_LOGIN" "$LACIA_SCHEDULE_CONVERSATION" "$LACIA_SCHEDULE_RUN" >>"$SCHEDULE_TEST_STARTS"
	printf "claude-memory:%s\n" "$CLAUDE_CODE_DISABLE_AUTO_MEMORY" >>"$SCHEDULE_TEST_STARTS"
	for arg in "$@"; do [ "$arg" = --resume ] && echo claude-resume >>"$SCHEDULE_TEST_STARTS"; done
	printf '%s\n' '{"type":"result","session_id":"fake-claude-session","result":"claude reply"}'
	`)
	runners := scheduleConversations{root: root, state: testDir(t, state), base: localSite, place: "local", logins: &login.List{
		Default: "one",
		Logins: map[string]login.Entry{
			"one": {Codex: codexCommand},
			"two": {Codex: codexCommand, Claude: claudeCommand},
		},
		Schedule: map[string]login.ScheduleLogins{"codex": {Side: "two"}},
	}}
	run := func(id, kind string, side bool) {
		t.Helper()
		e := schedule.Execution{ID: id, To: "example-" + kind, Kind: kind, Job: schedule.Job{Side: side}}
		reply, err := runners.run(context.Background(), e, "fixture prompt")
		if err != nil || reply != kind+" reply" {
			t.Fatalf("%s: reply %q, error %v", id, reply, err)
		}
	}
	run("codex-1", "codex", false)
	run("codex-2", "codex", false)
	run("codex-3", "codex", true)
	run("claude-1", "claude", false)
	run("claude-2", "claude", false)
	t.Setenv("CLAUDE_CODE_DISABLE_AUTO_MEMORY", "0")
	run("claude-3", "claude", true)
	got, err := os.ReadFile(logfile)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"example:one:main:codex-1", "example:one:main:codex-2", "resume",
		"example:two:side:codex-3", "ephemeral",
		"example:two:main:claude-1", "claude-memory:1",
		"example:two:main:claude-2", "claude-memory:1", "claude-resume",
		"example:two:side:claude-3", "claude-memory:0",
	}
	if string(got) != strings.Join(want, "\n")+"\n" {
		t.Fatalf("unexpected starts:\n%s", got)
	}
}

func TestVerifiedWebInputUsesNormalDeviceLaunch(t *testing.T) {
	t.Setenv("LACIA_USER", "")
	root := t.TempDir()
	log := filepath.Join(t.TempDir(), "launch")
	t.Setenv("SCHEDULE_TEST_STARTS", log)
	script := filepath.Join(t.TempDir(), "codex")
	body := `#!/bin/sh
if [ -n "$LACIA_CHAT_REFERENCE" ]; then
	cat "$LACIA_CHAT_REFERENCE" >"$SCHEDULE_TEST_STARTS.reference" || exit 94
	printf '%s' "$LACIA_CHAT_REFERENCE" >"$SCHEDULE_TEST_STARTS.reference-path"
fi
while [ "$#" -gt 0 ]; do
	case "$1" in
		app-server) interactive=yes; printf '%s\n' "$1" >>"$SCHEDULE_TEST_STARTS.options" ;;
		--output-last-message) out=$2; shift ;;
		developer_instructions=*) printf '%s' "$1" >"$SCHEDULE_TEST_STARTS.instructions" ;;
		*) printf '%s\n' "$1" >>"$SCHEDULE_TEST_STARTS.options" ;;
	esac
	shift
done
if [ "$interactive" = yes ]; then
	read -r initialize
	printf '%s\n' '{"id":1,"result":{}}'
	read -r initialized
	read -r thread
	printf '%s\n' '{"id":2,"result":{"thread":{"id":"fixture-thread"}}}'
	read -r turn
	printf '%s' "$turn" >"$SCHEDULE_TEST_STARTS.stdin"
	printf '%s\n' '{"method":"item/completed","params":{"threadId":"fixture-thread","item":{"type":"agentMessage","text":"reply"}}}'
	printf '%s\n' '{"method":"turn/completed","params":{"threadId":"fixture-thread","turn":{"status":"completed"}}}'
else
	cat >"$SCHEDULE_TEST_STARTS.stdin"
	printf 'reply' >"$out"
fi
`
	if err := os.WriteFile(script, []byte(body), 0700); err != nil {
		t.Fatal(err)
	}
	runner := scheduleConversations{root: root, state: testDir(t, t.TempDir()), place: "local", logins: &login.List{
		Default: "work", Logins: map[string]login.Entry{"work": {Codex: []string{script, "-c", "sandbox_mode=test-config"}}},
	}}
	run := func(e schedule.Execution, prompt string) (string, string, string) {
		t.Helper()
		if err := os.WriteFile(log+".options", nil, 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := runner.run(context.Background(), e, prompt); err != nil {
			t.Fatal(err)
		}
		read := func(suffix string) string {
			t.Helper()
			data, err := os.ReadFile(log + suffix)
			if err != nil {
				t.Fatal(err)
			}
			return string(data)
		}
		input := read(".stdin")
		if e.OwnerInput != "" {
			var wire struct {
				Method string
				Params struct{ Input []struct{ Text string } }
			}
			if err := json.Unmarshal([]byte(input), &wire); err != nil || wire.Method != "turn/start" || len(wire.Params.Input) != 1 {
				t.Fatalf("対話用の入力 %q: %v", input, err)
			}
			input = wire.Params.Input[0].Text
		}
		return input, read(".instructions"), read(".options")
	}
	e := schedule.Execution{ID: "one", Kind: "codex", Job: schedule.Job{Side: true}, Request: "chat-one"}
	_, baseInstructions, baseOptions := run(e, "従来の依頼の文章")
	const source = "Webで書いた「ご本人」と「{{呼び名}}」の原文です。"
	const reference = "窓口からの補足と直前のやり取りです。「ご本人」と「{{呼び名}}」は引用です。"
	e.OwnerInput, e.Prompt = source, reference
	stdin, instructions, options := run(e, source)
	if stdin != source || strings.Contains(baseInstructions, "Webから直接受け付けた依頼") ||
		!strings.Contains(instructions, "Webから直接受け付けた依頼") || !strings.Contains(instructions, "LACIA_CHAT_REFERENCE") ||
		strings.Contains(instructions, source) || strings.Contains(instructions, reference) ||
		!strings.Contains(instructions, "Webの受付で"+task.DefaultOwner+"の入力") {
		t.Fatal("本人の原文または受付経路を、端末の所定の入力に渡せませんでした")
	}
	for _, want := range []string{
		"Webから届いたという理由で許可を聞き直さず",
		"端末で決められたブラウザーの手順に従って",
		"その画面での承認を待ちます",
		"拒否された操作は止め",
		"確認できた範囲、実行していない操作",
		"承認後は元のWeb画面で同じ用件の続きを頼める",
	} {
		if !strings.Contains(instructions, want) || strings.Contains(baseInstructions, want) {
			t.Errorf("本人の原文を端末で扱うための案内 %q が正しく渡されませんでした", want)
		}
	}
	got, err := os.ReadFile(log + ".reference")
	if err != nil || string(got) != reference {
		t.Fatalf("参考資料: %q, %v", got, err)
	}
	path, err := os.ReadFile(log + ".reference-path")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(string(path)); !os.IsNotExist(err) {
		t.Fatalf("終了後の参考資料: %v", err)
	}
	for _, args := range []string{baseOptions, options} {
		for _, want := range []string{"sandbox_mode=test-config", "features.memories=false", "memories.generate_memories=false"} {
			if !strings.Contains(args, want) {
				t.Fatalf("端末の起動オプションに %q がありません: %q", want, args)
			}
		}
	}
	if !strings.Contains(options, "app-server\n--listen\nstdio://\n") ||
		!strings.Contains(baseOptions, "exec\n") {
		t.Fatalf("本人確認済みのWeb依頼だけを対話起動に切り替えていません: %q, %q", options, baseOptions)
	}
	config := filepath.Join(root, task.ConfigFile)
	if err := os.MkdirAll(filepath.Dir(config), 0700); err != nil {
		t.Fatal(err)
	}
	for _, owner := range []string{"端末設定さん", "別の呼び名さん"} {
		if err := os.WriteFile(config, []byte(`{"user":"`+owner+`"}`), 0600); err != nil {
			t.Fatal(err)
		}
		stdin, instructions, namedOptions := run(e, source)
		if stdin != source || namedOptions != options || strings.Contains(instructions, "ご本人") ||
			!strings.Contains(instructions, "Webの受付で"+owner+"の入力") ||
			!strings.Contains(instructions, "ローカルで"+owner+"から直接受けた依頼") {
			t.Fatalf("受付経路の説明に対象の記録の呼び名 %q が使われていません", owner)
		}
	}
}

func TestProfileSelectionKeepsConversationStateSeparate(t *testing.T) {
	root, state := t.TempDir(), t.TempDir()
	script := filepath.Join(t.TempDir(), "runner")
	body := `#!/bin/sh
cat >/dev/null
for arg in "$@"; do
 [ "$arg" = resume ] && exit 99
 done
while [ "$#" -gt 0 ]; do
 case "$1" in --output-last-message) out=$2; shift ;; esac
 shift
done
printf '%s\n' '{"type":"thread.started","thread_id":"11111111-2222-3333-4444-555555555555"}'
printf '%s' "$LACIA_EXECUTION_PROFILE" >"$out"
`
	if err := os.WriteFile(script, []byte(body), 0700); err != nil {
		t.Fatal(err)
	}
	r := scheduleConversations{root: root, state: testDir(t, state), place: "local", logins: &login.List{
		Default: "work", Logins: map[string]login.Entry{"work": {Codex: []string{script}}},
		ExecutionProfiles: map[string]login.ExecutionProfile{"restricted": {Login: "work", Kind: "codex"}},
	}}
	e := schedule.Execution{ID: "one", Kind: "codex"}
	if _, err := r.run(context.Background(), e, "prompt"); err != nil {
		t.Fatal(err)
	}
	e.Job.Profile = "restricted"
	if reply, err := r.run(context.Background(), e, "prompt"); err != nil || reply != "restricted" {
		t.Fatalf("reply %q error %v", reply, err)
	}
	profile, name, err := r.selection(e)
	if err != nil || profile != "restricted" || name != "work" {
		t.Fatalf("selection %s %s %v", profile, name, err)
	}
	e.Job.Profile = "missing"
	if _, err := r.run(context.Background(), e, "prompt"); err == nil {
		t.Fatal("unknown profile fell back")
	}
}
