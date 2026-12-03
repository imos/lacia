package agentcli

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/imos/lacia-system/internal/effect/program"
)

type CLI interface {
	Kind() Kind
	Matches(path, base string) bool
	Identify(getenv func(string) string) Identity
	YoloFlag() string
	Guards() Guards
	Launch(LaunchSpec) (args, env []string)
	Continue(Login) []string
	ContinuationTitle(Login) string
	ContinueEnv([]string) []string
	Locate(Device, Offer, func() []Session) Selection
	Deliver(context.Context, Device, Selection, Message) Delivery
}

type Identity struct {
	Session, Thread, Home string
}

type Enforcement uint8

const (
	Prompt Enforcement = iota + 1
	Hook
	Native
	Command
)

type Guards struct {
	Receipt, Delegation, SubagentDone Enforcement
	FollowClear                       bool
}

type LaunchSpec struct {
	Prefix, Args, Env                     []string
	Prompt, Root, Dir, Self, Home, Memory string
	Yolo                                  bool
}

// YoloArgs preserves the user text after the "--" separator.
func YoloArgs(cli CLI, rest []string) ([]string, bool) {
	var args []string
	found := false
	for i, arg := range rest {
		if arg == "--" {
			return append(args, rest[i:]...), found
		}
		if arg == "--yolo" {
			arg, found = cli.YoloFlag(), true
		}
		args = append(args, arg)
	}
	return args, found
}

type Login struct {
	Name, Label, Home, Profile string
	Command                    []string
	Unattended                 bool
	// Metered is paid for by use. A new conversation does not choose it
	// for having been used last, nor as the default when another is flat.
	Metered bool
	// Model gives the options of the model and effort, decided at each
	// start so that a new version is used as soon as the login has it.
	Model func() []string
}

// freshLogin is the login a new conversation starts with when nothing
// says otherwise: the first flat one, the device's default coming first.
func freshLogin(logins []Login) Login {
	for _, l := range logins {
		if !l.Metered {
			return l
		}
	}
	return logins[0]
}

type Session struct {
	Label, Key, Thread, Home string
	PIDs                     []int
	Last                     time.Time
	Active                   bool
}

func (s Session) Running(alive func(int) bool) bool {
	for _, pid := range s.PIDs {
		if alive(pid) {
			return true
		}
	}
	return false
}

type Device struct {
	Logins          []Login
	Host, ClaudeDir string
	Alive           func(int) bool
	Resolve         func(string) string
	Exec            func(context.Context, program.Program, ...string) (stdout, stderr string, code int, err error)
}

type Offer struct {
	Conversation, Sender string
	// An explicitly tried handover always opens a fresh conversation.
	Tried bool
	// Reuse is the legacy preference for notices and local wait continuations.
	Reuse bool
}

type Selection struct {
	Login                     Login
	Session                   Session
	Address                   string
	Named, Unavailable, Ended bool
}

type Message struct {
	ID, TaskID, Text string
}

type Delivery struct {
	Via string
	// A command may have queued the message before its result was lost.
	Uncertain        bool
	RejectedSubagent bool
	Failure          error
	Ended            bool
	// Codex can open a new conversation when the running one cannot be reached.
	Fallback Login
}

const (
	claudeSessionEnv = "CLAUDE_CODE_SESSION_ID"
	codexSessionEnv  = "CODEX_SESSION_ID"
	codexThreadEnv   = "CODEX_THREAD_ID"
)

// WithoutSession leaves the other environment set by the parent intact.
func WithoutSession(env []string) []string {
	return slices.DeleteFunc(env, func(entry string) bool {
		key, _, _ := strings.Cut(entry, "=")
		return key == codexThreadEnv || key == codexSessionEnv || key == claudeSessionEnv
	})
}
