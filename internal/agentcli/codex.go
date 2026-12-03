package agentcli

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/imos/lacia-system/internal/effect/program"
	machinehome "github.com/imos/lacia-system/internal/home"
)

type OpenAICodex struct{}

func (OpenAICodex) Kind() Kind { return Codex }

func (OpenAICodex) Matches(_, base string) bool {
	return base == Codex || strings.HasPrefix(base, "codex-")
}

func (OpenAICodex) Identify(getenv func(string) string) Identity {
	session, thread, home := getenv(codexSessionEnv), getenv(codexThreadEnv), getenv("CODEX_HOME")
	// Codex gives a subagent its own thread and the ID of its main
	// conversation. Older versions may give only the thread.
	if session == "" {
		session = thread
	}
	if thread == session {
		thread = ""
	}
	if home != "" {
		home = filepath.Clean(home)
	}
	return Identity{Session: session, Thread: thread, Home: home}
}

func (OpenAICodex) YoloFlag() string { return "--yolo" }

func (OpenAICodex) Guards() Guards {
	return Guards{Receipt: Prompt, Delegation: Prompt, SubagentDone: Command}
}

func (OpenAICodex) Launch(s LaunchSpec) (args, env []string) {
	args = append(s.Prefix, CodexNetworkArgs(CodexHome(s.Home, os.Getenv), slices.Concat(s.Prefix, s.Args))...)
	return append(args, CodexPromptArgs(s.Prompt, s.Args, s.Memory == "true")...), s.Env
}

func CodexPromptArgs(prompt string, rest []string, memory bool) []string {
	// Go quoting of valid UTF-8 text is a TOML basic string.
	args := append(CodexWithMemory(nil, memory), "-c", "developer_instructions="+strconv.Quote(prompt))
	return append(args, rest...)
}

func (OpenAICodex) Continue(l Login) []string {
	args := CodexWithMemoryDefaults(append([]string{}, l.Command[1:]...))
	if l.Unattended {
		args = append(args, "--dangerously-bypass-approvals-and-sandbox")
	}
	if l.Model != nil {
		args = append(args, l.Model()...)
	}
	args = append(args, CodexNetworkArgs(CodexHome(l.Home, os.Getenv), args)...)
	return append(append([]string{l.Command[0]}, args...), "exec", "-C", "{dir}", "-")
}

func (OpenAICodex) ContinueEnv(env []string) []string { return env }

func (OpenAICodex) Locate(d Device, offer Offer, sessions func() []Session) Selection {
	pick := Selection{Login: freshLogin(d.Logins)}
	switch {
	case offer.Conversation != "":
		pick.Named = true
		for _, sess := range sessions() {
			if sess.Key != offer.Conversation {
				continue
			}
			if sess.Running(d.Alive) {
				pick.Session, pick.Address = sess, sess.Thread
				return pick
			}
			pick.Ended = len(sess.PIDs) != 0
			break
		}
		pick.Unavailable = true
	case !offer.Tried && offer.Reuse:
		pick.Login, pick.Session = selectCodex(d, offer.Sender, sessions())
		pick.Address = pick.Session.Thread
	}
	return pick
}

// Pick a login for a fresh conversation even when the last conversation
// is no longer reachable.
func selectCodex(d Device, sender string, sessions []Session) (Login, Session) {
	fresh := freshLogin(d.Logins)
	// A login paid for by use is not chosen for having been used last.
	for _, sess := range sessions {
		if login, ok := loginForHome(d.Logins, sess.Home); sess.Active && ok && !login.Metered {
			fresh = login
			break
		}
	}
	var running []Session
	for _, sess := range sessions {
		if sess.Active && sess.Running(d.Alive) {
			running = append(running, sess)
		}
	}
	sort.SliceStable(running, func(i, j int) bool {
		a, b := running[i], running[j]
		if (a.Key == sender) != (b.Key == sender) {
			return a.Key == sender
		}
		return a.Last.After(b.Last)
	})
	if len(running) == 0 {
		return fresh, Session{}
	}
	return fresh, running[0]
}

func loginForHome(logins []Login, home string) (Login, bool) {
	if home == "" {
		return Login{}, false
	}
	for _, l := range logins {
		if l.Home != "" && filepath.Clean(expandHome(l.Home)) == filepath.Clean(home) {
			return l, true
		}
	}
	return Login{}, false
}

func expandHome(path string) string {
	if rest, ok := strings.CutPrefix(path, "~/"); ok {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, rest)
		}
	}
	return path
}

func (cli OpenAICodex) Deliver(ctx context.Context, d Device, pick Selection, m Message) Delivery {
	// Only the installation with the right login knows the thread. Older
	// conversations do not say which they use, so try each installation.
	logins := d.Logins
	if l, ok := loginForHome(logins, pick.Session.Home); ok {
		logins = []Login{l}
	}
	fresh := pick.Login
	for _, l := range logins {
		command := CodexQueue(l.Command, pick.Address, m.Text)
		run, cancel := context.WithTimeout(ctx, time.Minute)
		out, errOut, code, err := d.Exec(run, cli.Kind().Info().Program(d.Resolve(command[0])), command[1:]...)
		cancel()
		if err == nil && code == 0 {
			slog.Info("wait: queued", "id", m.ID, "task", m.TaskID, "session", pick.Session.Label, "login", l.Name, "output", program.OutputSummary(out))
			where := pick.Session.Label + " "
			if l.Label != "" {
				where = pick.Session.Label + "（" + l.Label + "）"
			}
			return Delivery{Via: fmt.Sprintf("%sで動いているCodexの会話%sへ届けました", d.Host, where)}
		}
		slog.Info("wait: queue failed", "id", m.ID, "login", l.Name, "code", code, "error", err, "output", program.OutputSummary(errOut))
		if len(logins) == 1 {
			fresh = l
		}
		if err != nil {
			return Delivery{Uncertain: true}
		}
		if strings.Contains(errOut, "thread/queue/add failed: direct app-server input is not allowed for unloaded spawned sub-agents (code -32600)") {
			return Delivery{RejectedSubagent: true}
		}
	}
	if pick.Named {
		return Delivery{Failure: errors.New("指名されたCodexの会話に届けられませんでした。")}
	}
	return Delivery{Fallback: fresh}
}

func CodexQueue(command []string, thread, message string) []string {
	return append(append([]string{}, command...), "queue", "--thread", thread, "--message", message)
}

func (OpenAICodex) ContinuationTitle(l Login) string {
	if l.Label == "" {
		return "Codex"
	}
	return "Codex（" + l.Label + "）"
}

// CodexWithMemoryDefaults disables cross-session memories. Explicitly mark new
// threads ineligible for extraction by another Codex using the same home.
func CodexWithMemoryDefaults(args []string) []string {
	return CodexWithMemory(args, false)
}

// CodexWithMemory sets the cross-session memory feature and generation. Enabling
// it also lets Codex read memories even if the user's configuration says not to.
func CodexWithMemory(args []string, enabled bool) []string {
	value := strconv.FormatBool(enabled)
	args = append(args, "-c", "features.memories="+value, "-c", "memories.generate_memories="+value)
	if enabled {
		args = append(args, "-c", "memories.use_memories=true")
	}
	return args
}

// CodexNetworkSetting lets the commands Codex runs in its workspace sandbox
// connect to the network. The lacia command in a conversation talks to the
// server on this machine (127.0.0.1), which the sandbox otherwise stops, and
// Codex then asks in English whether to run the command outside it. Codex
// 0.172.0 can allow the local server alone only through a permission
// profile and the experimental network proxy, which would replace the
// user's own choice of sandbox; this setting changes nothing else.
const CodexNetworkSetting = "sandbox_workspace_write.network_access"

// CodexHome is the directory Codex reads its settings from: the login's own (a
// leading "~/" is the home directory, as logins.json is written), or
// CODEX_HOME, or ~/.codex.
func CodexHome(home string, getenv func(string) string) string {
	if rest, ok := strings.CutPrefix(home, "~/"); ok && machinehome.User(getenv) != "" {
		return filepath.Join(machinehome.User(getenv), rest)
	}
	if home != "" {
		return home
	}
	if home := getenv("CODEX_HOME"); home != "" {
		return home
	}
	if dir := machinehome.User(getenv); dir != "" {
		return filepath.Join(dir, ".codex")
	}
	return ""
}

// CodexOpensNetwork reports whether Lacia should open the sandbox's network for a
// Codex started with args, whose settings are in home. It does not when the
// owner has decided it: network_access in Codex's settings, or the arguments
// naming it or starting without a sandbox. An unreadable settings file is
// read as saying nothing.
func CodexOpensNetwork(home string, args []string) bool {
	for _, arg := range args {
		if arg == "--yolo" || arg == "--dangerously-bypass-approvals-and-sandbox" ||
			strings.Contains(arg, "network_access") || strings.Contains(arg, "danger-full-access") {
			return false
		}
	}
	if home == "" {
		return true
	}
	data, err := os.ReadFile(filepath.Join(home, "config.toml"))
	return err != nil || !setsNetworkAccess(string(data))
}

// CodexNetworkArgs is the option that opens the network, when CodexOpensNetwork says
// so for args. It must go before the subcommand.
func CodexNetworkArgs(home string, args []string) []string {
	if !CodexOpensNetwork(home, args) {
		return nil
	}
	return []string{"-c", CodexNetworkSetting + "=true"}
}

// setsNetworkAccess reports whether a config.toml says network_access
// anywhere outside a comment, in any table or profile. A broad reading on
// purpose: in doubt, the owner's file is left to decide.
func setsNetworkAccess(text string) bool {
	return slices.ContainsFunc(strings.Split(text, "\n"), func(line string) bool {
		line, _, _ = strings.Cut(line, "#")
		return strings.Contains(line, "network_access")
	})
}
