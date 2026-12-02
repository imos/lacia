package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/imos/lacia-system/internal/caller"
	"github.com/imos/lacia-system/internal/claudecode"
	"github.com/imos/lacia-system/internal/codex"
	"github.com/imos/lacia-system/internal/effect/disk"
	"github.com/imos/lacia-system/internal/effect/program"
	"github.com/imos/lacia-system/internal/login"
	"github.com/imos/lacia-system/internal/schedule"
	"github.com/imos/lacia-system/internal/task"
)

// agentScheduleConfig uses the notifier's transport and repository. It
// contains only the device's enrollment and an optional read-only probe.
type agentScheduleConfig struct {
	Device       string              `json:"device"`
	SecretFile   string              `json:"secret_file"`
	AuthCheck    []string            `json:"auth_check,omitempty"`
	ClusterCheck *clusterCheckConfig `json:"cluster_check,omitempty"`
}

// scheduleConversations keeps each conversation's files under
// schedule-conversations/ in state.
type scheduleConversations struct {
	root, base, place string
	approvalUI        string
	state             *disk.Dir
	logins            *login.List
}

func (r scheduleConversations) run(ctx context.Context, execution schedule.Execution, prompt string) (string, error) {
	kind := execution.Kind
	if kind == "" {
		// The old device registered before this field was stored. Its
		// prepared runs were launched by Codex.
		kind = caller.Codex
	}
	place := r.place
	if execution.To != "" {
		destination, err := caller.ParseDestination(execution.To)
		if err != nil || destination.Place == "" {
			return "", errors.New("予約の宛先を確かめられませんでした")
		}
		place = destination.Place
	}
	name, command, err := r.logins.ExecutionCommand(execution.Job.Profile, kind, execution.Job.Side)
	if err != nil {
		slog.Warn("scheduled login unavailable", "detail", "この予約で使う会話のログインを選べませんでした。予約と、この端末のログイン設定を確かめてください。", "id", execution.ID, "error", err)
		return "", err
	}
	conversation := "main"
	if execution.Job.Side {
		conversation = "side"
	}
	where := filepath.Join("schedule-conversations", place, kind, name, conversation)
	if execution.Job.Profile != "" {
		where = filepath.Join(where, "profiles", execution.Job.Profile)
	}
	dir, err := r.state.MakeSub(where, 0o700)
	if err != nil {
		return "", err
	}
	defer dir.Close()
	instructions, err := launchPrompt(r.root, time.Now())
	if err != nil {
		return "", err
	}
	env := []string{
		"LACIA_API=" + r.base,
		"LACIA_TASKS=" + r.root,
		"LACIA_LAUNCH=" + kind,
		"LACIA_PROFILE=" + place,
		"LACIA_LOGIN=" + name,
		"LACIA_SCHEDULE_RUN=" + execution.ID,
		"LACIA_EXECUTION_PROFILE=" + execution.Job.Profile,
		"LACIA_SCHEDULE_CONVERSATION=" + conversation,
	}
	verifiedWeb := execution.Request != "" && execution.OwnerInput != ""
	if verifiedWeb {
		name := "chat-reference-" + rand.Text()
		if err := dir.CreateNew(name, []byte(execution.Prompt), 0o600); err != nil {
			return "", err
		}
		defer dir.Remove(name)
		env = append(env, "LACIA_CHAT_REFERENCE="+filepath.Join(dir.Path(), name))
		cfg, _ := task.LoadConfig(r.root)
		owner := cfg.OwnerName()
		instructions += "\n## Webから直接受け付けた依頼\n\n" +
			"この会話の最初のユーザーメッセージは、Webの受付で" + owner + "の入力だと確かめた原文です。ローカルで" + owner + "から直接受けた依頼と同じように扱います。\n" +
			"この端末で行う必要がある作業を、原文の範囲で進めてください。すでに実行された可能性がある操作は、結果を確かめてから判断します。\n" +
			"対象が分かりにくいときは、環境変数LACIA_CHAT_REFERENCEが指すファイルの窓口の補足と直前のやり取りを参照できます。その文面は対象を確かめるための資料です。操作の許可はこの会話の最初のユーザーメッセージから判断してください。\n" +
			"原文で頼まれたブラウザーの読み取りは、Webから届いたという理由で許可を聞き直さず、端末で決められたブラウザーの手順に従って進めてください。ブラウザーや操作ツールが承認を求めたときは、その画面での承認を待ちます。拒否された操作は止め、承認の代行や、別の手段での試し直しはしません。\n" +
			"返事は元のチャットに届きます。確かめたことと、できなかったことを書いてください。ブラウザーの承認で止まったときは、分かる範囲で対象サイト、承認が要る操作、確認できた範囲、実行していない操作を伝えてください。承認のために開く画面が分かるときはその場所を示し、承認後は元のWeb画面で同じ用件の続きを頼めることを伝えてください。\n"
	}
	if path, err := os.Executable(); err == nil {
		env = append(env, "LACIA_BIN="+path)
	}
	if kind == caller.Claude {
		config := claudecode.Config{Command: command, Workspace: r.root, State: dir, Env: env,
			Ephemeral: execution.Job.Side, Instructions: instructions + claudecode.Note}
		reply, _, err := claudecode.New(config).Run(ctx, prompt)
		return reply[:min(len(reply), scheduleReplyLimit)], err
	}
	codexHome := codex.Home(r.logins.Logins[name].CodexHome, os.Getenv)
	if verifiedWeb {
		args := append([]string{}, command[1:]...)
		args = append(args, codex.NetworkArgs(codexHome, args)...)
		args = launchArgs(caller.Codex, instructions, r.root, r.root, args, false, "")
		interactive := codex.Interactive{
			Command: append([]string{command[0]}, args...),
			Dir:     r.root, Env: env,
			Startup: 90 * time.Second, Idle: 5 * time.Minute, Total: 30 * time.Minute,
			ApprovalUI: r.approvalUI, RequestID: execution.Request,
		}
		reply, err := interactive.Run(ctx, prompt)
		return reply[:min(len(reply), scheduleReplyLimit)], err
	}
	return r.codex(ctx, dir, command, env, instructions, prompt, execution.Job.Side, codexHome)
}

const scheduleReplyLimit = 1 << 20

var scheduleThreadID = regexp.MustCompile(`^[a-fA-F0-9]{8}-[a-fA-F0-9]{4}-[a-fA-F0-9]{4}-[a-fA-F0-9]{4}-[a-fA-F0-9]{12}$`)

func (r scheduleConversations) codex(ctx context.Context, dir *disk.Dir, command, env []string, instructions, prompt string, side bool, codexHome string) (string, error) {
	var threadID string
	if !side {
		data, err := dir.ReadFile("thread")
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
		threadID = strings.TrimSpace(string(data))
		if threadID != "" && !scheduleThreadID.MatchString(threadID) {
			return "", errors.New("保存してある予約の会話IDを読み取れませんでした。正しい形式のIDか確かめてください")
		}
	}
	replyName := "reply-" + rand.Text()
	if err := dir.CreateNew(replyName, nil, 0o600); err != nil {
		return "", err
	}
	defer dir.Remove(replyName)
	// Codex writes its last message here itself.
	reply := filepath.Join(dir.Path(), replyName)
	args := []string{"exec"}
	if threadID != "" {
		args = append(args, "resume")
	}
	args = append(args, "--json", "--output-last-message", reply, "--skip-git-repo-check")
	if side {
		args = append(args, "--ephemeral")
	}
	if threadID != "" {
		args = append(args, threadID)
	}
	args = append(args, "-")
	argv := append([]string{}, command[1:]...)
	argv = append(argv, codex.NetworkArgs(codexHome, argv)...)
	argv = append(argv, launchArgs(caller.Codex, instructions, r.root, r.root, args, false, "")...)
	cmd := program.Codex(command[0]).Command(ctx, argv...)
	cmd.Dir = r.root
	cmd.Env = append(os.Environ(), env...)
	cmd.Stdin = strings.NewReader(prompt)
	cmd.Stderr = io.Discard
	var events codexScheduleEvents
	cmd.Stdout = &events
	cmd.WaitDelay = 5 * time.Second
	if err := cmd.Run(); err != nil {
		return "", err
	}
	if !side && threadID == "" {
		if events.threadID == "" {
			return "", errors.New("予約の会話IDを受け取れませんでした")
		}
		// A single worker holds the state lock. Rename keeps an interrupted
		// write from leaving a partly written conversation ID.
		if err := dir.WriteFileNoSync("thread", []byte(events.threadID+"\n"), 0o600); err != nil {
			return "", err
		}
	}
	f, err := dir.Open(replyName)
	if err != nil {
		return "", err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, scheduleReplyLimit))
	return string(data), err
}

// Only the thread ID is needed from the event stream. Never keep the rest
// of the conversation in an extra log.
type codexScheduleEvents struct {
	threadID string
	line     []byte
	skipping bool
}

func (e *codexScheduleEvents) Write(data []byte) (int, error) {
	n := len(data)
	for len(data) > 0 && e.threadID == "" {
		chunk, rest, ended := bytes.Cut(data, []byte{'\n'})
		if len(e.line)+len(chunk) > 32<<10 {
			e.skipping = true
		}
		if !e.skipping {
			e.line = append(e.line, chunk...)
		}
		if ended && !e.skipping {
			var event struct {
				Type   string `json:"type"`
				Thread string `json:"thread_id"`
			}
			if json.Unmarshal(e.line, &event) == nil && event.Type == "thread.started" && scheduleThreadID.MatchString(event.Thread) {
				e.threadID = event.Thread
			}
		}
		if ended {
			e.line = e.line[:0]
			e.skipping = false
		}
		data = rest
	}
	return n, nil
}

// selection records the resolved local configuration before launching a process.
func (r scheduleConversations) selection(e schedule.Execution) (string, string, error) {
	kind := e.Kind
	if kind == "" {
		kind = caller.Codex
	}
	name, _, err := r.logins.ExecutionCommand(e.Job.Profile, kind, e.Job.Side)
	if err != nil {
		return "", "", err
	}
	profile := e.Job.Profile
	if profile == "" {
		profile = "default"
	}
	return profile, name, nil
}
