package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/imos/lacia-system/internal/caller"
	"github.com/imos/lacia-system/internal/effect/disk"
	"github.com/imos/lacia-system/internal/effect/program"
	"github.com/imos/lacia-system/internal/login"
)

// startable is the profile to start: p when it is logged in, otherwise
// the first of its fallbacks that is. One paid for by use stands in for a
// flat one only when the owner says so at the terminal; a start nobody
// watches does not ask, and stops.
func startable(list *login.List, p login.Profile) (login.Profile, error) {
	err := requireLogin(p)
	if err == nil {
		return p, nil
	}
	for _, other := range list.Fallbacks(p) {
		if other.Metered() && !p.Metered() && !confirmMetered(p, other) {
			continue
		}
		if requireLogin(other) == nil {
			fmt.Fprintf(os.Stderr, "「%s」にはログインしていないので、代わりに「%s」で起動します。\n", p.Name, other.Name)
			return other, nil
		}
	}
	return p, err
}

func confirmMetered(p, other login.Profile) bool {
	if !isTerminal(os.Stdin) {
		return false
	}
	answer, _ := newAsker().ask(fmt.Sprintf("「%s」にはログインしていません。代わりに、従量課金の「%s」で起動しますか（yで起動します）", p.Name, other.Name), "n", "")
	return answer == "y" || answer == "yes"
}

// consultNote is given to the conversation that answers a question.
const consultNote = `あなたはレイシアです。別の会話のレイシアから、次の質問への答えを頼まれました。答えるために、読むことだけをしてください。メッセージの送信や投稿、ファイルや記録の書き換え、プッシュはしません。答えは、質問に要る分だけを、短くまとめて返してください。`

// consultPersonal is added when the profile is a personal one: what comes
// back is copied into the records of work.
const consultPersonal = `このプロファイルは個人用です。答えは、質問に要る最小限の要約にしてください。メールの本文、添付、認証のためのリンクやコードは写さずに、要点だけを返します。`

// runConsult asks one question of the profile that can answer it: one
// conversation, started for this question alone, that reads and answers.
// The asking conversation decides what the question needs; lacia decides
// which profile answers, so that one paid for by use is not chosen by a
// guess.
func runConsult(args []string) error {
	fs := commandFlags("consult")
	need := fs.String("need", "", "質問に要る能力（設定のcanの名前。たとえばslack）")
	named := fs.String("profile", "", "問い合わせるプロファイル（オーナーさんの指示があるときだけ）")
	taskID := fs.String("task", "", "問い合わせたことを履歴に残すタスク")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() == 0 || (*need == "") == (*named == "") {
		return usageError("consult")
	}
	question := strings.Join(fs.Args(), " ")
	if question == "-" {
		data, err := io.ReadAll(os.Stdin)
		if err != nil {
			return err
		}
		question = string(data)
	}
	list, err := login.LoadList(login.ListPath(os.Getenv))
	if err != nil {
		return err
	}
	candidates, err := consultCandidates(list, *need, *named)
	if err != nil {
		return err
	}
	answer, used, err := consultFirst(list, candidates, question)
	if *taskID != "" && used.Name != "" {
		result := "答えを受け取りました"
		if err != nil {
			result = "答えを受け取れませんでした"
		}
		if noteErr := runTask([]string{"note", *taskID, fmt.Sprintf("プロファイル「%s」に問い合わせ、%s。", used.Name, result)}); noteErr != nil {
			fmt.Fprintln(os.Stderr, noteErr)
		}
	}
	if err != nil {
		return err
	}
	fmt.Print(answer)
	return nil
}

// consultCandidates are the profiles to try, in order.
func consultCandidates(list *login.List, need, named string) ([]login.Profile, error) {
	if named != "" {
		p, err := list.Find(named)
		if err != nil {
			return nil, err
		}
		return append([]login.Profile{p}, list.Fallbacks(p)...), nil
	}
	try, held := list.Consult(need)
	if len(try) > 0 {
		return try, nil
	}
	if len(held) > 0 {
		var names []string
		for _, p := range held {
			names = append(names, p.Name)
		}
		return nil, fmt.Errorf("「%s」を読めるのは、従量課金のプロファイル（%s）だけで、設定のautoで許されていません。オーナーさんにうかがってから、--profileで名前を指定して頼んでください", need, strings.Join(names, "、"))
	}
	return nil, fmt.Errorf("「%s」を読めるプロファイルが、%sのcanにありません", need, login.ListPath(os.Getenv))
}

// consultFirst asks the candidates in order. One that is not logged in is
// passed over; a question that fails is tried once more, on the next one.
func consultFirst(list *login.List, candidates []login.Profile, question string) (string, login.Profile, error) {
	var failed []string
	tries := 0
	var last login.Profile
	for _, p := range candidates {
		if tries == 2 {
			break
		}
		if err := requireLogin(p); err != nil {
			failed = append(failed, err.Error())
			continue
		}
		choice, err := chooseModel(list, p, "", "", nil, codexCatalog)
		if err != nil {
			failed = append(failed, err.Error())
			continue
		}
		fmt.Fprintln(os.Stderr, strings.Replace(launchLine(p, choice), "で起動します。", "に問い合わせます。", 1))
		tries, last = tries+1, p
		answer, err := consultOnce(p, choice, question)
		if err == nil {
			return answer, p, nil
		}
		failed = append(failed, fmt.Sprintf("「%s」への問い合わせが失敗しました: %v", p.Name, err))
		fmt.Fprintln(os.Stderr, failed[len(failed)-1])
	}
	if len(failed) == 0 {
		failed = []string{"問い合わせられるプロファイルがありませんでした"}
	}
	return "", last, errors.New(strings.Join(failed, "\n"))
}

// consultArgs starts a conversation that reads and answers, and keeps
// nothing: the question comes on standard input.
func consultArgs(p login.Profile, c modelChoice, dir string) []string {
	args := append(slices.Clone(p.Command[1:]), modelArgs(p.Kind, c)...)
	if p.Kind == caller.Claude {
		args = append(args, "-p", "--no-session-persistence", "--permission-mode", "dontAsk",
			"--disallowedTools", "Bash,PowerShell,Edit,Write,NotebookEdit", "--append-system-prompt", consultInstructions(p))
		if len(p.ConsultTools) > 0 {
			args = append(args, "--allowedTools", strings.Join(p.ConsultTools, ","))
		}
		return args
	}
	return append(args, "exec", "--sandbox", "read-only", "--skip-git-repo-check", "--ephemeral", "-C", dir, "-")
}

// consultPrompt is what the answering conversation reads first. Codex
// takes the note with the question: its developer instructions may be the
// ones of the login's own launcher.
func consultPrompt(p login.Profile, question string) string {
	if p.Kind == caller.Claude {
		return question
	}
	return consultInstructions(p) + "\n\n---\n\n" + question
}

func consultInstructions(p login.Profile) string {
	if p.Account == "personal" {
		return consultNote + "\n" + consultPersonal
	}
	return consultNote
}

// consultEnv leaves out what would let the answering conversation reach
// the records through lacia, or another conversation's thread.
var consultDropped = []string{"LACIA_API", "LACIA_TASKS", "LACIA_LAUNCH", "LACIA_LOGIN", "LACIA_HANDOVER", "LACIA_WAIT", "CODEX_THREAD_ID", "CODEX_SESSION_ID", "CLAUDE_CODE_SESSION_ID"}

func consultOnce(p login.Profile, c modelChoice, question string) (string, error) {
	dir, err := disk.TempDir("lacia-consult-")
	if err != nil {
		return "", err
	}
	defer disk.RemoveTempDir(dir)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	cmd := agentProgram(p).Command(ctx, consultArgs(p, c, dir)...)
	cmd.Dir = dir
	cmd.Env = slices.DeleteFunc(profileEnv(p, os.Environ()), func(entry string) bool {
		key, _, _ := strings.Cut(entry, "=")
		return slices.Contains(consultDropped, key)
	})
	cmd.Stdin = strings.NewReader(consultPrompt(p, question))
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	err = cmd.Run()
	if code, ok := program.ExitCode(err); ok {
		return "", fmt.Errorf("終了コード%dで終わりました: %s", code, lastLine(errOut.String()+out.String()))
	}
	if err != nil {
		return "", err
	}
	return out.String(), nil
}

func lastLine(text string) string {
	lines := strings.Split(strings.TrimSpace(text), "\n")
	return lines[len(lines)-1]
}
