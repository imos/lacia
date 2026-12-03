package agentcli

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/imos/lacia-system/internal/effect/disk"
	"github.com/imos/lacia-system/internal/effect/program"
	"github.com/imos/lacia-system/internal/home"
)

type ClaudeCode struct{}

func (ClaudeCode) Kind() Kind { return Claude }

func (ClaudeCode) Matches(path, base string) bool {
	return base == Claude || strings.Contains(filepath.ToSlash(path), "/claude/versions/")
}

func (ClaudeCode) Identify(getenv func(string) string) Identity {
	dir := getenv("CLAUDE_CONFIG_DIR")
	if dir == "" {
		if user := home.User(getenv); user != "" {
			dir = filepath.Join(user, ".claude")
		}
	}
	if dir != "" {
		dir, _ = filepath.Abs(dir)
	}
	return Identity{Session: getenv(claudeSessionEnv), Home: dir}
}

func (ClaudeCode) YoloFlag() string { return "--dangerously-skip-permissions" }

func (ClaudeCode) Guards() Guards {
	return Guards{Receipt: Hook, Delegation: Hook, SubagentDone: Native, FollowClear: true}
}

func (ClaudeCode) Launch(s LaunchSpec) (args, env []string) {
	// Claude Code has only one --settings, so include both the hooks and
	// the sandbox override when the user asks for it.
	args = ClaudePromptArgs(s.Prompt, s.Root, s.Dir, s.Args, ClaudeSettings(s.Self, s.Yolo))
	env = s.Env
	if s.Memory == "" {
		env = ClaudeWithMemoryDefault(env)
	} else {
		env = ClaudeWithMemory(env, s.Memory == "true")
	}
	return append(s.Prefix, args...), env
}

func ClaudePromptArgs(prompt, root, dir string, rest []string, settings string) []string {
	args := []string{"--append-system-prompt", prompt, "--settings", settings}
	if !disk.Within(root, dir) {
		// Started in a different directory, the agent still reads the records.
		args = append(args, "--add-dir", root)
	}
	return append(args, rest...)
}

// Cross-session messages may arrive from a different permission mode. The
// hooks acknowledge them, follow /clear, and prevent waiting in the main turn.
func ClaudeSettings(self string, yolo bool) string {
	settings := map[string]any{"crossSessionInbound": "accept"}
	if self != "" {
		hook := []map[string]string{{"type": "command", "command": "'" + strings.ReplaceAll(self, "'", `'\''`) + "' hook claude"}}
		guards := (ClaudeCode{}).Guards()
		hooks := make(map[string][]map[string]any)
		if guards.Receipt == Hook {
			hooks["UserPromptSubmit"] = []map[string]any{{"hooks": hook}}
		}
		if guards.FollowClear {
			hooks["SessionStart"] = []map[string]any{{"hooks": hook}}
		}
		if guards.Delegation == Hook {
			hooks["PreToolUse"] = []map[string]any{{"matcher": "Agent", "hooks": hook}}
		}
		settings["hooks"] = hooks
	}
	if yolo {
		settings["sandbox"] = map[string]bool{"enabled": false}
	}
	data, _ := json.Marshal(settings)
	return string(data)
}

func (ClaudeCode) ContinuationTitle(Login) string { return "Claude" }

func (ClaudeCode) Continue(l Login) []string {
	return append(append([]string{}, l.Command...), "-p")
}

func (ClaudeCode) ContinueEnv(env []string) []string { return ClaudeWithMemoryDefault(env) }

func readClaudeSession(dir string, pid int, dst any) error {
	if dir == "" {
		dir = os.Getenv("CLAUDE_CONFIG_DIR")
	}
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return err
		}
		dir = filepath.Join(home, ".claude")
	}
	data, err := os.ReadFile(filepath.Join(dir, "sessions", strconv.Itoa(pid)+".json"))
	if err != nil {
		return err
	}
	return json.Unmarshal(data, dst)
}

var claudeVersion = regexp.MustCompile(`^(\d+)\.(\d+)\.(\d+)$`)

// ImplicitAgentBackground reports whether the running Claude terminal normally
// supplies background execution itself. Missing metadata keeps the explicit guard.
func (ClaudeCode) ImplicitAgentBackground(pid int, id string) bool {
	if pid <= 0 || id == "" {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(os.Getenv("CLAUDE_CODE_FORK_SUBAGENT"))) {
	case "0", "false", "no", "off":
		return false
	}
	for _, name := range []string{"CLAUDE_CODE_NON_INTERACTIVE", "CLAUDE_CODE_COORDINATOR_MODE"} {
		if claudeEnabled(name) {
			return false
		}
	}
	var session struct {
		ID         string `json:"sessionId"`
		Version    string `json:"version"`
		Kind       string `json:"kind"`
		Entrypoint string `json:"entrypoint"`
	}
	if readClaudeSession("", pid, &session) != nil || session.ID != id || session.Kind != "interactive" || session.Entrypoint != "cli" {
		return false
	}
	match := claudeVersion.FindStringSubmatch(session.Version)
	if match == nil {
		return false
	}
	var version [3]int
	for i, part := range match[1:] {
		value, err := strconv.Atoi(part)
		if err != nil {
			return false
		}
		version[i] = value
	}
	// From 2.1.232, fork mode defaults to background launches in terminals.
	return slices.Compare(version[:], []int{2, 1, 232}) >= 0
}

func (ClaudeCode) AgentBackgroundDisabled() bool {
	return claudeEnabled("CLAUDE_CODE_DISABLE_BACKGROUND_TASKS")
}

func claudeEnabled(name string) bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(name))) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}

func (ClaudeCode) Locate(d Device, offer Offer, sessions func() []Session) Selection {
	pick := Selection{Login: d.Logins[0]}
	if offer.Conversation == "" {
		return pick
	}
	for _, sess := range sessions() {
		if sess.Key != offer.Conversation {
			continue
		}
		dir := sess.Home
		if dir == "" {
			// Older callers did not record the receiving Claude's directory.
			dir = d.ClaudeDir
		} else if !filepath.IsAbs(dir) {
			break
		}
		for _, pid := range sess.PIDs {
			if !d.Alive(pid) {
				continue
			}
			var listed struct {
				ID     string `json:"sessionId"`
				Socket string `json:"messagingSocketPath"`
			}
			if readClaudeSession(dir, pid, &listed) == nil && listed.ID == sess.Thread && listed.Socket != "" {
				pick.Session, pick.Address = sess, listed.Socket
				return pick
			}
		}
	}
	pick.Unavailable, pick.Ended = true, true
	return pick
}

func (cli ClaudeCode) Deliver(ctx context.Context, d Device, pick Selection, m Message) Delivery {
	prompt := fmt.Sprintf("Call the SendMessage tool exactly once, with to set to the exact string %q and message set to the text between the lines below. Do not call ListAgents. Report the SendMessage result verbatim.\n---\n%s\n---", "uds:"+pick.Address, m.Text)
	command := cli.Continue(pick.Login)
	args := append(command[1:], "--model", "haiku", "--permission-mode", "auto", prompt)
	run, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	out, errOut, code, err := d.Exec(run, cli.Kind().Info().Program(d.Resolve(command[0])), args...)
	slog.Info("wait: sent to claude", "id", m.ID, "session", pick.Session.Label, "code", code, "error", err, "output", program.OutputSummary(out))
	switch {
	case err != nil:
		return Delivery{Failure: err}
	case strings.Contains(out, `"success":true`):
		return Delivery{Via: fmt.Sprintf("%sで動いているClaude Codeの会話%sへ届けました", d.Host, pick.Session.Label)}
	case code != 0:
		return Delivery{Failure: fmt.Errorf("Claude Codeが終了コード%dで終わりました。%s", code, program.OutputSummary(errOut+out))}
	}
	return Delivery{Ended: true}
}

const disableAutoMemory = "CLAUDE_CODE_DISABLE_AUTO_MEMORY="

// ClaudeWithMemoryDefault disables Claude Code's auto memory unless the caller
// explicitly set its environment variable.
func ClaudeWithMemoryDefault(env []string) []string {
	for _, entry := range env {
		if strings.HasPrefix(entry, disableAutoMemory) {
			return env
		}
	}
	return append(env, disableAutoMemory+"1")
}

// ClaudeWithMemory sets the child process's auto memory, replacing any inherited value.
func ClaudeWithMemory(env []string, enabled bool) []string {
	env = slices.DeleteFunc(env, func(entry string) bool {
		return strings.HasPrefix(entry, disableAutoMemory)
	})
	if enabled {
		return append(env, disableAutoMemory+"0")
	}
	return append(env, disableAutoMemory+"1")
}

// ClaudeWithSubagentDefaults replaces only the defaults chosen by Lacia,
// leaving the environment of a parent or another login untouched.
func ClaudeWithSubagentDefaults(env []string, model, effort string) []string {
	if model == "" && effort == "" {
		return env
	}
	env = slices.Clone(env)
	for _, setting := range []struct{ key, value string }{
		{"CLAUDE_CODE_SUBAGENT_MODEL=", model},
		{"CLAUDE_CODE_SUBAGENT_EFFORT=", effort},
	} {
		if setting.value != "" {
			env = slices.DeleteFunc(env, func(entry string) bool {
				return strings.HasPrefix(entry, setting.key)
			})
			env = append(env, setting.key+setting.value)
		}
	}
	return env
}
