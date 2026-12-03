package claudecode

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/imos/lacia-system/internal/agentcli"
	"github.com/imos/lacia-system/internal/effect/disk"
	"github.com/imos/lacia-system/internal/fakecmd"
	"github.com/imos/lacia-system/internal/rules"
)

func TestMain(m *testing.M) {
	if fakecmd.Name() == "claude" {
		fakeClaude()
		return
	}
	os.Exit(m.Run())
}

// answer is what the stand-in for claude does, kept beside it in
// answer.json: it prints Stdout, or Resumed when asked to resume, writes
// Stderr, and ends with Exit.
type answer struct {
	Stdout, Resumed, Stderr string
	Exit                    int
}

// fakeClaude records its arguments, one run to a line, and its standard
// input beside itself, and answers as answer.json says.
func fakeClaude() {
	dir := filepath.Dir(os.Args[0])
	var a answer
	data, _ := os.ReadFile(filepath.Join(dir, "answer.json"))
	json.Unmarshal(data, &a)
	args := strings.Join(os.Args[1:], " ")
	appendTo := func(name, text string) {
		f, _ := os.OpenFile(filepath.Join(dir, name), os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
		f.WriteString(text)
		f.Close()
	}
	appendTo("args", args+"\n")
	appendTo("subagent", os.Getenv("CLAUDE_CODE_SUBAGENT_MODEL")+" "+os.Getenv("CLAUDE_CODE_SUBAGENT_EFFORT")+"\n")
	input, _ := io.ReadAll(os.Stdin)
	appendTo("stdin", string(input))
	if a.Resumed != "" && strings.Contains(args, "--resume") {
		a.Stdout = a.Resumed
	}
	fmt.Print(a.Stdout)
	fmt.Fprint(os.Stderr, a.Stderr)
	os.Exit(a.Exit)
}

// fake makes a stand-in for the claude command that answers with a.
func fake(t *testing.T, a answer) (command, dir string) {
	t.Helper()
	dir = t.TempDir()
	data, _ := json.Marshal(a)
	if err := os.WriteFile(filepath.Join(dir, "answer.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	return fakecmd.Install(t, dir, "claude"), dir
}

func read(t *testing.T, path string) string {
	t.Helper()
	data, _ := os.ReadFile(path)
	return string(data)
}

func TestRunKeepsOneConversation(t *testing.T) {
	command, dir := fake(t, answer{Stdout: `{"type":"result","is_error":false,"result":"はい。","session_id":"s-1","uuid":"u-1"}`})
	state := filepath.Join(dir, "state")
	t.Setenv("CLAUDE_CODE_SUBAGENT_MODEL", "inherited-model")
	t.Setenv("CLAUDE_CODE_SUBAGENT_EFFORT", "high")
	r := New(Config{Command: []string{command}, Workspace: dir, State: testState(t, state), Instructions: "指示",
		Model: "haiku", Effort: "low", SubagentModel: "sonnet", SubagentEffort: "medium"})

	reply, turn, err := r.Run(context.Background(), "こんにちは")
	if err != nil || reply != "はい。" || turn != "u-1" {
		t.Fatalf("reply=%q turn=%q err=%v", reply, turn, err)
	}
	if r.Session() != "s-1" {
		t.Fatalf("session = %q", r.Session())
	}
	if _, _, err := r.Run(context.Background(), "続きです"); err != nil {
		t.Fatal(err)
	}
	args := strings.Split(strings.TrimSpace(read(t, filepath.Join(dir, "args"))), "\n")
	if strings.Contains(args[0], "--resume") || !strings.HasSuffix(args[1], "--resume s-1") {
		t.Errorf("the second run must resume the first:\n%s", strings.Join(args, "\n"))
	}
	for _, want := range []string{"-p --output-format stream-json --verbose", "--permission-mode acceptEdits", "--allowedTools Bash(lacia:*)", "--append-system-prompt 指示"} {
		if !strings.Contains(args[0], want) {
			t.Errorf("arguments lack %q: %s", want, args[0])
		}
	}
	for _, run := range args {
		if !strings.Contains(run, "--model haiku --effort low") {
			t.Errorf("parent settings did not reach a run: %q", run)
		}
	}
	if got := read(t, filepath.Join(dir, "subagent")); got != "sonnet medium\nsonnet medium\n" {
		t.Errorf("subagent defaults did not reach both runs: %q", got)
	}
	if got := read(t, filepath.Join(dir, "stdin")); got != "こんにちは続きです" {
		t.Errorf("the messages must go in on standard input: %q", got)
	}
}

func TestRunStartsAgainWhenTheSessionIsGone(t *testing.T) {
	command, dir := fake(t, answer{Stdout: `{"type":"result","result":"新しく始めました。","session_id":"s-2"}`, Resumed: "No conversation found with session ID: old"})
	state := filepath.Join(dir, "state")
	os.MkdirAll(state, 0o700)
	os.WriteFile(filepath.Join(state, "session"), []byte("old\n"), 0o600)
	r := New(Config{Command: []string{command}, Workspace: dir, State: testState(t, state)})
	reply, _, err := r.Run(context.Background(), "こんにちは")
	if err != nil || reply != "新しく始めました。" || r.Session() != "s-2" {
		t.Fatalf("reply=%q session=%q err=%v", reply, r.Session(), err)
	}
}

func TestRunReportsFailures(t *testing.T) {
	command, dir := fake(t, answer{Stdout: `{"type":"result","is_error":true,"result":"利用の上限に達しました"}`})
	r := New(Config{Command: []string{command}, Workspace: dir, Ephemeral: true})
	if _, _, err := r.Run(context.Background(), "x"); err == nil || !strings.Contains(err.Error(), "利用の上限") {
		t.Errorf("err = %v", err)
	}
	command, dir = fake(t, answer{Stderr: "boom", Exit: 3})
	r = New(Config{Command: []string{command}, Workspace: dir, Ephemeral: true})
	if _, _, err := r.Run(context.Background(), "x"); err == nil || !strings.Contains(err.Error(), "boom") {
		t.Errorf("err = %v", err)
	}
	if r.Session() != "" {
		t.Error("an ephemeral runner keeps no session")
	}
}

func TestRunPassesOnWhatIsSaidBeforeATool(t *testing.T) {
	events := []string{
		`{"type":"system","subtype":"init","session_id":"s-1"}`,
		`{"type":"assistant","parent_tool_use_id":null,"message":{"content":[{"type":"thinking","thinking":""}]}}`,
		`{"type":"assistant","parent_tool_use_id":null,"message":{"content":[{"type":"text","text":"T0001の本文を読みます。"}]}}`,
		`{"type":"assistant","parent_tool_use_id":null,"message":{"content":[{"type":"tool_use","name":"Bash"}]}}`,
		`{"type":"assistant","parent_tool_use_id":"tool-1","message":{"content":[{"type":"text","text":"サブエージェントの文です。"},{"type":"tool_use","name":"Bash"}]}}`,
		`{"type":"assistant","parent_tool_use_id":null,"message":{"content":[{"type":"text","text":"次の一覧も読みます。"},{"type":"tool_use","name":"Bash"}]}}`,
		`{"type":"assistant","parent_tool_use_id":null,"message":{"content":[{"type":"text","text":"終わりました。"}]}}`,
		`{"type":"result","is_error":false,"result":"終わりました。","session_id":"s-1","uuid":"u-1"}`,
	}
	command, dir := fake(t, answer{Stdout: strings.Join(events, "\n") + "\n"})
	r := New(Config{Command: []string{command}, Workspace: dir, Ephemeral: true})
	var told []string
	ctx := agentcli.WithInterim(context.Background(), func(text string) { told = append(told, text) })
	reply, turn, err := r.Run(ctx, "読んでください")
	if err != nil || reply != "終わりました。" || turn != "u-1" {
		t.Fatalf("reply=%q turn=%q err=%v", reply, turn, err)
	}
	if len(told) != 1 || told[0] != "T0001の本文を読みます。" {
		t.Fatalf("told %q", told)
	}

	// A reply without any tool says nothing early: the whole of it is the reply.
	command, dir = fake(t, answer{Stdout: events[2] + "\n" + events[7]})
	told = nil
	if _, _, err := New(Config{Command: []string{command}, Workspace: dir, Ephemeral: true}).Run(ctx, "x"); err != nil || told != nil {
		t.Fatalf("told %q err %v", told, err)
	}
}

func TestRunReloadsRulesBetweenRequests(t *testing.T) {
	command, dir := fake(t, answer{Stdout: `{"type":"result","result":"はい。","session_id":"s-1"}`})
	state := filepath.Join(dir, "state")
	current := "版一"
	config := Config{Command: []string{command}, Workspace: dir, State: testState(t, state), CurrentInstructions: func(context.Context) (string, rules.Revision) {
		return current, rules.Revision{"core": current}
	}}
	for i, text := range []string{"最初。", "更新後。", "再開後。"} {
		if i == 1 {
			current = "版二"
		}
		// A replacement server reopens the same Claude session.
		if _, _, err := New(config).Run(context.Background(), text); err != nil {
			t.Fatal(err)
		}
	}
	input := read(t, filepath.Join(dir, "stdin"))
	if count := strings.Count(input, "決まりが変わりました"); count != 1 || !strings.HasPrefix(input, "最初。決まりが変わりました") {
		t.Fatalf("unexpected delivery: %q", input)
	}
	if args := read(t, filepath.Join(dir, "args")); strings.Count(args, "--append-system-prompt 版二") != 2 {
		t.Fatalf("old instructions reused: %q", args)
	}
}

// testState opens dir as the conversation's state directory.
func testState(t *testing.T, dir string) *disk.Dir {
	t.Helper()
	state, err := disk.OpenTools(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { state.Close() })
	return state
}
