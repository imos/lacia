package main

import (
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// The shell fixture reports the arguments before the actual CLI would parse
// them, including the boundaries between individual arguments.
func TestAgentLaunchContract(t *testing.T) {
	const child = "LACIA_TEST_AGENT_LAUNCH"
	if os.Getenv(child) == "1" {
		if err := run(os.Args[3:]); err != nil {
			t.Fatal(err)
		}
		// On Unix, the agent has replaced this process. Windows returns
		// once it has ended; the testing package must add nothing to
		// what it printed.
		os.Exit(0)
	}
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", base)
	records := makeRecords(t, filepath.Join(base, "records"))
	outside := filepath.Join(base, "code")
	if err := os.Mkdir(outside, 0700); err != nil {
		t.Fatal(err)
	}
	mock := filepath.Join(base, "agent")
	// The model catalog and the login status are asked for before a start.
	// The shell of Git for Windows sees the paths in a form of its own,
	// which cygpath turns back.
	script := `#!/bin/sh
case "$2 $3" in "debug models") echo '` + fakeCatalog + `'; exit ;; "login status"|"auth status") exit ;; esac
dir=$PWD first=${PATH%%:*}
command -v cygpath >/dev/null && dir=$(cygpath -w "$dir") first=$(cygpath -w "$first")
printf '%s\n' "$dir" "$LACIA_TASKS" "$LACIA_LAUNCH" "$LACIA_LOGIN" "$LACIA_BIN" "$first" "${CLAUDE_CODE_DISABLE_AUTO_MEMORY-unset}"
printf '%s\000' "$@"
`
	mock = fakeScript(t, mock, script)
	list := fmt.Sprintf(`{"default":"work","logins":{
		"work":{"claude":[%q,"work"],"codex":[%q,"work"],"codex_home":%q},
		"personal":{"claude":[%q,"personal"],"codex":[%q,"personal"]}
	}}`, mock, mock, base, mock, mock)
	if err := os.WriteFile(filepath.Join(base, "logins.json"), []byte(list), 0600); err != nil {
		t.Fatal(err)
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	prompt, err := launchPrompt(records, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	hook := strconv.Quote("'" + strings.ReplaceAll(self, "'", "'\\''") + "' hook claude")
	claudeSettings := `{"crossSessionInbound":"accept","hooks":{"PreToolUse":[{"hooks":[{"command":` + hook + `,"type":"command"}],"matcher":"Agent"}],"SessionStart":[{"hooks":[{"command":` + hook + `,"type":"command"}]}],"UserPromptSubmit":[{"hooks":[{"command":` + hook + `,"type":"command"}]}]}`
	codexPrompt := "developer_instructions=" + strconv.Quote(prompt)
	// Every start passes the model and effort (T1385): the recommendation
	// for a login whose billing is not written.
	claudeModel := []string{"--model", "opus", "--effort", "medium"}
	codexModel := []string{"-m", "gpt-6.2-sol", "-c", `model_reasoning_effort="medium"`}
	for _, c := range []struct {
		name, dir, kind, login, memory string
		input, args                    []string
	}{
		{"claude default", records, "claude", "work", "1", []string{"claude"},
			slices.Concat([]string{"work"}, claudeModel, []string{"--append-system-prompt", prompt, "--settings", claudeSettings + "}"})},
		{"claude here", outside, "claude", "personal", "0", []string{"claude", "--login=personal", "--here", "--memory", "--yolo", "--", "--yolo"},
			slices.Concat([]string{"personal"}, claudeModel, []string{"--append-system-prompt", prompt, "--settings", claudeSettings + `,"sandbox":{"enabled":false}}`, "--add-dir", records, "--dangerously-skip-permissions", "--", "--yolo"})},
		{"codex default", records, "codex", "work", "unset", []string{"codex"},
			slices.Concat([]string{"work"}, codexModel, []string{"-c", "sandbox_workspace_write.network_access=true", "-c", "features.memories=false", "-c", "memories.generate_memories=false", "-c", codexPrompt})},
		{"codex here", outside, "codex", "personal", "unset", []string{"codex-personal", "--here", "--memory", "--yolo", "resume", "--last"},
			slices.Concat([]string{"personal"}, codexModel, []string{"-c", "features.memories=true", "-c", "memories.generate_memories=true", "-c", "memories.use_memories=true", "-c", codexPrompt, "--yolo", "resume", "--last"})},
	} {
		t.Run(c.name, func(t *testing.T) {
			cmd := exec.Command(self, append([]string{"-test.run=^TestAgentLaunchContract$", "--"}, c.input...)...)
			cmd.Dir = outside
			cmd.Env = slices.DeleteFunc(cmd.Environ(), func(entry string) bool {
				return strings.HasPrefix(entry, "CLAUDE_CODE_DISABLE_AUTO_MEMORY=")
			})
			cmd.Env = append(cmd.Env, child+"=1", "LACIA_CONFIG_DIR="+base, "LACIA_TASKS="+records, "LACIA_LAUNCH=old", "LACIA_LOGIN=old", "LACIA_BIN=old")
			got, err := cmd.Output()
			if err != nil {
				t.Fatalf("launch: %v", err)
			}
			lines := strings.SplitN(string(got), "\n", 8)
			want := []string{c.dir, records, c.kind, c.login, self, filepath.Dir(self), c.memory}
			if len(lines) != 8 || !slices.Equal(lines[:7], want) {
				t.Fatalf("launch environment = %q; want %q", got, want)
			}
			if args := strings.Split(strings.TrimSuffix(lines[7], "\x00"), "\x00"); !slices.Equal(args, c.args) {
				t.Fatalf("args = %q; want %q", args, c.args)
			}
		})
	}
}

func TestClaudeReceiptContract(t *testing.T) {
	const id = "H000000000000000000000001"
	for _, c := range []struct {
		code           int
		response, text string
	}{
		{200, `{}`, "H000000000000000000000001の受け取りを記録しました。`lacia wait ack`は済んでいます。`lacia wait show H000000000000000000000001`で内容を読んで、続けてください。"},
		{409, `{"error":"この連絡は別の会話が受け取りました。"}`, "この連絡は別の会話が受け取りました。この会話では、続きを始めないでください。"},
		{409, `{"error":"この会話では、続きを始めないでください。"}`, "この会話では、続きを始めないでください。"},
		{500, `{"error":"保存できませんでした。"}`, "H000000000000000000000001の受け取りを記録できませんでした（保存できませんでした。）。最初に`lacia wait ack H000000000000000000000001`を実行してください。断られたら、続きを始めないでください。"},
	} {
		t.Run(strconv.Itoa(c.code), func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(c.code)
				fmt.Fprint(w, c.response)
			}))
			defer srv.Close()
			t.Setenv("LACIA_API", srv.URL)
			in := claudeHookInput{Event: "UserPromptSubmit", Prompt: "<cross-session-message> " + id}
			want := map[string]string{"hookEventName": "UserPromptSubmit", "additionalContext": c.text}
			if got := claudeHook(in); !maps.Equal(got, want) {
				t.Fatalf("hook = %q; want %q", got, want)
			}
		})
	}
}
